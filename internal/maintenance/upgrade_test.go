package maintenance

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func upgradeInstallation(t *testing.T, role string, routing, scheduled bool) discovery.Snapshot {
	t.Helper()
	s, _ := example(t, role, scheduled)
	s.Host, s.Arch = "compute", "amd64"
	s.Tailscale = discovery.Tailscale{Known: true, Connected: true, ServeKnown: true, IPs: []string{"100.64.0.9"}}
	if !scheduled {
		s.Maintenance = discovery.Maintenance{TimerKnown: true, TimerState: "absent", ServiceState: "absent"}
	}
	if role == "agent" && routing {
		s.Containers = append(s.Containers, discovery.Container{Kind: "traefik", Name: "stacksmith_traefik", Project: "stacksmith", Service: "traefik", Image: "traefik:latest", State: "running"})
	}
	for i := range s.Containers {
		c := &s.Containers[i]
		c.Owner = "stacksmith"
		c.ID = strings.Repeat(string("abc"[i]), 64)
		c.ImageID = shaID(string("123"[i]))
		if c.Kind != "agent" {
			c.ConfigHash = strings.Repeat("f", 64)
		}
		switch c.Kind {
		case "portainer":
			c.Volumes = []string{"stacksmith_portainer-data"}
			c.DockerSocket = role == "server"
			c.Networks = []string{"stacksmith_management"}
			c.AgentSecret = true
		case "agent":
			c.DockerSocket, c.AgentSecret = true, true
			c.Networks = []string{"stacksmith_agent"}
			if role == "combined" {
				c.Networks = []string{"stacksmith_management"}
			}
		case "traefik":
			c.Volumes = []string{"stacksmith_traefik-certificates"}
			c.HostNetwork = true
		}
	}
	return s
}

func upgradeFixture(t *testing.T, role string, routing, scheduled bool) (discovery.Snapshot, Upgrade) {
	t.Helper()
	s := upgradeInstallation(t, role, routing, scheduled)
	// Another router must remain out of scope, even on an Agent-only host.
	s.Containers = append(s.Containers, discovery.Container{Kind: "traefik", Project: "other", Owner: "compose", Name: "unrelated-router", Image: "traefik:v3.0.0"})
	before := plan.Digest(s)
	components, err := managedServices(s, routing)
	if err != nil || before != plan.Digest(s) {
		t.Fatal("could not identify managed services", err)
	}
	u := Upgrade{Host: s.Host, Arch: s.Arch, Role: s.Role, Services: components, Scheduled: scheduled, Settings: "private digest", Server: recovery.Server{Host: "admin.mydomain.test", Address: "100.64.0.9", Version: "2.99.1", InstanceID: "instance"}}
	if routing {
		u.RouterAddress = s.Tailscale.IPs[0]
	}
	if role == "agent" {
		u.Server.Address = "100.64.0.8"
		u.Server.Version = "2.99.2"
	}
	for i := range u.Services {
		c := &u.Services[i]
		c.StartedAt = "2026-01-02T12:34:56.123456789Z"
		c.Current = "2.99.1"
		if c.Name == "traefik" {
			c.Current = "3.5.1"
		}
	}
	return s, u
}

func fixtureRegistry(t *testing.T, u Upgrade, current bool) registry {
	t.Helper()
	return registry{
		manifest: func(_ context.Context, ref, arch string) (candidate, error) {
			if arch != u.Arch {
				t.Fatal("wrong platform")
			}
			for i, c := range u.Services {
				repo, _, _ := strings.Cut(c.Reference, ":")
				version := "2.99.2"
				if c.Name == "traefik" {
					version = "3.5.2"
				}
				if ref == repo+":"+version || c.Name != "agent" && ref == c.Reference || current && ref == c.Reference {
					if current {
						return candidate{shaID("c"), c.ImageID}, nil
					}
					return candidate{shaID(string("456"[i])), shaID(string("789"[i]))}, nil
				}
			}
			t.Errorf("unexpected manifest %s", ref)
			return candidate{}, errors.New("wrong target")
		},
		tags: func(_ context.Context, repo string) ([]byte, error) {
			for i, c := range u.Services {
				if c.Reference == repo+":latest" {
					version := "2.99.2"
					if c.Name == "traefik" {
						version = "3.5.2"
					}
					return []byte(`{"results":[` + hubFixture(u.Arch, version, shaID(string("456"[i]))) + "]}"), nil
				}
			}
			t.Errorf("unexpected public tags for %s", repo)
			return nil, errors.New("wrong target")
		},
	}
}

