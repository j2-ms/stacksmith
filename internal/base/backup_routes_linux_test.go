package base

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

// Only used by the disposable GitHub-hosted TestManagementRoutes fixture.
// Keep the public HTTPS authority, pin the source and destination on loopback
// and trust only the fixture certificate. Do not use proxies or redirects.
type testRoute struct {
	authority string
	source    string
	target    netip.AddrPort
	roots     *x509.CertPool
}

func (r testRoute) request(t *testing.T, endpoint string, body []byte, token string) *http.Response {
	t.Helper()
	method := http.MethodGet
	if body != nil || token != "" {
		if r.target.String() != "127.0.0.1:9443" || r.source != "127.0.0.1" || r.authority != "admin.mydomain.test:9443" {
			t.Fatal("refusing a credentialed request outside the direct test listener")
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(t.Context(), method, "https://"+r.authority+endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal("could not build the test request")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(r.source)}, Timeout: 3 * time.Second}
	client := http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: noRedirect,
		Transport: &http.Transport{
			DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: r.roots},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", r.target.String())
			},
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("test HTTPS request failed for %s on %s", endpoint, r.target)
	}
	if resp.StatusCode != http.StatusOK || resp.TLS == nil || resp.TLS.ServerName != "admin.mydomain.test" || len(resp.TLS.VerifiedChains) == 0 {
		resp.Body.Close()
		t.Fatalf("expected verified HTTPS for %s on %s, got HTTP %d", endpoint, r.target, resp.StatusCode)
	}
	return resp
}

func (r testRoute) readJSON(t *testing.T, endpoint string, body []byte, result any) {
	t.Helper()
	resp := r.request(t, endpoint, body, "")
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 || json.Unmarshal(data, result) != nil {
		t.Fatalf("invalid Portainer response for %s on %s", endpoint, r.target)
	}
}

func checkBackupRoutes(t *testing.T, cfg Config, certificate, password string) {
	t.Helper()
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(certificate)
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("could not load the disposable route certificate")
	}
	shared := testRoute{cfg.Server, "127.0.0.3", routeTestEndpoint("127.0.0.5:443"), roots}
	admin := testRoute{cfg.authority(), "127.0.0.2", shared.target, roots}
	if cfg.AdminAccess == Loopback {
		admin.source, admin.target = "127.0.0.1", adminEndpoint
	}
	var status, management struct{ Version, InstanceID string }
	shared.readJSON(t, "/api/status", nil, &status)
	admin.readJSON(t, "/api/system/status", nil, &management)
	if !version.MatchString(status.Version) || strings.TrimSpace(status.InstanceID) == "" || status != management {
		t.Fatal("shared and administration routes must identify the same Portainer instance and version")
	}
	if cfg.AdminAccess != Loopback {
		return
	}

	// Authenticate only to this freshly initialized, Docker-less Server.
	// No API key, cookie jar, shell command, saved session or archive file.
	login, err := json.Marshal(struct{ Username, Password string }{"admin", password})
	if err != nil {
		t.Fatal("could not prepare the disposable login")
	}
	var session struct{ JWT string }
	admin.readJSON(t, "/api/auth", login, &session)
	if session.JWT == "" {
		t.Fatal("the disposable Portainer login did not return a session")
	}
	resp := admin.request(t, "/api/backup", []byte("{}"), session.JWT)
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment; filename=portainer-backup_") {
		t.Fatal("expected a native Portainer backup attachment")
	}
	// Inspect the bounded stream in memory. Never extract response paths.
	gz, err := gzip.NewReader(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		t.Fatal("invalid Portainer backup compression")
	}
	defer gz.Close()
	input := &io.LimitedReader{R: gz, N: 64 << 20}
	archive := tar.NewReader(input)
	found := false
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal("invalid Portainer backup archive")
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == "portainer.db" && h.Size > 0 {
			found = true
		}
	}
	if _, err := io.Copy(io.Discard, input); err != nil || input.N == 0 || !found {
		t.Fatal("incomplete Portainer backup or missing database")
	}
}
