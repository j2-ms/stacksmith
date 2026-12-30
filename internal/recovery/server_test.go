package recovery

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestBackupRoutesUseOnlyTheInstalledAdministrativeListener(t *testing.T) {
	endpoint := Server{Host: "admin.mydomain.test", Address: "100.64.0.9"}
	const device = "https://admin.mydomain.test"
	const prefix = "PORTAINER_HOSTNAME=admin.mydomain.test\nTRAEFIK_TAILSCALE_IP=100.64.0.9\n"
	deviceEnv := prefix + "PORTAINER_ADMIN_ENTRYPOINT=websecure-tailscale\nPORTAINER_ADMIN_AUTHORITY=admin.mydomain.test\nPORTAINER_ADMIN_RANGES=100.64.0.2,100.64.0.9\n"
	loopbackEnv := prefix + "PORTAINER_ADMIN_ENTRYPOINT=portainer-local\nPORTAINER_ADMIN_AUTHORITY=admin.mydomain.test:9443\nPORTAINER_ADMIN_RANGES=127.0.0.1\n"
	for _, tc := range []struct{ origin, want, valid, other string }{
		{device, "100.64.0.9:443", deviceEnv, loopbackEnv},
		{device + ":9443", base.AdminListener, loopbackEnv, deviceEnv},
	} {
		a, err := adminRoute(endpoint, tc.origin)
		if err != nil || a.Listener != tc.want || !a.matchesAccess([]byte(tc.valid)) || a.matchesAccess([]byte(tc.other)) {
			t.Fatal("wrong administration listener", err)
		}
		for _, bad := range []string{
			tc.valid + "PORTAINER_HOSTNAME=other.mydomain.test\n",
			strings.Replace(tc.valid, "100.64.0.9", "100.64.0.3", 1),
			strings.Replace(tc.valid, "PORTAINER_ADMIN_RANGES=", "IGNORED=", 1),
			strings.ReplaceAll(tc.valid, "admin.mydomain.test", "other.mydomain.test"),
		} {
			if a.matchesAccess([]byte(bad)) {
				t.Error("unsafe management settings accepted")
			}
		}
	}
	a, _ := adminRoute(endpoint, device)
	if a.matchesAccess([]byte(strings.Replace(deviceEnv, ",100.64.0.9", "", 1))) {
		t.Error("accepted device mode without explicit access from this Server")
	}
	for _, origin := range []string{"http://admin.mydomain.test", device + ":9444", device + "/", device + "#frag", "https://other.mydomain.test:9443", "https://127.0.0.1:9443", "https://secret@admin.mydomain.test"} {
		if _, err := adminRoute(endpoint, origin); err == nil || strings.Contains(err.Error(), "secret@") {
			t.Errorf("unsafe or disclosed origin")
		}
	}
	if _, err := localAdministration(t.Context(), discovery.Snapshot{Role: "agent"}, endpoint, device); err == nil {
		t.Error("Agent should never use administration route")
	}
}

func fixtureClient(s *httptest.Server) *http.Client {
	client := routeClient(s.Listener.Addr().String())
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return client
}

func TestNativeBackupVerifiesBothRoutesBeforeSendingKey(t *testing.T) {
	for _, mode := range []string{"device", "loopback"} {
		t.Run(mode, func(t *testing.T) {
			const identity = `{"Version":"2.33.1","InstanceID":"this-server"}`
			var calls, posts atomic.Int32
			status := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != "/api/status" || r.Header.Get("X-API-Key") != "" {
					t.Error("credential sent to a status peer")
				}
				io.WriteString(w, identity)
			}))
			defer status.Close()
			host := "example.com" // The disposable Go test certificate covers this DNS name.
			aHost := host
			if mode == "loopback" {
				aHost += ":9443"
			}
			contents := archiveFixture(t, "portainer.db")
			admin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.TLS == nil || r.TLS.ServerName != host || r.Host != aHost {
					t.Error("did not preserve Host and certificate name")
				}
				switch r.URL.Path {
				case "/api/system/status":
					if r.Method != "GET" || r.Header.Get("X-API-Key") != "" {
						t.Error("disclosed admin credential on a status probe")
					}
					io.WriteString(w, identity)
				case "/api/backup":
					posts.Add(1)
					if r.Method != "POST" || r.Header.Get("X-API-Key") != "fixture" {
						t.Error("incorrect backup request")
					}
					w.Header().Set("Content-Disposition", "attachment; filename=portainer-backup_test.tar.gz")
					w.Write(contents)
				default:
					t.Error("wrong administration path")
				}
			}))
			defer admin.Close()
			endpoint := Server{Host: host, Address: "100.64.0.9"}
			info, err := readStatus(t.Context(), fixtureClient(status), endpoint.StatusURL())
			if err != nil {
				t.Fatal(err)
			}
			endpoint.InstanceID, endpoint.Version = info.InstanceID, info.Version
			a, err := adminRoute(endpoint, "https://"+aHost)
			if err != nil {
				t.Fatal(err)
			}
			body, err := a.requestArchive(t.Context(), fixtureClient(admin), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			if _, err := checkArchive(body, io.Discard, true); err != nil || calls.Load() != 3 || posts.Load() != 1 {
				t.Fatal("backup verification failed", err)
			}
		})
	}
}