func proofFixture() recovery.VerifiedBackup {
	return recovery.VerifiedBackup{
		Digest: strings.Repeat("e", 64), Snapshot: strings.Repeat("f", 64),
		Origin: "https://admin.mydomain.test:9443", Listener: "127.0.0.1:9443", Expires: time.Now().Add(time.Hour),
	}
}

func TestOneReviewCoversOnlyLocalManagedServices(t *testing.T) {
	for _, tc := range []struct {
		role    string
		routing bool
		want    string
	}{
		{"server", true, "portainer,traefik"}, {"combined", true, "portainer,agent,traefik"},
		{"agent", true, "agent,traefik"}, {"agent", false, "agent"},
	} {
		for _, scheduler := range []string{"absent", "Core", "legacy"} {
			t.Run(tc.want+"/"+scheduler, func(t *testing.T) {
				s, u := upgradeFixture(t, tc.role, tc.routing, scheduler != "absent")
				if scheduler == "legacy" {
					s.Maintenance.ScriptSHA256 = sum(lf(legacy))
					s.Maintenance.PortainerAutoUpdate = true
				}
				before := plan.Digest(s)
				calls := 0
				err := u.review(t.Context(), s, fixtureRegistry(t, u, false), func(_ context.Context, observed discovery.Snapshot, endpoint recovery.Server, imageID string) (recovery.VerifiedBackup, error) {
					calls++
					if endpoint != u.Server || imageID != u.Services[0].ImageID || plan.Digest(observed) != before {
						t.Fatal("wrong backup identity")
					}
					return proofFixture(), nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if plan.Digest(s) != before {
					t.Fatal("scheduler or discovery changed")
				}
				wantBackup := tc.role != "agent"
				if u.Impact.BackupRequired != wantBackup || (calls == 1) != wantBackup || calls > 1 {
					t.Fatal("wrong backup gate", calls)
				}
				var names []string
				for _, c := range u.Services {
					names = append(names, c.Name)
					if c.current() || c.Target == c.Current || !slices.Contains(u.Impact.Restarts, c.label()) {
						t.Fatal(c, u.Impact)
					}
					if c.Name == "agent" && c.Target != "2.99.2" {
						t.Fatal("Agent must match proposed Server")
					}
				}
				if strings.Join(names, ",") != tc.want || len(u.Impact.Restarts) != len(names) {
					t.Fatal("wrong scope", u)
				}
				if wantBackup && !strings.Contains(strings.Join(u.Impact.Verification, " "), u.Backup.Snapshot) {
					t.Fatal("missing backup proof")
				}
				if wantBackup {
					checks := strings.Join(u.Impact.ReviewChecks(), " ")
					if !strings.Contains(checks, "HTTPS") || strings.Contains(checks, u.Backup.Snapshot) || strings.Contains(checks, "Valid until") {
						t.Fatal("verbose duplicated the backup or lost the service checks", checks)
					}
				}
				if strings.Contains(u.Impact.Downtime, "migration") != wantBackup ||
					strings.Contains(u.Impact.Downtime, "Traefik") != tc.routing ||
					strings.Contains(u.Impact.Downtime, "Agent") != (tc.role != "server") {
					t.Error("incorrect outage scope", u.Impact.Downtime)
				}
				brief := strings.Join(u.Impact.Review(), " ")
				if !strings.Contains(brief, u.Impact.Downtime) || !strings.Contains(brief, "failure") ||
					strings.Contains(brief, "backup restore") != wantBackup || strings.Contains(brief, "Never downgrade") != wantBackup ||
					strings.Contains(brief, "attempts rollback") != (tc.routing || tc.role != "server") ||
					strings.Contains(brief, u.Backup.Expires.UTC().Format("2 Jan, 15:04:05 UTC")) != wantBackup || strings.Contains(brief, "sha256:") {
					t.Error("incomplete service review", brief)
				}
				for _, c := range u.Services {
					if !strings.Contains(brief, "Restart "+c.label()+" "+c.Current+" with "+c.Target) {
						t.Error("missing proposed restart", brief)
					}
				}
			})
		}
	}
}

func TestUpgradeCoexistsOnlyWithTheMatchingScheduler(t *testing.T) {
	for _, role := range []string{"server", "combined", "agent"} {
		s, data := example(t, role, true)
		s.Maintenance.Core = role != "agent"
		cfg, ok := parseConfig(data)
		if !ok {
			t.Fatal("invalid fixture")
		}
		if role == "agent" {
			cfg.Core = &coreConfig{Project: "stacksmith", Directory: coreDir, Files: []string{coreDir + "/traefik.yml"}}
		}
		core := script(role != "server", "", "")
		if upgradeOwner(s, cfg, data, core) != coreJob {
			t.Fatal("matching Core scheduler rejected", role)
		}
		other := script(role == "server", "", "")
		s.Maintenance.ScriptSHA256 = sum(other)
		if upgradeOwner(s, cfg, data, other) != absent {
			t.Fatal("scheduler for a different role accepted", role)
		}
		s.Maintenance.ScriptSHA256 = sum(lf(legacy))
		legacyData := bytes.Replace(data, []byte(": false"), []byte(": true"), 1)
		if upgradeOwner(s, cfg, legacyData, lf(legacy)) != legacyJob {
			t.Fatal("matching legacy scheduler rejected", role)
		}
		cfg.StatusURL = "https://other.example.com/api/status"
		if upgradeOwner(s, cfg, legacyData, lf(legacy)) != absent {
			t.Fatal("scheduler with different Server accepted")
		}
	}
}

func TestUpgradeScriptAcceptsTheReviewedConfiguration(t *testing.T) {
	// Inspect the generated call without running the privileged entry point.
	// Instantiating LocalUpgrade only validates the in-memory configuration.
	s, u := upgradeFixture(t, "combined", true, false)
	data, err := newConfig(s, []byte(u.Server.StatusURL()))
	if err != nil {
		t.Fatal(err)
	}
	u.Config, _ = parseConfig(data)
	if err = u.review(t.Context(), s, fixtureRegistry(t, u, false), func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error) {
		proof := proofFixture()
		proof.Expires = time.Unix(4_000_000_000, 123_456_789)
		return proof, nil
	}); err != nil {
		t.Fatal(err)
	}
	script, err := u.upgradeScript("prepared")
	if err != nil || !bytes.Contains(script, []byte(`env["DOCKER_CONFIG"] = "/etc/stacksmith/docker"`)) ||
		bytes.Contains(script, []byte("/var/lib/stacksmith-maintenance/docker")) {
		t.Fatal("wrong Docker configuration", err)
	}
	if runtime.GOOS != "linux" {
		t.Skip("embedded Python requires Linux")
	}
	prefix, invocation, ok := bytes.Cut(script, []byte("\nrun_upgrade(json.loads("))
	if !ok {
		t.Fatal("missing invocation")
	}
	preflight := []byte(`
def inspect_settings(spec, step, root):
    assert step == "prepared" and root == "/var/lib/stacksmith-maintenance"
    policy = LocalUpgrade(spec, root, docker=object())
    assert spec["Server"]["Host"] == "admin.mydomain.test"
    assert policy.config["status_url"] == "https://admin.mydomain.test/api/status"
    assert list(policy.services) == spec["Downloads"] == ["portainer", "agent", "traefik"]
    assert policy.services["agent"]["Target"] == policy.services["portainer"]["Target"] == "2.99.2"
    assert policy.services["portainer"]["Proposed"]["Manifest"].startswith("sha256:")
    assert spec["Backup"]["Listener"] == "127.0.0.1:9443" and spec["ExpiresNS"] == 4_000_000_000_123_456_789
    print("verified")
inspect_settings(json.loads(`)
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-")
	cmd.Stdin = bytes.NewReader(bytes.Join([][]byte{prefix, preflight, invocation}, nil))
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "verified" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestDifferentImageAtSameVersionStillNeedsAServiceReview(t *testing.T) {
	_, u := upgradeFixture(t, "server", true, false)
	for i := range u.Services {
		c := &u.Services[i]
		c.Target, c.Proposed.Manifest = c.Current, shaID("f")
	}
	u.Backup = proofFixture()
	impact := u.impact()
	brief := strings.Join(impact.Review(), " ")
	if !impact.BackupRequired || strings.Count(brief, "different image at the same version") != len(u.Services) ||
		!strings.Contains(brief, "database migration") || strings.Contains(brief, "is current") {
		t.Fatal(brief)
	}
}

func TestReviewAndExecutionIdentifyDifferentChecks(t *testing.T) {
	ctx := t.Context()
	if backupPhase(ctx) != recovery.ForReview || backupPhase(WithResults(ctx, func([]Result) {})) != recovery.AfterApproval {
		t.Fatal("lost the distinction between review and approval")
	}
	for target, want := range map[string]string{
		"update-server": "Server updater", "agent-v2.33.3": "Portainer Agent",
		"update": "service maintenance", "install": "Checking", "enable": "Checking",
	} {
		if phase := updaterPhase(target); !strings.Contains(phase, want) {
			t.Fatal(target, phase)
		}
	}
}

func TestCurrentServerNeedsNoBackup(t *testing.T) {
	s, u := upgradeFixture(t, "combined", true, false)
	fail := func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error) {
		t.Fatal("Server is current")
		return recovery.VerifiedBackup{}, nil
	}
	if err := u.review(t.Context(), s, fixtureRegistry(t, u, true), fail); err != nil || len(u.Impact.Changes) != 0 || len(u.Impact.Restarts) != 0 || u.Impact.BackupRequired {
		t.Fatal(err, u.Impact)
	}
	brief := strings.Join(u.Impact.Review(), " ")
	if len(u.Impact.Result()) != len(u.Services) {
		t.Fatal(brief)
	}
	checks := strings.Join(u.Impact.ReviewChecks(), " ")
	if !strings.Contains(checks, "HTTPS") || !strings.Contains(checks, "Agent access separately") ||
		strings.Contains(checks, "Match the local Agent") || strings.Contains(checks, "restart") {
		t.Fatal("current services should not get replacement instructions", checks)
	}
	for _, c := range u.Services {
		if !strings.Contains(brief, c.label()+" "+c.Current) {
			t.Fatal("Current version missing", brief)
		}
	}
	if len((Upgrade{}).impact().Result()) != 0 {
		t.Fatal("empty inventory cannot establish that this host is current")
	}
	results := make([]Result, len(u.Services))
	err := u.run(t.Context(), results, func(Upgrade, string) (string, Upgrade, error) {
		t.Fatal("unexpected service replacement")
		return "", Upgrade{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Status != "current" {
			t.Fatal(r)
		}
	}
}

func TestUncertainOwnershipAndCompetingMaintenanceStopReview(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*discovery.Snapshot)
	}{
		{"missing inventory", func(s *discovery.Snapshot) { s.Docker = false }},
		{"ambiguous", func(s *discovery.Snapshot) { s.Containers = append(s.Containers, s.Containers[0]) }},
		{"pinned", func(s *discovery.Snapshot) { s.Containers[0].Image = "portainer/portainer-ce:2.3.4" }},
		{"hash missing", func(s *discovery.Snapshot) { s.Containers[1].ConfigHash = "" }},
		{"stopped", func(s *discovery.Snapshot) { s.Containers[2].State = "exited" }},
		{"unknown owner", func(s *discovery.Snapshot) { s.Containers[2].Owner = "unknown" }},
		{"unexpected service", func(s *discovery.Snapshot) {
			s.Containers = append(s.Containers, discovery.Container{Kind: "other", Project: "stacksmith"})
		}},
		{"unsafe mount", func(s *discovery.Snapshot) { s.Containers[1].DockerSocket = true }},
		{"missing data", func(s *discovery.Snapshot) { s.Containers[0].Volumes = nil }},
		{"other certificate volume", func(s *discovery.Snapshot) { s.Containers[1].Volumes = []string{"other"} }},
		{"extra volume", func(s *discovery.Snapshot) { s.Containers[0].Volumes = append(s.Containers[0].Volumes, "other") }},
		{"capability", func(s *discovery.Snapshot) { s.Containers[1].Capabilities = []string{"SYS_ADMIN"} }},
		{"privileged Agent", func(s *discovery.Snapshot) { s.Containers[2].Privileged = true }},
		{"unexpected port", func(s *discovery.Snapshot) { s.Containers[0].Ports = []discovery.Port{{HostPort: 9443}} }},
		{"wrong interface", func(s *discovery.Snapshot) { s.Containers[2].Ports[0].HostIP = "0.0.0.0" }},
		{"competing work", func(s *discovery.Snapshot) { s.Maintenance.ServiceState = "activating" }},
		{"pending recovery", func(s *discovery.Snapshot) { s.Maintenance.Pending = []string{"portainer"} }},
		{"pending rollback", func(s *discovery.Snapshot) {
			s.Containers = append(s.Containers, discovery.Container{Name: "portainer_agent__stacksmith_previous"})
		}},
		{"unreadable", func(s *discovery.Snapshot) { s.Issues = []string{"maintenance.journal-unreadable"} }},
		{"timer unknown", func(s *discovery.Snapshot) { s.Maintenance.TimerKnown = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := upgradeInstallation(t, "combined", true, true)
			tc.mutate(&s)
			if _, err := managedServices(s, true); err == nil {
				t.Fatal("accepted unsafe upgrade")
			}
		})
	}
	s := upgradeInstallation(t, "agent", true, false)
	if _, err := managedServices(s, false); err == nil {
		t.Fatal("managed router without protected project")
	}
	s = upgradeInstallation(t, "agent", false, false)
	if _, err := managedServices(s, true); err == nil {
		t.Fatal("project exists without its running router")
	}
}

func TestReviewStopsBeforeAnyMutationWhenBackupUnavailable(t *testing.T) {
	for _, want := range []error{recovery.ErrBackupRequired, errors.New("private receipt unreadable"), context.Canceled} {
		s, u := upgradeFixture(t, "combined", true, false)
		got := u.review(t.Context(), s, fixtureRegistry(t, u, false), func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error) {
			return recovery.VerifiedBackup{}, want
		})
		if !errors.Is(got, want) || len(u.Impact.Changes) != 0 {
			t.Fatal("unexpected approval", got)
		}
	}
}

