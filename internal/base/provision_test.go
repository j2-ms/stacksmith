package base

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"go.yaml.in/yaml/v3"
)

func TestConfigBoundaries(t *testing.T) {
	const join = "server: admin.mydomain.test\n"
	const email = "email: admin@mydomain.test\n"
	const server = join + email + "adminIPs: [100.64.0.2]\n"
	for _, tc := range []struct {
		target, config string
		accepted       bool
	}{
		{"combined", server + "agentIPs: [100.64.0.3]", true},
		{"server", server + "agentIPs: [100.64.0.2]", false},
		{"server", server + "agentIPs: [100.64.0.3,100.64.0.3]", false},
		{"server", server + "agentIPs: [192.168.0.1]", false},
		{"server", server + "routing: true", false},
		{"server", server + "forwardAgent: true", false},
		{"server", server + "server: evil.test", false},
		{"server", strings.ReplaceAll(server, "mydomain.test", "example.net"), false},
		{"server", strings.ReplaceAll(server, "admin@", "admin$@"), false},
		{"join", join, true},
		{"join", join + "forwardAgent: true\nrouting: true\n" + email, true},
		{"join", join + email, false},
		{"join", join + "routing: true", false},
		{"join", server, false},
		{"join", "server: https://admin.mydomain.test", false},
		{"join", "server: admin.mydomain.test:9443", false},
		{"join", "server: a.-example.test", false},
		{"join", "server: 127.0.0.1", false},
		{"join", join + strings.Repeat(" ", 65536), false},
	} {
		if _, err := parse([]byte(tc.config), tc.target); (err == nil) != tc.accepted {
			t.Errorf("role %s: accepted=%v, wanted %v", tc.target, err == nil, tc.accepted)
		}
	}
	key := fresh()
	if !validToken(key) || key == fresh() {
		t.Fatal("generated credential rejected or repeated")
	}
	for _, bad := range []string{"", key[:31], strings.Repeat("x", 64), "change_me" + key, key + "\nfoo=bar", key + "$"} {
		if validToken(bad) {
			t.Error("accepted invalid token")
		}
	}
}

func TestRolesAndProvider(t *testing.T) {
	for _, combined := range []bool{false, true} {
		data, err := serverCompose(combined)
		if err != nil {
			t.Fatal(err)
		}
		var spec struct{ Services map[string]any }
		if err = yaml.Unmarshal(data, &spec); err != nil || len(spec.Services) != 1 || spec.Services["portainer"] == nil {
			t.Fatal("invalid Server Compose", err)
		}
		if strings.Contains(string(data), "docker.sock") == combined || !strings.Contains(string(data), "--admin-password-file") || strings.Contains(string(data), "ports:") {
			t.Fatal("unexpected Server exposure")
		}
		args := strings.Join(agentArgs("2.3.4", combined), " ")
		want := "--network stacksmith_agent"
		if combined {
			want = "--network stacksmith_management"
		}
		for _, expected := range []string{want, "--publish 127.0.0.1:9001:9001", "--env-file /dev/stdin", "portainer/agent:2.3.4"} {
			if !strings.Contains(args, expected) {
				t.Errorf("missing %s", expected)
			}
		}
		if strings.Contains(args, "AGENT_SECRET") || strings.Contains(args, "--privileged") {
			t.Fatal("unsafe launch")
		}
	}
	router, err := asset("traefik.yml")
	if err != nil || !strings.Contains(string(router), "unix:///run/stacksmith/docker.sock") || strings.Contains(string(router), "/var/run/docker.sock") || !strings.Contains(string(router), "127.0.0.2:8082") {
		t.Fatal("router discovery or ping misconfigured")
	}
	if (Change{Target: "join"}).routing() || !(Change{Target: "join", ServerConfig: Config{Routing: true}}).routing() {
		t.Fatal("agent routing must be opt-in")
	}
}

func TestPortainerUsesLocalLogo(t *testing.T) {
	var logo struct {
		XMLName xml.Name `xml:"svg"`
		Width   int      `xml:"width,attr"`
		Height  int      `xml:"height,attr"`
		Title   string   `xml:"defs>g>svg>title"`
	}
	if err := xml.Unmarshal(stacksmith.PortainerLogo(), &logo); err != nil || logo.Width != 155 ||
		logo.Height != 55 || logo.Title != "Stacksmith" {
		t.Fatalf("unexpected Portainer logo: %+v, %v", logo, err)
	}
	for _, combined := range []bool{false, true} {
		data, err := serverCompose(combined)
		if err != nil {
			t.Fatal(err)
		}
		// Compose also accepts short volume syntax. Check the long syntax
		// specifically to keep the logo a single read-only file.
		var spec struct {
			Services map[string]struct {
				Command string
				Volumes []any
			}
		}
		if err := yaml.Unmarshal(data, &spec); err != nil {
			t.Fatal(err)
		}
		server := spec.Services["portainer"]
		if !strings.HasSuffix(server.Command, "--logo https://${PORTAINER_ADMIN_AUTHORITY:?Set management host and optional port}/stacksmith.svg") {
			t.Fatal("expected the management origin for Portainer's logo")
		}
		count := 0
		for _, volume := range server.Volumes {
			v, _ := volume.(map[string]any)
			if v["target"] != "/public/stacksmith.svg" {
				continue
			}
			bind, _ := v["bind"].(map[string]any)
			if v["type"] != "bind" || v["source"] != "./stacksmith.svg" || v["read_only"] != true ||
				bind["create_host_path"] != false {
				t.Fatal("expected a read-only logo file")
			}
			count++
		}
		if count != 1 {
			t.Fatal("missing or duplicate logo mount")
		}
	}
}

