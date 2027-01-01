package retire

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

func encoded(t *testing.T, x any) []byte {
	t.Helper()
	data, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPurgeReportsOnlyConfirmedEffectsBeforeFinalRemoval(t *testing.T) {
	c := Change{Target: "purge", Files: []file{{Class: history}, {Class: reviews}, {Class: executable}}}
	stop := "CLI removal is unconfirmed"
	if got := c.afterDataErasure(stop).Error(); got != stop+". Stopped before clearing local history" {
		t.Fatal(got)
	}
	c.Files = append(c.Files, file{Class: private}, file{Class: project})
	c.Record.Reviewed = []string{"portainer"}
	c.Record.Volumes = []resource{{Name: dataVolume}}
	stop = "Check the maintenance directory and lock. CLI removal was not attempted"
	got := c.afterDataErasure(stop).Error()
	for _, want := range []string{"Removed the reviewed services", "Erased the reviewed volumes and private files", stop, "before clearing local history"} {
		if !strings.Contains(got, want) {
			t.Error(got, want)
		}
	}
	if got := strings.Join(c.summary(), " "); strings.Count(got, "credentials") != 1 || !strings.Contains(got, "Compose files") {
		t.Fatal(got)
	}
}

func TestOnlyKnownLocalVolumesAndExclusiveNetworks(t *testing.T) {
	for _, name := range []string{dataVolume, certVolume} {
		v := volumeInspect{Name: name, CreatedAt: "2026-12-16T00:00:00Z", Mountpoint: "/var/lib/docker/volumes/" + name + "/_data",
			Scope: "local", Driver: "local", Labels: map[string]string{"com.docker.compose.project": "stacksmith", "com.docker.compose.volume": strings.TrimPrefix(name, "stacksmith_")}}
		owned, err := ownedVolume(name, encoded(t, v))
		if err != nil || owned.Name != name || !plan.ValidID.MatchString(owned.Digest) {
			t.Fatal(owned, err)
		}
		v.CreatedAt = "2026-12-16T00:04:00Z"
		if replacement, err := ownedVolume(name, encoded(t, v)); err != nil || replacement == owned {
			t.Fatal("a new volume inherited an approval", replacement, err)
		}
		for _, change := range []func(*volumeInspect){
			func(v *volumeInspect) { v.Name = "adopted" },
			func(v *volumeInspect) { v.Driver = "foreign" },
			func(v *volumeInspect) {
				v.Options = map[string]string{"type": "none", "o": "bind", "device": "/private"}
			},
			func(v *volumeInspect) { v.Mountpoint = "/shared" },
			func(v *volumeInspect) { v.Labels = map[string]string{"io.stacksmith.managed": "true"} },
		} {
			other := v
			change(&other)
			if _, err := ownedVolume(name, encoded(t, other)); err == nil {
				t.Fatal("accepted unknown volume", other)
			}
		}
	}
	id := strings.Repeat("a", 64)
	n := networkInspect{Name: management, ID: strings.Repeat("b", 64), Driver: "bridge", Scope: "local",
		Labels:     map[string]string{"com.docker.compose.project": "stacksmith", "com.docker.compose.network": "management-web"},
		Containers: map[string]json.RawMessage{id: json.RawMessage("{}")}}
	before, err := ownedNetwork(management, encoded(t, n), []string{id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownedNetwork(management, encoded(t, n), nil); !errors.Is(err, errShared) {
		t.Fatal("missed a shared network", err)
	}
	delete(n.Containers, id)
	after, err := ownedNetwork(management, encoded(t, n), nil)
	if err != nil || before != after {
		t.Fatal("expected only the endpoint to change", after, err)
	}
	n.Name = agentNet
	if _, err := ownedNetwork(agentNet, encoded(t, n), nil); err == nil {
		t.Fatal("used Server evidence for an Agent")
	}
	n.Labels = map[string]string{"io.stacksmith.managed": "true"}
	if _, err := ownedNetwork(agentNet, encoded(t, n), nil); err != nil {
		t.Fatal(err)
	}
}

func sampleContainer(t *testing.T, name string) containerInspect {
	t.Helper()
	id := strings.Repeat("c", 64)
	c, err := decodeContainer(id, encoded(t, map[string]any{
		"Id": id, "Name": "/" + name, "Image": "sha256:" + strings.Repeat("d", 64),
		"State": map[string]string{"Status": "running"}, "HostConfig": map[string]string{},
		"NetworkSettings": map[string]any{"Networks": map[string]any{}},
		"Config":          map[string]any{"Image": "example:latest", "Labels": map[string]string{"io.stacksmith.managed": "true"}},
		"Mounts":          []mount{},
	}))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRoleSpecificContainersAndCredentials(t *testing.T) {
	creds := map[string]string{"AGENT_SECRET": "synthetic-agent-key", "CLOUDFLARE_DNS_API_TOKEN": "synthetic-token"}
	for _, role := range []string{"server", "combined", "agent"} {
		for _, name := range []string{router, server, agent} {
			if role == "server" && name == agent || role == "agent" && name == server {
				continue
			}
			t.Run(role+"/"+name, func(t *testing.T) {
				c := sampleContainer(t, name)
				if c.matches(name, role, creds, true) {
					t.Fatal("a label authorized removal")
				}
				key := "AGENT_SECRET"
				bind := func(source, to string, write bool) {
					c.Mounts = append(c.Mounts, mount{Type: "bind", Source: source, Destination: to, RW: write})
				}
				volume := func(name, to string) {
					c.Mounts = append(c.Mounts, mount{Type: "volume", Source: "/var/lib/docker/volumes/" + name + "/_data", Destination: to, Name: name, RW: true})
				}
				if name != agent {
					files := core + "/traefik.yml"
					if role != "agent" {
						files = core + "/docker-compose.yml," + files
					}
					for k, v := range map[string]string{"project": "stacksmith", "project.working_dir": core, "project.config_files": files, "service": strings.TrimPrefix(name, "stacksmith_")} {
						c.Config.Labels["com.docker.compose."+k] = v
					}
				}
				switch name {
				case server:
					volume(dataVolume, "/data")
					bind(core+"/admin-password", "/run/secrets/bootstrap", false)
					bind(core+"/stacksmith.svg", "/public/stacksmith.svg", false)
					if role == "server" {
						bind("/var/run/docker.sock", "/var/run/docker.sock", true)
					}
				case agent:
					bind("/var/run/docker.sock", "/var/run/docker.sock", true)
					bind("/var/lib/docker/volumes", "/var/lib/docker/volumes", true)
				case router:
					key = "CLOUDFLARE_DNS_API_TOKEN"
					bind("/run/stacksmith", "/run/stacksmith", false)
					bind(core+"/dynamic", "/dynamic", false)
					bind(core+"/certs", "/certs", false)
					volume(certVolume, "/letsencrypt")
				}
				c.Config.Env = []string{key + "=" + creds[key]}
				if !c.matches(name, role, creds, true) || c.matches(name, role, map[string]string{key: "other"}, true) {
					t.Fatal("project credentials not bound to the installed container")
				}
				if name == server {
					// A v0.1 or v0.2 Server has no sign-in logo. Removing
					// that bind is a mismatch on a later definition.
					earlier := c
					earlier.Mounts = slices.DeleteFunc(slices.Clone(c.Mounts), func(m mount) bool {
						return m.Destination == "/public/stacksmith.svg"
					})
					if !earlier.matches(name, role, creds, false) || earlier.matches(name, role, creds, true) || c.matches(name, role, creds, false) {
						t.Fatal("logo mount does not match the installed Server definition")
					}
					earlier.Mounts = append(earlier.Mounts, mount{Type: "bind", Source: "/other", Destination: "/public/stacksmith.svg"})
					if earlier.matches(name, role, creds, true) || earlier.matches(name, role, creds, false) {
						t.Fatal("unknown mount accepted")
					}
				}
				before, err := decodeContainer(c.ID, encoded(t, c))
				if err != nil {
					t.Fatal(err)
				}
				slices.Reverse(c.Mounts)
				c.State.Status = "exited"
				after, err := decodeContainer(c.ID, encoded(t, c))
				if err != nil || before.identity() != after.identity() {
					t.Fatal("stop invalidated the same bindings", err)
				}
				c.State.Status = "running"
				c.Mounts[0].Source = "/different"
				if c.matches(name, role, creds, true) || before.identity() == c.identity() {
					t.Fatal("replaced mount accepted")
				}
			})
		}
	}
}

func TestOtherConsumersBlockRemoval(t *testing.T) {
	id := strings.Repeat("d", 64)
	s := services{Containers: []resource{{Name: server, ID: id}}, Network: resource{Name: management}, Filter: &unit{Name: socket}, Schedules: []unit{{Name: observerTimer}}}
	for _, change := range []func(containerInspect){
		func(c containerInspect) { c.Config.Labels["traefik.enable"] = "true" },
		func(c containerInspect) { c.Config.Labels["com.docker.compose.project"] = "stacksmith" },
		func(c containerInspect) { c.HostConfig.NetworkMode = "container:" + id[:12] },
		func(c containerInspect) { c.HostConfig.PidMode = "container:" + server },
		func(c containerInspect) { c.HostConfig.VolumesFrom = []string{server + ":ro"} },
		func(c containerInspect) { c.NetworkSettings.Networks[management] = json.RawMessage("{}") },
	} {
		c := sampleContainer(t, "consumer")
		change(c)
		if c.independent(s, false) {
			t.Fatal("shared consumer missed", c)
		}
	}
	c := sampleContainer(t, "consumer")
	for _, m := range []mount{
		{Type: "volume", Name: dataVolume}, {Type: "volume", Name: certVolume},
		{Type: "bind", Source: "/var/lib/docker/volumes"}, {Type: "bind", Source: "/run/stacksmith/docker.sock"},
		{Type: "bind", Source: "/var/run/stacksmith"}, {Type: "bind", Source: "/run/stacksmith-observer/health.json"},
		{Type: "bind", Source: "/etc/stacksmith/core/dynamic"}, {Type: "bind", Source: "/"},
	} {
		c.Mounts = []mount{m}
		if c.independent(s, false) {
			t.Fatal("missed shared mount", m)
		}
	}
	for source, allowed := range map[string]bool{
		"/srv/app": true, "/var/lib/stacksmith/services/notes/data": true, "/var/lib/stacksmith/services/notes/secrets.env": false,
		"/var/lib/stacksmith/services/notes": false, "/etc/stacksmith/agent-secret": false, "/var/lib/stacksmith/plans": false,
		"/var/lib/stacksmith-other": true, "/usr/local/bin/stacksmith-recover": false,
	} {
		c.Mounts = []mount{{Type: "bind", Source: source}}
		if c.independent(s, true) != allowed {
			t.Fatal(source, allowed)
		}
	}
}

func TestNoBroadForwardingOrExposure(t *testing.T) {
	const managed = `{"TCP":{"9001":{"TCPForward":"127.0.0.1:9001"}}}`
	if !routeMatches([]byte(managed), true) || !routeMatches([]byte("{}"), false) {
		t.Fatal("lost the exact private forward")
	}
	for _, v := range []string{
		"null", "{}", `{"TCP":{"9001":{"TCPForward":"other:9001"}}}`,
		`{"TCP":{"9001":{"TCPForward":"127.0.0.1:9001","TerminateTLS":"other"}}}`,
		strings.TrimSuffix(managed, "}") + `,"AllowFunnel":{"example.test:9001":true}}`,
		strings.TrimSuffix(managed, "}") + `,"Web":{"example.test:9001":{}}}`,
		strings.TrimSuffix(managed, "}") + `,"Foreground":{}}`,
	} {
		if routeMatches([]byte(v), true) {
			t.Fatal("accepted uncertain route", v)
		}
	}
}

func TestOnlyReviewedPrivateEntries(t *testing.T) {
	id := strings.Repeat("a", 64)
	e := Evidence{SetupID: id, Apps: []string{"notes"}, Plans: []string{id}, Recovery: map[string]plan.Request{id: {Action: "recover", Target: "notes"}}}
	for _, tc := range []struct {
		root, path string
		dir        bool
		class      string
	}{
		{settings, "agent-secret", false, private}, {settings, "cloudflare-token", false, private},
		{settings, "fleet.yml", false, ""}, {settings, "rollout.json", false, ""}, {settings, "rollout-key", false, ""},
		{settings, "core/.env", false, project}, {settings, "core/dynamic/site.toml", false, ""},
		{settings, "core/../custom", false, ""}, {settings, "recovery/notes.password", false, backup},
		{state.Home, "plans/" + id + ".discarded", false, history}, {state.Home, "plans/" + id + ".used", false, history},
		{state.Home, "plans/" + strings.Repeat("b", 64) + ".json", false, ""},
		{state.Home, "cli-recovery/" + id + ".history", false, reviews}, {state.Home, "cli-recovery/" + id + ".v2", false, reviews},
		{state.Home, "compose/" + id + "/docker-compose.yml", false, project},
		{state.Home, "services/notes/secrets.env", false, handoff}, {state.Home, "services/other/secrets.env", false, ""},
		{state.Home, "services/other", true, ""}, {state.Home, "services/notes/data", true, ""},
		{state.Home, "recovery/notes/restore-aaaaaaaaaaaa-123/notes.tar.gz", false, archive},
		{state.Home, "recovery/notes/restore-aaaaaaaaaaaa-123/other.tar.gz", false, ""},
		{state.Home, "recovery/notes/attempts/" + id + ".json", false, archive},
		{state.Home, "recovery/other/attempts/" + id + ".json", false, ""},
		{state.Home, "recovery/notes/repository", true, ""}, {state.Home, "recovery/notes/../../passwd", false, ""},
		{state.Home, ".pending-42", false, ""}, {maintenanceDir, "agent.new", false, ""},
		{state.Home, "lock", false, ""}, {"/etc", "agent-secret", false, ""},
	} {
		if got := e.classify(tc.root, tc.path, tc.dir); got != tc.class {
			t.Fatal(tc, "got", got)
		}
	}
	if (Evidence{}).classify(settings, "core/.env", false) != "" {
		t.Fatal("adopted project became erasable")
	}
}

func TestRetainFleetOwnerFiles(t *testing.T) {
	c := Change{Target: "purge"}
	for _, name := range []string{"fleet.yml", "rollout.json", "rollout-key"} {
		c.Coordinator = append(c.Coordinator, file{Path: settings + "/" + name, Digest: "private evidence"})
	}
	review := c.Impact()
	for _, f := range c.Coordinator {
		if !slices.Contains(review.Preserves, f.Path) || strings.Contains(strings.Join(review.Changes, " "), f.Path) {
			t.Fatal("fleet owner file missing or marked for erasure", f.Path)
		}
	}
	if strings.Contains(string(encoded(t, review)), "private evidence") {
		t.Fatal("leaked fleet owner evidence")
	}
	before := plan.Digest(c)
	c.Coordinator[0].Inode++
	if plan.Digest(c) == before {
		t.Fatal("replaced inventory retained its approval")
	}
}

func TestInventoryScopeAndProof(t *testing.T) {
	c := Change{Target: "purge", Record: Record{Host: "cedar", Role: "combined", Machine: plan.Digest("host"), SetupID: plan.Digest("setup"),
		Volumes: []resource{{Name: dataVolume, Digest: plan.Digest("data")}, {Name: certVolume, Digest: plan.Digest("acme")}}},
		Services: services{Filter: &unit{Name: socket}, Schedules: []unit{{Name: timer}}, Containers: []resource{{Name: router}, {Name: server}, {Name: agent}}},
		Files:    []file{{Path: settings + "/agent-secret", Class: private, Digest: "private evidence"}}}
	p := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: c.Target}, discovery.Snapshot{Host: "cedar"}, c, c.Impact())
	if !c.Record.Matches(p) || strings.Contains(string(encoded(t, p)), "private evidence") {
		t.Fatal("lost proof or leaked private contents")
	}
	text := strings.Join(p.Impact.Changes, " ")
	for _, expected := range []string{timer, server, agent, router, certVolume, dataVolume, "agent-secret", "operations.jsonl", "/usr/local/bin/stacksmith"} {
		if !strings.Contains(text, expected) {
			t.Fatal("scope missing", expected, text)
		}
	}
	c.Record.Volumes[0].Digest = plan.Digest("replacement")
	if c.Record.Matches(p) {
		t.Fatal("changed volumes reused an old proof")
	}
	for _, target := range []string{"services", "all"} {
		c.Target = target
		x := c.Impact()
		if !strings.Contains(strings.Join(x.Preserves, " "), dataVolume) || strings.Contains(strings.Join(x.Changes, " "), "Erase") {
			t.Fatal(x)
		}
	}
	if len((Change{Target: "services"}).Impact().Result()) == 0 {
		t.Fatal("empty installation requested a destructive approval")
	}
}

func TestInterruptionStopsAtFirstUnconfirmedStep(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		var order []int
		err := execute(ctx, []step{
			{"the schedule", func() error {
				order = append(order, 1)
				if cancelled {
					cancel()
				}
				return nil
			}},
			{"the Agent", func() error { order = append(order, 2); return errors.New("synthetic-private-command") }},
			{"the CLI", func() error { t.Fatal("advanced past an unconfirmed step"); return nil }},
		})
		cancel()
		if err == nil || !strings.Contains(err.Error(), "Confirmed the schedule") || !strings.Contains(err.Error(), "the Agent") ||
			strings.Contains(err.Error(), "private-command") || cancelled != (len(order) == 1) {
			t.Fatal(order, err)
		}
	}
}