func TestUpgradeChecksEveryOutcomeAndStopsLaterSteps(t *testing.T) {
	tests := []struct {
		fault string
		calls int
		want  string
	}{
		{"", 3, "changed,changed,changed"},
		{"expired", 0, "skipped,skipped,skipped"},
		{"expired during Server checks", 1, "skipped,skipped,skipped"},
		{"expired with changed Server", 1, "unconfirmed,skipped,skipped"},
		{"expired with failed inspection", 1, "unconfirmed,skipped,skipped"},
		{"interrupted", 1, "unconfirmed,skipped,skipped"},
		{"wrong image", 1, "unconfirmed,skipped,skipped"},
		{"wrong Server", 1, "unconfirmed,skipped,skipped"},
		{"wrong version", 1, "unconfirmed,skipped,skipped"},
		{"other target changed", 1, "unconfirmed,skipped,skipped"},
		{"other target restarted", 1, "unconfirmed,skipped,skipped"},
		{"missing start time", 1, "unconfirmed,skipped,skipped"},
		{"Agent restored", 2, "changed,restored,skipped"},
		{"Agent reports expiry", 2, "changed,unconfirmed,skipped"},
		{"router failed", 3, "changed,changed,unconfirmed"},
		{"cancel after Server", 1, "changed,skipped,skipped"},
	}
	for _, tc := range tests {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s, u := upgradeFixture(t, "combined", true, false)
			err := u.review(ctx, s, fixtureRegistry(t, u, false), func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error) {
				return proofFixture(), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.fault == "expired" {
				u.Backup.Expires = time.Now()
			}
			var results []Result
			for _, c := range u.Services {
				results = append(results, Result{Component: c.Name, Status: "skipped"})
			}
			before := u.installed()
			calls := 0
			err = u.run(ctx, results, func(active Upgrade, name string) (string, Upgrade, error) {
				i := calls
				calls++
				c := u.Services[i]
				if name != c.Name || name == "agent" && active.Server.Version != c.Target ||
					!slices.Equal(active.Services[:i], before.Services[:i]) {
					t.Fatal("wrong order or unverified Server")
				}
				after := before.installed()
				row := &after.Services[i]
				row.Current, row.ImageID, row.ContainerID = c.Target, c.Proposed.Config, strings.Repeat("f", 64)
				row.StartedAt = "2026-01-02T12:34:57Z"
				switch name {
				case "portainer":
					after.Server.Version = c.Target
					switch tc.fault {
					case "expired during Server checks":
						return "backup-expired", before, nil
					case "expired with changed Server":
						return "backup-expired", after, nil
					case "expired with failed inspection":
						return "backup-expired", before, stopped
					case "interrupted":
						return "", Upgrade{}, context.Canceled
					case "wrong image":
						row.ImageID = shaID("f")
					case "wrong Server":
						after.Server.InstanceID = "other"
					case "wrong version":
						after.Server.Version = "8.8.8"
					case "other target changed":
						after.Services[1].ContainerID = "different"
					case "other target restarted":
						after.Services[1].StartedAt = row.StartedAt
					case "missing start time":
						row.StartedAt = ""
					case "cancel after Server":
						cancel()
					}
				case "agent":
					if tc.fault == "Agent reports expiry" {
						return "backup-expired", before, nil
					}
					if tc.fault == "Agent restored" {
						after.Services[i] = before.Services[i]
						after.Services[i].StartedAt = "2026-01-02T12:34:58Z"
						return "restored", after, nil
					}
					row.Reference = "portainer/agent:" + c.Target
				case "traefik":
					if tc.fault == "router failed" {
						return "unconfirmed", before, nil
					}
				}
				before = after
				return "changed", after, nil
			})
			var got []string
			for _, result := range results {
				got = append(got, result.Status)
			}
			expired := tc.fault == "expired" || tc.fault == "expired during Server checks"
			if expired != errors.Is(err, expiredBackup) {
				t.Fatalf("wrong backup result: %v", err)
			}
			if strings.Join(got, ",") != tc.want || (tc.fault == "") != (err == nil) || calls != tc.calls || !ValidResults(results) {
				t.Fatalf("got %v, calls %d, error %v", results, calls, err)
			}
			if tc.fault == "Agent restored" && results[1].Restart != "yes" {
				t.Fatal("restored Agent restarted under its original container ID", results)
			}
		})
	}
}

