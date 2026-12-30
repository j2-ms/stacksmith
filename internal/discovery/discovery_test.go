package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

var agentID = strings.Repeat("a", 64)
var serverID = strings.Repeat("b", 64)
var local = Snapshot{Host: "test", OS: "linux", Arch: "arm64"}

func fixture(t *testing.T) probes {
	t.Helper()
	reply := func(data string, v any) error {
		if err := json.Unmarshal([]byte(data), v); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	return probes{
		docker: func(_ context.Context, path string, v any) error {
			switch path {
			case "/version":
				return reply(`{"ApiVersion":"1.51"}`, v)
			case "/v1.51/containers/json?all=1":
				return reply(`[{"Id":"`+serverID+`"},{"Id":"`+agentID+`"}]`, v)
			case "/v1.51/containers/" + agentID + "/json":
				return reply(`{
					"Id":"`+agentID+`","Name":"/portainer_agent","Image":"sha256:`+agentID+`",
					"State":{"Status":"running","Health":{"Status":"healthy","Log":["PRIVATE"]}},
					"Config":{"Image":"portainer/agent:2.99.1","Env":["AGENT_SECRET=PRIVATE","FOO=PRIVATE"],"Labels":{"note":"PRIVATE"}},
					"NetworkSettings":{"Ports":{"9001/tcp":[{"HostIp":"127.0.0.1","HostPort":"9001"}]},"Networks":{"private":{},"bridge":{}}},
					"HostConfig":{"ReadonlyRootfs":true},
					"Mounts":[{"Type":"bind","Source":"/PRIVATE/docker.sock","Destination":"/var/run/docker.sock"},{"Type":"bind","Source":"/","Destination":"/host","RW":true}]
				}`, v)
			case "/v1.51/containers/" + serverID + "/json":
				return reply(`{
					"Id":"`+serverID+`","Name":"/management","Image":"sha256:`+serverID+`",
					"State":{"Status":"running"},
					"Config":{"Image":"portainer/portainer-ce:latest","Cmd":["--flag=PRIVATE"],
						"Labels":{"com.docker.compose.project":"core","com.docker.compose.service":"portainer","com.docker.compose.project.working_dir":"/PRIVATE","io.stacksmith.managed":"true"}},
					"NetworkSettings":{"Ports":{"9000/tcp":null},"Networks":{"private":{}}},"HostConfig":{},
					"Mounts":[{"Type":"volume","Name":"portainer-data","Source":"/PRIVATE"}]
				}`, v)
			default:
				t.Fatalf("unexpected Docker request %s", path)
			}
			return nil
		},
		read: func(path string) ([]byte, error) {
			switch path {
			case configPath:
				return []byte(`{"status_url":"https://mgmt.example.com/api/status","core":{"directory":"/PRIVATE","files":["/PRIVATE/compose.yaml"],"project":"core","portainer_without_backup":true}}`), nil
			case scriptPath:
				return []byte("PRIVATE"), nil
			case stateDir + "portainer.json":
				return []byte(`{"pending":{"token":"PRIVATE"}}`), nil
			case stateDir + "agent.json", stateDir + "traefik.json", stateDir + "agent.new", stateDir + "portainer.new", stateDir + "traefik.new":
				return nil, fs.ErrNotExist
			default:
				t.Fatalf("unexpected filesystem read %s", path)
			}
			return nil, nil
		},
		run: func(_ context.Context, cmd string, args ...string) ([]byte, error) {
			switch cmd + " " + strings.Join(args, " ") {
			case "systemctl show --no-pager --all --property=" + timerFields + " " + TimerName:
				return []byte(`LoadState=loaded
ActiveState=active
UnitFileState=enabled
NextElapseUSecRealtime=Wed 2026-12-30 04:09:45 UTC
NextElapseUSecMonotonic=infinity
TimersCalendar={ OnCalendar=*-*-* 04:00:00 UTC ; next_elapse=PRIVATE }
RandomizedDelayUSec=15min`), nil
			case "systemctl show --no-pager --all --property=" + serviceFields + " " + ServiceName:
				return []byte("LoadState=loaded\nActiveState=inactive\nResult=success\nExecMainExitTimestampMonotonic=350000"), nil
			case "tailscale status --json --peers=false":
				return []byte(`{"BackendState":"Running","TailscaleIPs":["fd7a:115c:a1e0::1","100.64.0.1"],"User":"PRIVATE"}`), nil
			case "tailscale serve status --json":
				return []byte(`{"TCP":{"9001":{"TCPForward":"127.0.0.1:9001"},"443":{"HTTPS":true}},"Web":{"PRIVATE":{}}}`), nil
			default:
				t.Fatalf("unexpected command %s %v", cmd, args)
			}
			return nil, nil
		},
	}
}

func collectTest(t *testing.T, p probes) Snapshot {
	t.Helper()
	s, err := collect(context.Background(), local, p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]any{s, Diagnose(s)})
	if err != nil || strings.Contains(string(b), "PRIVATE") {
		t.Fatal("snapshot leaked a redaction marker or failed to serialize")
	}
	return s
}

