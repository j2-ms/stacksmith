package base

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestManagementAccess(t *testing.T) {
	const common = "server: admin.mydomain.test\nemail: ops@mydomain.test\n"
	const devices = "adminIPs: [100.64.0.2]\n"
	const local = "adminAccess: loopback\n"
	for _, role := range []string{"server", "combined"} {
		for _, invalid := range []string{"", "adminIPs: []", "adminAccess: disabled", "adminAccess: false",
			"adminAccess: external", "adminIPs: [100.64.0.0/10]", devices + local,
			local + "agentIPs: [127.0.0.1]", local + "adminAccess: loopback"} {
			if _, err := parse([]byte(common+invalid), role); err == nil {
				t.Errorf("%s accepted ambiguous or missing access %q", role, invalid)
			}
		}
		for _, access := range []string{devices, local} {
			config, err := parse([]byte(common+access+"agentIPs: [100.64.0.3]"), role)
			if err != nil {
				t.Fatal(err)
			}
			env := config.managementEnv("100.64.0.1")
			summary := strings.Join(config.AccessSummary("100.64.0.1"), "\n")
			router, err := config.traefikCompose()
			var spec struct {
				Services map[string]struct{ Command []string }
			}
			if err != nil || yaml.Unmarshal(router, &spec) != nil {
				t.Fatal("invalid router Compose")
			}
			flags := spec.Services["traefik"].Command
			if slices.Contains(flags, "--entrypoints.portainer-local.address=127.0.0.1:9443") != (access == local) {
				t.Fatal("unexpected management listener")
			}
			entry, admin, status, authority := "websecure-tailscale", "100.64.0.2", "100.64.0.1,100.64.0.3", config.Server
			if access == local {
				entry, admin, authority = "portainer-local", "127.0.0.1", config.Server+":9443"
				if !strings.Contains(summary, "cannot verify") || !strings.Contains(summary, "127.0.0.1:9443") ||
					!slices.Contains(flags, "--entrypoints.websecure-tailscale.asdefault=true") {
					t.Fatal(summary)
				}
			} else {
				status += "," + admin
			}
			for _, item := range []string{"PORTAINER_ADMIN_ENTRYPOINT=" + entry, "PORTAINER_ADMIN_AUTHORITY=" + authority,
				"PORTAINER_ADMIN_RANGES=" + admin, "PORTAINER_STATUS_RANGES=" + status} {
				if !slices.Contains(env, item) {
					t.Errorf("missing %s from %v", item, env)
				}
			}
			for _, item := range []string{"https://" + authority, "authentication", "GET /api/status", "100.64.0.3"} {
				if !strings.Contains(summary, item) {
					t.Errorf("missing %q from %q", item, summary)
				}
			}
		}
	}
	if _, err := parse([]byte("server: admin.mydomain.test\n"+local), "join"); err == nil {
		t.Fatal("accepted admin policy on Agent")
	}
}

func TestSetupAnswersStayPrivateAndRoundTrip(t *testing.T) {
	s := ServerSetup{Config: Config{Server: "admin.mydomain.test", Email: "ops@mydomain.test", AdminAccess: Loopback}}
	key := fresh()
	for _, bad := range []string{key + "!", key + "\nline", "/private/" + key} {
		if err := s.SetToken(bad); err == nil || strings.Contains(err.Error(), key) {
			t.Fatal("accepted or disclosed an invalid input")
		}
	}
	if err := s.SetToken(key); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), key) {
		t.Fatal("token in setup metadata")
	}
	config, err := yaml.Marshal(s.Config)
	if err != nil || strings.Contains(string(config), key) || strings.Contains(string(config), "adminIPs") {
		t.Fatal("unexpected settings")
	}
	if _, err := parse(config, "server"); err != nil {
		t.Fatal(err)
	}
	s.saved.token = key
	if err := s.SetToken(fresh()); err == nil {
		t.Fatal("accepted replacement credential")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Save(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