func TestNoAdministrativeRequestToAnUnverifiedServer(t *testing.T) {
	const secret = "should-never-be-displayed"
	for _, fault := range []string{"wrong-server", "wrong-version", "missing-instance", "invalid-body", "oversized", "forbidden", "redirect", "tls", "cancelled"} {
		t.Run(fault, func(t *testing.T) {
			var calls atomic.Int32
			admin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.Header.Get("X-API-Key") != "" {
					t.Error("sent secret before confirmation")
				}
				switch fault {
				case "wrong-server":
					io.WriteString(w, `{"Version":"2.33.1","InstanceID":"other"}`)
				case "wrong-version":
					io.WriteString(w, `{"Version":"2.33.2","InstanceID":"expected"}`)
				case "missing-instance":
					io.WriteString(w, `{"Version":"2.33.1"}`)
				case "invalid-body":
					io.WriteString(w, secret)
				case "oversized":
					io.WriteString(w, strings.Repeat(" ", 65537)+`{"Version":"2.33.1","InstanceID":"expected"}`)
				case "forbidden":
					http.Error(w, secret, 403)
				case "redirect":
					http.Redirect(w, r, "/api/backup", 307)
				default:
					t.Error("unexpected request")
				}
			}))
			defer admin.Close()
			client := fixtureClient(admin)
			if fault == "tls" {
				client.Transport.(*http.Transport).TLSClientConfig.ServerName = "not-this-host.test"
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if fault == "cancelled" {
				cancel()
			}
			a := administration{Origin: "https://example.com", Server: Server{Version: "2.33.1", InstanceID: "expected"}}
			if _, err := a.requestArchive(ctx, client, secret); err == nil || strings.Contains(err.Error(), secret) || calls.Load() > 1 {
				t.Fatal("unsafe approval or disclosure")
			}
			if (fault == "tls" || fault == "cancelled") && calls.Load() != 0 {
				t.Fatal("HTTP after failure")
			}
		})
	}
}

func TestBackupGateEvidenceAndRecoveryDecision(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	origin := "https://admin.mydomain.test:9443"
	r := receipt{Target: server, Host: "atlas", Source: origin, ImageID: "sha256:" + strings.Repeat("a", 64), ContainerID: strings.Repeat("b", 64), Version: "2.33.1", InstanceID: "expected", Snapshot: strings.Repeat("c", 64), Checksum: strings.Repeat("d", 64), Created: now.Add(-time.Hour)}
	s := discovery.Snapshot{Host: r.Host, Docker: true, Role: "server", Containers: []discovery.Container{{Name: "stacksmith_portainer", ID: r.ContainerID, ImageID: r.ImageID, Kind: server, State: "running"}}}
	a := administration{Origin: origin, Listener: base.AdminListener, Server: Server{Version: r.Version, InstanceID: r.InstanceID}}
	for _, tc := range []struct {
		name      string
		mutate    func(*receipt)
		wantReads int
		offer, ok bool
	}{
		{"fresh", func(*receipt) {}, 1, false, true},
		{"legacy receipt", func(rec *receipt) { rec.InstanceID = "" }, 1, false, true},
		{"just fresh", func(rec *receipt) { rec.Created = now.Add(-24*time.Hour + time.Millisecond) }, 1, false, true},
		{"expired", func(rec *receipt) { rec.Created = now.Add(-24 * time.Hour) }, 1, true, false},
		{"expired damaged", func(rec *receipt) { rec.Created = now.Add(-25 * time.Hour) }, 1, false, false},
		{"missing", func(rec *receipt) { *rec = receipt{} }, 0, true, false},
		{"wrong host", func(rec *receipt) { rec.Host = "other" }, 0, false, false},
		{"wrong origin", func(rec *receipt) { rec.Source = "https://other" }, 0, false, false},
		{"old container", func(rec *receipt) { rec.ContainerID = strings.Repeat("9", 64) }, 0, false, false},
		{"old image", func(rec *receipt) { rec.ImageID = "sha256:" + strings.Repeat("9", 64) }, 0, false, false},
		{"wrong Server", func(rec *receipt) { rec.InstanceID = "other" }, 0, false, false},
		{"wrong version", func(rec *receipt) { rec.Version = "1.0.0" }, 0, false, false},
		{"future", func(rec *receipt) { rec.Created = now.Add(time.Second) }, 0, false, false},
		{"invalid archive", func(*receipt) {}, 1, false, false},
		{"readback interrupted", func(*receipt) {}, 1, false, false},
		{"expires during readback", func(rec *receipt) { rec.Created = now.Add(-24*time.Hour + time.Second) }, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := r
			tc.mutate(&copy)
			reads := 0
			at := now
			proof, err := checkBackup(copy, s, a, r.ImageID, func() time.Time { return at }, func() (string, error) {
				reads++
				switch tc.name {
				case "invalid archive", "expired damaged":
					return "tampered", nil
				case "readback interrupted":
					return "", context.Canceled
				case "expires during readback":
					at = now.Add(2 * time.Second)
				}
				return r.Checksum, nil
			})
			if tc.ok != (err == nil) || tc.offer != errors.Is(err, ErrBackupRequired) || tc.wantReads != reads {
				t.Fatalf("unexpected gate %v, reads %d", err, reads)
			}
			if tc.ok && (proof.Snapshot != r.Snapshot || proof.Origin != r.Source || !proof.Expires.Equal(copy.Created.Add(24*time.Hour))) {
				t.Error("wrong snapshot or age")
			}
		})
	}
}

func TestLocalRouteStaysBoundToReviewedAddress(t *testing.T) {
	client := routeClient("127.0.0.1:35555")
	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil || transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("unexpected TLS or proxy override")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if conn, err := transport.DialContext(ctx, "tcp", net.JoinHostPort("invalid.test", "443")); err == nil {
		conn.Close()
		t.Fatal("cancelled route opened")
	}
}