func assertStatus(t *testing.T, s Snapshot, id, status string) {
	t.Helper()
	for _, f := range Diagnose(s) {
		if f.ID == id && f.Status == status {
			return
		}
	}
	t.Fatalf("missing %s %s in %+v", id, status, Diagnose(s))
}

func TestReadOnlyAdoption(t *testing.T) {
	p := fixture(t)
	s := collectTest(t, p)
	if !s.Docker || s.Role != "combined" || len(s.Issues) != 0 || len(s.Containers) != 2 {
		t.Fatalf("inventory %+v", s)
	}
	if !reflect.DeepEqual(s, collectTest(t, p)) {
		t.Fatal("unstable host inventory")
	}
	server, agent := s.Containers[0], s.Containers[1]
	if agent.Kind != "agent" || agent.Owner != "unknown" || !agent.DockerSocket || !agent.AgentSecret || !agent.ReadOnly || agent.Ports[0].HostIP != "127.0.0.1" || agent.Networks[0] != "bridge" {
		t.Fatal(agent)
	}
	if server.Kind != "portainer" || server.Owner != "stacksmith" || server.Service != "portainer" || server.Volumes[0] != "portainer-data" {
		t.Fatal(server)
	}
	m := s.Maintenance
	if !m.Installed || !m.TimerKnown || !m.Enabled || !m.Active || m.Schedule != "*-*-* 04:00:00 UTC" || m.RandomDelay != "15min" || !m.Core || !m.PortainerAutoUpdate || m.StatusURL != "https://mgmt.example.com/api/status" || !m.ConfigKnown || len(m.ScriptSHA256) != 64 || m.Pending[0] != "portainer" {
		t.Fatal(m)
	}
	ts := s.Tailscale
	if !ts.Known || !ts.Connected || ts.IPs[0] != "100.64.0.1" || !ts.ServeKnown || !ts.AgentForward || ts.ServeTCP[0] != 443 {
		t.Fatal(ts)
	}
	assertStatus(t, s, "maintenance.pending", "failed")
	assertStatus(t, s, "network.agent.loopback", "passed")
	assertStatus(t, s, "agent.management-connectivity", "unverified")
	assertStatus(t, s, "maintenance.portainer-without-backup", "recommendation")
}

func TestInventoryInvalidatesOnChange(t *testing.T) {
	p := fixture(t)
	docker := p.docker
	listed := false
	p.docker = func(ctx context.Context, path string, v any) error {
		if strings.HasSuffix(path, "?all=1") {
			if listed {
				return json.Unmarshal([]byte("[]"), v)
			}
			listed = true
		}
		return docker(ctx, path, v)
	}
	s := collectTest(t, p)
	if s.Docker || s.Role != "unknown" {
		t.Fatal("claimed complete inventory during replacement")
	}
	assertStatus(t, s, "docker.inventory-changed", "unverified")
}