func TestUpgradeRechecksEarlierUptimeDuringAnotherReplacement(t *testing.T) {
	for _, want := range []string{"yes", "unknown", "no"} {
		t.Run(want, func(t *testing.T) {
			s, u := upgradeFixture(t, "agent", true, false)
			u.Server.Version = u.Services[0].Current
			if err := u.review(t.Context(), s, fixtureRegistry(t, u, true), nil); err != nil {
				t.Fatal(err)
			}
			u.Services[1].Proposed = candidate{shaID("d"), shaID("e")}
			rows := make([]Result, len(u.Services))
			err := u.run(t.Context(), rows, func(active Upgrade, name string) (string, Upgrade, error) {
				if name != "traefik" {
					t.Fatal("unexpected replacement")
				}
				after := active.installed()
				after.Services[1].ContainerID, after.Services[1].ImageID = strings.Repeat("e", 64), shaID("e")
				after.Services[1].StartedAt = "2026-01-02T12:35:00Z"
				switch want {
				case "yes":
					after.Services[0].StartedAt = "2026-01-02T12:34:57Z"
				case "unknown":
					return "", Upgrade{}, stopped
				}
				return "changed", after, nil
			})
			if (err == nil) != (want == "no") || !ValidResults(rows) || rows[0].Status != "current" || rows[0].Restart != want {
				t.Fatal("wrong restart evidence for earlier service", rows, err)
			}
			if strings.Contains(rows[0].Summary(), "during a later step") != (want == "yes") ||
				strings.Contains(rows[0].Summary(), "No restart during this check.") != (want == "no") {
				t.Fatal(rows[0].Summary())
			}
		})
	}
}

func TestNeverClaimDatabaseRollbackOrContinueAfterFailure(t *testing.T) {
	for _, invalid := range [][]Result{
		nil, {{Component: "agent", Status: "changed"}, {Component: "agent", Status: "current"}}, {{Component: "portainer", Status: "restored"}, {Component: "traefik", Status: "skipped"}},
		{{Component: "agent", Status: "unconfirmed"}, {Component: "traefik", Status: "changed"}}, {{Component: "agent", Status: "skipped"}, {Component: "traefik", Status: "unconfirmed"}},
		{{Component: "other", Status: "current"}}, {{Component: "agent", Status: "not sure"}},
		{{Component: "agent", Status: "current", Restart: "unknown"}},
		{{Component: "agent", Status: "current", Restart: "yes"}},
	} {
		if ValidResults(invalid) {
			t.Fatal("accepted ambiguous results", invalid)
		}
	}
}
