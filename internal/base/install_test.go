package base

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestFilterCheckIsOneReadOnlyPing(t *testing.T) {
	for _, result := range []string{"ok", "missing version", "wrong body", "redirect", "unavailable", "cancelled"} {
		t.Run(result, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			err := pingFilter(ctx, statusTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.String() != "http://docker/_ping" || req.Body != nil {
					t.Fatal("unexpected filter probe", req.Method, req.URL)
				}
				resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}
				resp.Header.Set("API-Version", "1.48")
				body := "OK"
				switch result {
				case "missing version":
					resp.Header.Del("API-Version")
				case "wrong body":
					body = "private response"
				case "redirect":
					resp.StatusCode = http.StatusTemporaryRedirect
					resp.Header.Set("Location", "https://other.mydomain.test/")
				case "unavailable":
					return nil, errors.New("private transport failure")
				case "cancelled":
					cancel()
				}
				resp.Body = io.NopCloser(strings.NewReader(body))
				return resp, nil
			}))
			if calls != 1 || (err == nil) != (result == "ok") || err != nil && strings.Contains(err.Error(), "private") {
				t.Fatal("unexpected probe result", calls, err)
			}
			if result == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("lost cancellation", err)
			}
		})
	}
}

func TestEveryInputWriteCanStopWithoutReplacement(t *testing.T) {
	paths := []string{SetupDir, SetupFile, TokenFile}
	for _, stop := range paths {
		for _, failedSync := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			s := ServerSetup{token: fresh()}
			var saved existingInputs
			var calls []string
			write := func(path string, data []byte) error {
				calls = append(calls, path)
				switch path {
				case SetupDir:
					saved.directory = true
				case SetupFile:
					saved.config = string(data)
				case TokenFile:
					saved.token = string(data)
				}
				if path == stop {
					if failedSync {
						// A publication can survive even though final sync failed.
						return errors.New("private file diagnostic")
					}
					cancel()
				}
				return nil
			}
			err := s.publish(ctx, []byte("settings"), write, func() (existingInputs, error) { return saved, nil })
			cancel()
			if err == nil || strings.Contains(err.Error(), "private file diagnostic") || strings.Contains(err.Error(), s.token) {
				t.Fatal("expected a redacted failure at", stop)
			}
			if !slices.Equal(calls, paths[:slices.Index(paths, stop)+1]) {
				t.Fatal("repeated a write or continued after interruption", stop, calls)
			}
			if (s.saved == saved) == failedSync {
				t.Fatal("incorrect last confirmed input", stop)
			}
		}
	}
	s := ServerSetup{saved: existingInputs{directory: true, config: "keep"}, token: fresh()}
	if err := s.publish(t.Context(), nil, func(path string, _ []byte) error {
		if path != TokenFile {
			t.Fatal("attempted to replace an input", path)
		}
		return nil
	}, func() (existingInputs, error) {
		changed := s.saved
		changed.config = "edited"
		return changed, nil
	}); err == nil {
		t.Fatal("continued despite changed readback")
	}
}

func TestInstallationStopsAtEachUnconfirmedStep(t *testing.T) {
	for _, tc := range []struct {
		role             string
		routing, forward bool
		want             []string
	}{
		{"filter", false, false, []string{"filter"}},
		{"server", false, false, []string{"filter", "Server startup", "HTTPS", "status URL"}},
		{"combined", false, false, []string{"filter", "Server startup", "HTTPS", "Agent startup", "status URL"}},
		{"join", false, false, []string{"Agent startup", "status URL"}},
		{"join", true, true, []string{"filter", "Traefik startup", "Agent startup", "forwarding", "status URL"}},
	} {
		c := Change{Target: tc.role, ServerConfig: Config{Routing: tc.routing, Forward: tc.forward}}
		for stop := range tc.want {
			for _, cancelAfter := range []bool{false, true} {
				ctx, cancel := context.WithCancel(t.Context())
				steps := c.steps(ctx, "", "")
				if len(steps) != len(tc.want) {
					t.Fatal("incorrect service scope", tc.role)
				}
				calls := 0
				for i := range steps {
					if !strings.Contains(steps[i].name, tc.want[i]) {
						t.Fatal("unexpected installation step", steps[i].name, tc.role)
					}
					// Only the real sequencing and interruption logic runs.
					steps[i].run = func() error {
						if calls != i {
							t.Fatal("service step reordered")
						}
						calls++
						if i == stop {
							cancel()
							if !cancelAfter {
								return errors.New("private service diagnostic")
							}
						}
						return nil
					}
				}
				err := install(ctx, steps)
				cancel()
				if calls != stop+1 {
					t.Fatal("repeated or continued after interruption", tc.role, stop)
				}
				if cancelAfter && stop == len(steps)-1 {
					// The last action already returned a confirmed result.
					if err != nil {
						t.Fatal("lost a confirmed final action")
					}
					continue
				}
				if err == nil || strings.Contains(err.Error(), "private service diagnostic") ||
					!strings.Contains(err.Error(), steps[stop].name) ||
					!cancelAfter && stop > 0 && !strings.Contains(err.Error(), steps[stop-1].name) {
					t.Fatal("missing or unsafe recovery guidance", tc.role, stop, err)
				}
			}
		}
	}
}

func TestExplicitLocalDeviceForBackups(t *testing.T) {
	const ip = "100.64.0.1"
	cfg := Config{Server: "admin.mydomain.test", AdminIPs: []string{"100.64.0.2"}}
	if got := strings.Join(cfg.AccessSummary(ip), " "); !strings.Contains(got, "status access only") ||
		!slices.Contains(cfg.managementEnv(ip), "PORTAINER_ADMIN_RANGES=100.64.0.2") {
		t.Fatal("browser access alone granted local API access")
	}
	cfg.AdminIPs = append(cfg.AdminIPs, ip)
	if cfg.CheckAccess() != nil || !slices.Equal(cfg.statusClients(ip), []string{ip, "100.64.0.2"}) ||
		!slices.Contains(cfg.managementEnv(ip), "PORTAINER_ADMIN_RANGES=100.64.0.2,"+ip) {
		t.Fatal("wrong Server or status access")
	}
}