func TestIncompleteEvidence(t *testing.T) {
	err := errors.New("PRIVATE")
	p := probes{
		docker: func(context.Context, string, any) error { return err },
		read:   func(string) ([]byte, error) { return nil, err },
		run:    func(context.Context, string, ...string) ([]byte, error) { return nil, err },
	}
	s := collectTest(t, p)
	if s.Docker || s.Tailscale.Known || s.Maintenance.ConfigKnown || s.Maintenance.TimerKnown {
		t.Fatal(s)
	}
	for _, id := range []string{"inventory.docker", "maintenance.config-unreadable", "maintenance.timer-unknown", "maintenance.journal-unreadable", "tailscale.status-unknown"} {
		assertStatus(t, s, id, "unverified")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := collect(ctx, local, p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestConfigStatusURL(t *testing.T) {
	for _, u := range []string{"http://a/api/status", "https://PRIVATE@a/api/status", "https://a/api/status?PRIVATE", "https://a/api/status#PRIVATE", "https://a/PRIVATE", "https://a:65536/api/status", "https://[fe80::1%25PRIVATE]/api/status"} {
		var m Maintenance
		if parseConfig([]byte(`{"status_url":"`+u+`"}`), &m) || m.ConfigKnown || m.StatusURL != "" {
			t.Fatal("accepted unsafe status URL")
		}
	}
	var agent Maintenance
	if !parseConfig([]byte(`{"status_url":"https://[::1]:9443/api/status"}`), &agent) || agent.Core {
		t.Fatal(agent)
	}
}

func TestReportAgentBindings(t *testing.T) {
	for _, ip := range []string{"", "0.0.0.0", "::", "192.168.1.2", "100.64.0.2"} {
		s := collectTest(t, fixture(t))
		agent := &s.Containers[1]
		agent.Ports = append(agent.Ports, Port{HostPort: 19001, HostIP: ip, ContainerPort: 9001, Protocol: "tcp"})
		assertStatus(t, s, "network.agent.unrestricted-bind", "failed")
		for _, f := range Diagnose(s) {
			if f.ID == "network.agent.loopback" && f.Status == "passed" {
				t.Fatal("false pass on second bind")
			}
		}
	}
}

func TestComposeTraefik(t *testing.T) {
	var raw inspect
	if err := json.Unmarshal([]byte(`{
		"Name":"/traefik","Image":"sha256:`+agentID+`","State":{"Status":"running"},
		"Config":{"Image":"docker.io/library/traefik:v3.5","Cmd":["--api.insecure=true"],"Labels":{
			"com.docker.compose.project":"core","com.docker.compose.service":"traefik","com.docker.compose.project.working_dir":"/data/compose/123",
			"traefik.http.routers.dashboard.service":"api@internal","traefik.http.routers.dashboard.middlewares":"secure-headers@docker"
		}},"HostConfig":{"CapAdd":["CAP_SYS_TIME"],"NetworkMode":"host"},
		"NetworkSettings":{"Networks":{"host":{}}},
		"Mounts":[{"Type":"bind","Source":"/var/run/docker.sock","Destination":"/run/api"}]
	}`), &raw); err != nil {
		t.Fatal(err)
	}
	c, ok := container(raw)
	if !ok || c.Owner != "portainer" || c.Kind != "traefik" || !c.DockerSocket || !c.HostNetwork {
		t.Fatal(c)
	}
	s := Snapshot{Containers: []Container{c}}
	assertStatus(t, s, "traefik.dashboard", "recommendation")
	assertStatus(t, s, "traefik.insecure-api", "failed")
	assertStatus(t, s, "container.capabilities", "recommendation")
	assertStatus(t, s, "container.docker-socket", "recommendation")
	delete(raw.Config.Labels, "com.docker.compose.project.working_dir")
	c, _ = container(raw)
	if c.Owner != "compose" {
		t.Fatal(c.Owner)
	}
}

func TestBoundedReads(t *testing.T) {
	if _, err := limitedRead(strings.NewReader(strings.Repeat("x", MaxProbeBytes+1))); err == nil {
		t.Fatal("unbounded input")
	}
	if _, err := new(cappedBuffer).Write(make([]byte, MaxProbeBytes+1)); err == nil {
		t.Fatal("unbounded command")
	}
}

func TestSocketDirectoryBinds(t *testing.T) {
	var raw inspect
	if err := json.Unmarshal([]byte(`{
		"Name":"/client","Image":"sha256:`+agentID+`","State":{"Status":"running"},
		"Config":{"Image":"client:1"},"HostConfig":{},"NetworkSettings":{},
		"Mounts":[{"Type":"bind","Destination":"/host"}]
	}`), &raw); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"/", "/var", "/var/run", "/run", "/run/", "/private/docker.sock", "/run/user", "/var/lib"} {
		for _, rw := range []bool{true, false} {
			raw.Mounts[0].Source, raw.Mounts[0].RW = source, rw
			c, ok := container(raw)
			exposed := source != "/run/user" && source != "/var/lib"
			if !ok || c.DockerSocket != exposed || c.WritableHostRoot != (source == "/" && rw) {
				t.Fatalf("source %s rw %v: %+v", source, rw, c)
			}
		}
	}
}

func TestUnsupportedServeSections(t *testing.T) {
	for _, config := range []string{
		`{"Foreground":{"session":{"AllowFunnel":{"host:9001":true}}}}`,
		`{"Services":{"svc:app":{"TCP":{"443":{"HTTPS":true}}}}}`,
		`{"Future":{}}`,
	} {
		p := fixture(t)
		run := p.run
		p.run = func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
			if cmd == "tailscale" && args[0] == "serve" {
				return []byte(config), nil
			}
			return run(ctx, cmd, args...)
		}
		var s Snapshot
		observeTailscale(t.Context(), &s, p)
		if !s.Tailscale.Known || s.Tailscale.ServeKnown || !hasIssue(s, "tailscale.serve-unknown") {
			t.Fatalf("accepted %s: %+v", config, s)
		}
	}
}
