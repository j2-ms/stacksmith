package base

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/plan"
)

type statusTransport func(*http.Request) (*http.Response, error)

func (f statusTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJoinChecksSelectionBeforeContact(t *testing.T) {
	const server, other = "admin.mydomain.test", "other.mydomain.test"
	const local, remote = "100.64.0.1", "100.64.0.2"
	const private = "private diagnostic"
	selected := JoinSettings{Server: server, selected: selectedInputs{role: "join", path: SetupFile, settings: "original"}}
	for _, tc := range []struct {
		name              string
		lookups, requests int
	}{
		{"match", 1, 1}, {"explicit match", 1, 1}, {"different request", 0, 0},
		{"different file", 0, 0}, {"edited file", 0, 0}, {"changed Server", 0, 0}, {"changed host", 0, 0},
		{"forwarding added", 0, 0}, {"unsafe name", 0, 0}, {"empty name", 0, 0},
		{"saved routing", 1, 1}, {"changed routing token", 0, 0},
		{"cancelled", 0, 0}, {"unavailable DNS", 1, 0}, {"DNS interrupted", 1, 0},
		{"public IP", 1, 0}, {"same host", 1, 0}, {"multiple IPs", 1, 0},
		{"failed TLS", 1, 1}, {"redirect", 1, 1}, {"interrupted status", 1, 1},
		{"unauthorized", 1, 1}, {"forbidden", 1, 1}, {"server error", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := Change{Target: "join", Address: local, ServerConfig: Config{Server: server}, path: SetupFile, Settings: "original"}
			host, requested := "agent", server
			if tc.name != "explicit match" && tc.name != "different request" {
				ctx = selected.Reviewed(ctx, host)
			}
			switch tc.name {
			case "saved routing", "changed routing token":
				c.ServerConfig.Routing = true
				s := Setup{role: "join", Host: host, Address: local, Config: c.ServerConfig,
					saved: existingInputs{directory: true, config: "approved", token: "agent secret", routingDigest: plan.Digest("original token")}}
				ctx = s.JoinSettings().Reviewed(ctx, host)
				c.Settings, c.Credential = plan.Digest([]byte(s.saved.config)), plan.Digest(s.saved.token)
				c.RoutingToken = s.saved.routingDigest
				if tc.name == "changed routing token" {
					c.RoutingToken = plan.Digest("different token")
				}
			case "different request":
				requested = other
			case "different file":
				c.path = "/etc/other.yml"
			case "edited file":
				c.Settings = "new"
			case "changed Server":
				c.ServerConfig.Server = other
			case "changed host":
				host = "replacement"
			case "forwarding added":
				c.ServerConfig.Forward = true
			case "unsafe name":
				requested = "https://" + other + "/secret"
				c.ServerConfig.Server = requested
			case "empty name":
				requested = ""
			case "cancelled":
				cancel()
			}
			lookups, requests := 0, 0
			lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				lookups++
				if _, ok := ctx.Deadline(); !ok || network != "ip4" || host != server {
					t.Fatal("unexpected DNS request", host)
				}
				switch tc.name {
				case "unavailable DNS":
					return nil, errors.New(private)
				case "DNS interrupted":
					cancel()
				case "public IP":
					return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
				case "same host":
					return []netip.Addr{netip.MustParseAddr(local)}, nil
				case "multiple IPs":
					return []netip.Addr{netip.MustParseAddr(remote), netip.MustParseAddr("100.64.0.3")}, nil
				}
				return []netip.Addr{netip.MustParseAddr(remote)}, nil
			}
			transport := func(listener string) http.RoundTripper {
				if listener != remote+":443" {
					t.Fatal("unexpected listener", listener)
				}
				return statusTransport(func(r *http.Request) (*http.Response, error) {
					requests++
					if r.URL.String() != "https://"+server+"/api/status" || r.Host != server || r.Method != http.MethodGet ||
						r.Body != nil || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" || len(r.Cookies()) != 0 {
						t.Fatal("status request changed destination or included credentials")
					}
					response := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"Version":"2.33.1"}`))}
					switch tc.name {
					case "failed TLS":
						return nil, &tls.CertificateVerificationError{Err: errors.New(private)}
					case "redirect":
						response.StatusCode = http.StatusTemporaryRedirect
						response.Header.Set("Location", "https://"+other+"/")
					case "unauthorized", "forbidden", "server error":
						response.StatusCode = map[string]int{"unauthorized": 401, "forbidden": 403, "server error": 500}[tc.name]
						response.Body = io.NopCloser(strings.NewReader(private))
					case "interrupted status":
						cancel()
						return nil, errors.New(private)
					}
					return response, nil
				})
			}
			err := c.checkServer(ctx, host, requested, lookup, transport)
			ok := tc.name == "match" || tc.name == "explicit match" || tc.name == "saved routing"
			if (err == nil) != ok || ok && (c.ServerAddress != remote || c.Version != "2.33.1") {
				t.Fatal("unexpected status result", err)
			}
			if err != nil && (strings.Contains(err.Error(), private) || strings.Contains(err.Error(), "/secret")) {
				t.Fatal("private data escaped into a diagnostic")
			}
			denied := tc.name == "unauthorized" || tc.name == "forbidden"
			if err != nil && strings.Contains(err.Error(), "status-only HTTPS access") != denied {
				t.Fatal("incorrect status route guidance", err)
			}
			if ctx.Err() != nil && !errors.Is(err, context.Canceled) {
				t.Fatal("interruption lost", err)
			}
			if lookups != tc.lookups || requests != tc.requests {
				t.Fatalf("observed %d lookups, %d requests", lookups, requests)
			}
		})
	}
}

func TestReviewPinsServerInputsBeforeDNS(t *testing.T) {
	s := Setup{role: "server", Host: "compute", Address: "100.64.0.1",
		saved: existingInputs{directory: true, config: "approved", token: "approved token\n"}}
	ctx := s.Reviewed(t.Context())
	c := Change{Target: s.role, Address: s.Address, ServerConfig: Config{Server: "admin.mydomain.test"},
		path: SetupFile, Settings: plan.Digest([]byte(s.saved.config)), Credential: plan.Digest(s.saved.token)}
	lookups := 0
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr(s.Address)}, nil
	}
	for _, change := range []func(*Change){
		func(c *Change) { c.Settings = "different" },
		func(c *Change) { c.Credential = plan.Digest(s.saved.token + " ") },
		func(c *Change) { c.Target = "combined" },
		func(c *Change) { c.Address = "100.64.0.2" },
		func(c *Change) { c.path = "/etc/other.yml" },
	} {
		changed := c
		change(&changed)
		if err := changed.checkServer(ctx, s.Host, changed.Target, lookup, nil); err == nil {
			t.Fatal("accepted a different setup")
		}
	}
	if err := c.checkServer(ctx, "other", c.Target, lookup, nil); err == nil || lookups != 0 {
		t.Fatal("contact before matching the reviewed inputs")
	}
	if err := c.checkServer(ctx, s.Host, c.Target, lookup, nil); err != nil || lookups != 1 {
		t.Fatal("matching inputs blocked", err)
	}
}