func TestRefuseTakeover(t *testing.T) {
	for _, s := range []discovery.Snapshot{
		{Maintenance: discovery.Maintenance{Installed: true}},
		{Issues: []string{"maintenance.timer-unknown"}},
	} {
		if s.MaintenanceBlocker() == nil {
			t.Fatal("unverified maintenance permitted")
		}
	}
	for _, s := range []discovery.Snapshot{
		{Containers: []discovery.Container{{Project: "stacksmith"}}},
		{Containers: []discovery.Container{{Kind: "portainer"}}},
		{Containers: []discovery.Container{{Name: "portainer_agent"}}},
		{Containers: []discovery.Container{{Kind: "traefik"}}},
	} {
		if !containerCollision(s, true) {
			t.Fatal("existing deployment not detected")
		}
	}
	ts := discovery.Tailscale{ServeKnown: true}
	if !vacantAgentTCP(ts) {
		t.Fatal("empty Serve")
	}
	ts.AgentFunnel = true
	if vacantAgentTCP(ts) || vacantAgentTCP(discovery.Tailscale{ServeKnown: true, ServeTCP: []int{9001}}) || vacantAgentTCP(discovery.Tailscale{}) {
		t.Fatal("unsafe Tailscale exposure")
	}
	s := discovery.Snapshot{Containers: []discovery.Container{{Ports: []discovery.Port{{HostIP: "::", HostPort: 443, Protocol: "tcp"}}}}}
	if !dockerBinding(s.Containers, "127.0.0.2", 443) || dockerBinding(s.Containers, "127.0.0.1", 9001) {
		t.Fatal("conflicting binding decision")
	}
}

func TestPostflight(t *testing.T) {
	s := discovery.Snapshot{Docker: true, Containers: []discovery.Container{
		{Project: "stacksmith", Name: "stacksmith_traefik", Kind: "traefik", HostNetwork: true, State: "running", Owner: "stacksmith"},
	}}
	if !CheckCoreState(s, "join") || CheckCoreState(s, "server") {
		t.Fatal("unexpected routing mode")
	}
	s.Containers = append(s.Containers, discovery.Container{Project: "stacksmith", Name: "stacksmith_portainer", Kind: "portainer", AgentSecret: true, Networks: []string{"stacksmith_management"}, State: "running", Owner: "stacksmith"})
	if !CheckCoreState(s, "combined") || CheckCoreState(s, "server") {
		t.Fatal("unexpected combined mode")
	}
	s.Containers[1].DockerSocket = true
	if CheckCoreState(s, "combined") || !CheckCoreState(s, "server") {
		t.Fatal("unexpected direct socket")
	}
	s.Containers[0].DockerSocket = true
	if CheckCoreState(s, "server") {
		t.Fatal("unsafe provider")
	}
	s.Containers = append(s.Containers, discovery.Container{Name: "portainer_agent", Kind: "agent", State: "running", Owner: "stacksmith", DockerSocket: true, AgentSecret: true, Networks: []string{"stacksmith_agent"}, Ports: []discovery.Port{{HostIP: "127.0.0.1", ContainerPort: 9001, HostPort: 9001, Protocol: "tcp"}}})
	if !CheckAgentState(s, false) || CheckAgentState(s, true) {
		t.Fatal("unexpected Agent network")
	}
	s.Containers[2].Ports[0].HostIP = "0.0.0.0"
	if CheckAgentState(s, false) {
		t.Fatal("unsafe Agent listener")
	}
}

func TestCancelBeforeActions(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Plan(ctx, discovery.Snapshot{}, "join", "", "admin.mydomain.test")
	if !errors.Is(err, context.Canceled) || !errors.Is(Apply(ctx, Change{}), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if !errors.Is(waitFor(ctx, 5, func() bool { t.Fatal("attempt after cancellation"); return false }, ""), context.Canceled) {
		t.Fatal("wait after cancellation")
	}
	if _, err = serverVersion(t.Context(), "admin.mydomain.test", "127.0.0.1"); err == nil {
		t.Fatal("accepted loopback")
	}
}
