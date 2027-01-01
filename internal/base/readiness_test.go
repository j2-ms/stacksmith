package base

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func TestDockerReadinessReportsEveryConflictAndGap(t *testing.T) {
	var r Readiness
	const private = "private-output"
	calls := map[string]int{}
	r.dockerResources(t.Context(), true, func(ctx context.Context, command string, args ...string) (string, error) {
		if _, ok := ctx.Deadline(); !ok || command != "docker" {
			t.Fatal("expected a bounded Docker command")
		}
		calls[args[0]]++
		switch strings.Join(args, " ") {
		case "compose version":
			return "v2", nil
		case "ps -aq --filter label=traefik.enable":
			return private, nil
		case "volume ls --format {{.Name}}":
			return "stacksmith_traefik-certificates\n" + private + "\nstacksmith_portainer-data", nil
		case "network ls --format {{.Name}}":
			return "", errors.New(private)
		default:
			t.Fatal("unexpected probe", args)
			return "", nil
		}
	})
	if calls["volume"] != 1 || calls["network"] != 1 {
		t.Fatal(calls)
	}
	data, err := json.Marshal(r)
	if err != nil || r.Err() == nil || strings.Contains(string(data)+r.Err().Error(), private) {
		t.Fatal("unsafe or incomplete diagnostic")
	}
	for _, part := range []string{"Traefik provider blocked", "stacksmith_traefik-certificates blocked",
		"stacksmith_portainer-data blocked", "stacksmith_management unchecked"} {
		if !strings.Contains(r.Err().Error(), part) {
			t.Error("missing", part, r.Err())
		}
	}
	blocked, ok := errors.AsType[*ReadinessError](r.Err())
	if !ok || !slices.Equal(blocked.Report.Checks, r.Checks) {
		t.Fatal("lost the individual findings", r.Err())
	}
	if cause, ok := errors.AsType[progress.Failure](blocked); !ok || !errors.Is(blocked, cause) || blocked.Error() != cause.Error() {
		t.Fatal("lost the original failure", blocked)
	}
}

func TestOnlyReserveResourcesUsedByRole(t *testing.T) {
	for _, server := range []bool{false, true} {
		var r Readiness
		r.dockerResources(t.Context(), server, func(_ context.Context, _ string, args ...string) (string, error) {
			switch args[0] {
			case "volume":
				return "other_stacksmith_traefik-certificates\nstacksmith_portainer-data", nil
			case "network":
				if !server {
					t.Fatal("routing-only host checked an unrelated network")
				}
				return "stacksmith_management", nil
			default:
				return "", nil
			}
		})
		if (r.Err() != nil) != server || server && strings.Contains(r.Err().Error(), "traefik-certificates") {
			t.Fatal(r.Err())
		}
	}
}

func TestReadinessPortEvidence(t *testing.T) {
	const ip = "100.64.0.5"
	s := discovery.Snapshot{
		Containers: []discovery.Container{{Ports: []discovery.Port{
			{Protocol: "tcp", HostIP: "0.0.0.0", HostPort: 80},
			{Protocol: "tcp", HostIP: ip, HostPort: 443},
			{Protocol: "udp", HostIP: "0.0.0.0", HostPort: 8082},
		}}},
		Tailscale: discovery.Tailscale{ServeTCP: []int{80, 443, 9443}},
	}
	for _, tc := range []struct {
		name, address string
		port          int
		bindErr       error
		want          []string
	}{
		{"tailscale", ip, 443, nil, []string{"docker.blocked", "serve.blocked", "host.clear"}},
		{"secondary", "127.0.0.2", 443, nil, []string{"host.clear"}},
		{"secondary", "127.0.0.2", 80, syscall.EADDRINUSE, []string{"docker.blocked", "host.blocked"}},
		{"management", "127.0.0.1", 9443, nil, []string{"host.clear"}},
		{"health", "127.0.0.2", 8082, nil, []string{"host.clear"}},
		{"health", "127.0.0.2", 8082, syscall.EACCES, []string{"host.unchecked"}},
		{"tailscale", "", 443, nil, []string{"serve.blocked", "host.unchecked"}},
		{"tailscale", ip, 80, syscall.EADDRNOTAVAIL, []string{"docker.blocked", "serve.blocked", "host.unchecked"}},
	} {
		var r Readiness
		r.endpoint(&s, tc.name, tc.address, tc.port, func(addr netip.Addr, port int) error {
			if addr.String() != tc.address || !addr.Is4() || port != tc.port {
				t.Fatalf("unexpected endpoint %s:%d", addr, port)
			}
			return tc.bindErr
		})
		var got []string
		for _, check := range r.Checks {
			source, _, _ := strings.Cut(check.ID, ".")
			got = append(got, source+"."+check.Status)
		}
		if !slices.Equal(got, tc.want) || (r.Err() == nil) != slices.Equal(tc.want, []string{"host.clear"}) {
			t.Errorf("%s:%d: got %v, want %v", tc.address, tc.port, got, tc.want)
		}
	}
}

func TestReadinessRequiresKnownTailscaleAndServe(t *testing.T) {
	if (Readiness{}).Err() == nil {
		t.Fatal("empty evidence treated as a pass")
	}
	for _, tc := range []struct {
		known, connected, serve bool
		ip, status              string
	}{
		{false, false, false, "", "unchecked"},
		{true, false, true, "100.64.0.2", "blocked"},
		{true, true, true, "127.0.0.1", "blocked"},
		{true, true, true, "2001:db8::1", "blocked"},
		{true, true, false, "100.64.0.2", "unchecked"},
		{true, true, true, "100.64.0.2", "clear"},
	} {
		var r Readiness
		r.tailscale(discovery.Tailscale{Known: tc.known, Connected: tc.connected, ServeKnown: tc.serve, IPs: []string{tc.ip}})
		if (r.Err() == nil) != (tc.status == "clear") || r.Err() != nil && !strings.Contains(r.Err().Error(), tc.status) {
			t.Error(tc, r)
		}
	}
}
