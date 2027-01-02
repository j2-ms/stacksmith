package maintenance

import (
	"bytes"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

const status = "https://management.example.com/api/status"

var image = "sha256:" + strings.Repeat("a", 64)

func example(t *testing.T, role string, installed bool) (discovery.Snapshot, []byte) {
	t.Helper()
	s := discovery.Snapshot{OS: "linux", Docker: true, Role: role}
	if role != "agent" {
		s.Containers = append(s.Containers,
			discovery.Container{Kind: "portainer", ID: strings.Repeat("c", 64), Name: "stacksmith_portainer", Project: "stacksmith", Service: "portainer", Image: "portainer/portainer-ce:latest", ImageID: image, State: "running", ConfigHash: "a"},
			discovery.Container{Kind: "traefik", ID: strings.Repeat("b", 64), ImageID: shaID("2"), Name: "stacksmith_traefik", Project: "stacksmith", Service: "traefik", Image: "traefik:latest", State: "running", ConfigHash: "b"})
	}
	if role != "server" {
		s.Containers = append(s.Containers, discovery.Container{Kind: "agent", ID: strings.Repeat("d", 64), ImageID: shaID("3"), Name: "portainer_agent", Image: "portainer/agent:2.99.1", State: "running", Ports: []discovery.Port{{HostIP: "127.0.0.1", HostPort: 9001, ContainerPort: 9001, Protocol: "tcp"}}})
	}
	if installed {
		s.Maintenance = discovery.Maintenance{
			Installed: true, ConfigKnown: true, StatusURL: status, ScriptSHA256: sum(script(role != "server", "", "")),
			TimerKnown: true, TimerState: "inactive", TimerFileState: "disabled", NextRunKnown: true, ServiceState: "inactive",
		}
	}
	cfg, err := newConfig(s, []byte(status+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	return s, cfg
}

func TestWaitForIdleUpdaterBeforeResume(t *testing.T) {
	for _, result := range []string{"exit-code", "timeout", "signal"} {
		s, cfg := example(t, "agent", true)
		s.Maintenance.ServiceResult = result
		if _, err := prepare(s, "enable", cfg, nil); err == nil || !strings.Contains(err.Error(), "failed") {
			t.Fatalf("accepted direct enable after a failed run: %+v", s.Maintenance)
		}
	}
	for _, target := range []string{"enable", "agent-v2.99.2"} {
		for _, change := range []func(*discovery.Maintenance){
			func(m *discovery.Maintenance) { m.ServiceState = "activating" },
			func(m *discovery.Maintenance) { m.TimerState = "failed" },
			func(m *discovery.Maintenance) { m.NextRunKnown = false },
			func(m *discovery.Maintenance) { m.NextRun = "2026-12-30T04:00:00Z" },
		} {
			s, cfg := example(t, "agent", true)
			change(&s.Maintenance)
			if _, err := prepare(s, target, cfg, nil); err == nil {
				t.Fatalf("accepted %s for %+v", target, s.Maintenance)
			}
		}
	}
}

func TestTargets(t *testing.T) {
	for _, role := range []string{"server", "agent", "combined"} {
		for _, target := range []string{"install", "enable", "update"} {
			s, cfg := example(t, role, target != "install")
			if bytes.Contains(cfg, []byte(": true")) {
				t.Fatal("unsafe configuration")
			}
			c, err := prepare(s, target, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.WithAgent != (role != "server") || c.Impact.BackupRequired || c.ConfigDigest == "" || c.ScriptDigest == "" {
				t.Fatal(c)
			}
			if len(c.Impact.Review()) == 0 || len(c.Impact.Result()) > 0 {
				t.Fatalf("missing decision for %s %s", role, target)
			}
			checks := strings.Join(c.Impact.ReviewChecks(), " ")
			if strings.Count(checks, "Server version over HTTPS") != 1 ||
				strings.Contains(checks, "Compose") != (role != "agent") ||
				strings.Contains(checks, "Agent's health and version") != (role != "server") ||
				strings.Contains(checks, "timer activity and the boot setting") != (target == "enable") ||
				strings.Contains(checks, " or agent health") {
				t.Fatalf("%s %s checks: %s", role, target, checks)
			}
			if c.Impact.Verification[0] != "validate Compose ownership and HTTPS status or agent health" {
				t.Fatal("the saved verification record changed", c.Impact.Verification)
			}
			review := strings.Join(c.Impact.Review(), " ")
			if strings.Contains(review, "Restart Traefik only if") != (target != "install" && role != "agent") ||
				strings.Contains(review, "No downgrades") != (target != "install" && role != "server") ||
				strings.Contains(review, "enable it at boot") != (target == "enable") ||
				strings.Contains(review, "missed run") != (target == "enable") ||
				strings.Contains(review, "rollback") != (target != "install") {
				t.Fatalf("%s %s review: %s", role, target, review)
			}
			if target == "install" && len(c.Impact.Restarts) > 0 {
				t.Fatal("installation restarted services")
			}
			if target == "update" && role == "server" && strings.Join(c.Impact.Restarts, "") != "stacksmith_traefik" {
				t.Fatal(c)
			}
			if target == "update" && role == "combined" && len(c.Impact.Restarts) != 2 {
				t.Fatal(c)
			}
		}
	}
}

func TestPreserveExistingJobs(t *testing.T) {
	// Scheduler ownership compares the exact bytes installed before the
	// manual Server expiry checks (1c53b9f). Preserve both variants.
	for withAgent, want := range map[bool]string{
		false: "e1ee61d85879cccdf5dfa4cddd11f7ec208ef0abd0f6a6e8e622b4915f90a906",
		true:  "d538ecd953e1d2cc0d51e705a04ffa46938bbd8c0cb3b3824b606c3fe55a46e6",
	} {
		if sum(script(withAgent, "", "")) != want {
			t.Fatal("installed scheduler changed")
		}
	}
	s, cfg := example(t, "combined", true)
	s.Maintenance.ScriptSHA256 = sum(lf(legacy))
	cfg = bytes.Replace(cfg, []byte(": false"), []byte(": true"), 1)
	for _, target := range []string{"install", "enable", "other"} {
		if _, err := prepare(s, target, cfg, nil); err == nil {
			t.Fatal(target)
		}
	}
	c, err := prepare(s, "update", cfg, nil)
	if err != nil || c.ServerImage != "" {
		t.Fatal("ordinary update must leave legacy server alone", err)
	}
	if review := strings.Join(c.Impact.Review(), " "); !strings.Contains(review, "Scheduling stays unchanged") ||
		!strings.Contains(review, "legacy updater can still update the Server without a backup") {
		t.Fatal("manual run hid the independent legacy policy", review)
	}
	s.Maintenance.ScriptSHA256 = "unknown"
	if _, err := prepare(s, "update", cfg, nil); err == nil {
		t.Fatal("unrecognized update job accepted")
	}
	s.Maintenance.ScriptSHA256 = c.ScriptDigest
	s.Maintenance.Pending = []string{"portainer"}
	if _, err := prepare(s, "update", cfg, nil); err == nil {
		t.Fatal("unresolved transaction accepted")
	}
}

func TestServerUpdateRequiresALocalServerBeforeBackupChecks(t *testing.T) {
	for _, role := range []string{"agent", "server", "combined"} {
		s, cfg := example(t, role, true)
		for i := range s.Containers {
			if s.Containers[i].Kind == "portainer" {
				s.Containers[i].ImageID = ""
			}
		}
		_, err := prepare(s, "update-server", cfg, func(string) (recovery.VerifiedBackup, error) {
			t.Fatal("attempted backup verification without a confirmed Server image")
			return recovery.VerifiedBackup{}, nil
		})
		if err == nil || err.Error() != "Cannot confirm the Portainer Server image and Compose project. Check the running service." ||
			errors.Is(err, ErrAgentOnlyServerUpdate) != (role == "agent") {
			t.Fatal(role, err)
		}
	}
}

func TestServerBackupGate(t *testing.T) {
	s, cfg := example(t, "server", true)
	proof := proofFixture()
	for _, verify := range []func(string) (recovery.VerifiedBackup, error){
		func(string) (recovery.VerifiedBackup, error) { return recovery.VerifiedBackup{}, errors.New("missing") },
		func(string) (recovery.VerifiedBackup, error) {
			return recovery.VerifiedBackup{Expires: proof.Expires}, nil
		},
		func(string) (recovery.VerifiedBackup, error) {
			return recovery.VerifiedBackup{Digest: proof.Digest}, nil
		},
		func(string) (recovery.VerifiedBackup, error) {
			return recovery.VerifiedBackup{Digest: proof.Digest, Expires: time.Now()}, nil
		},
	} {
		if _, err := prepare(s, "update-server", cfg, verify); err == nil {
			t.Fatal("accepted invalid receipt")
		}
	}
	c, err := prepare(s, "update-server", cfg, func(got string) (recovery.VerifiedBackup, error) {
		if got != image {
			t.Fatal("wrong image")
		}
		return proof, nil
	})
	if err != nil || !c.Impact.BackupRequired || c.Receipt != proof.Digest || c.backupExpires != proof.Expires || len(c.Impact.Restarts) != 1 || c.Impact.Restarts[0] != "stacksmith_portainer" {
		t.Fatal(c, err)
	}
	if checks := strings.Join(c.Impact.ReviewChecks(), " "); !strings.Contains(checks, "matches the backup before replacement") ||
		!strings.Contains(checks, "HTTPS after startup") || strings.Contains(checks, "Traefik") || strings.Contains(checks, "Agent") {
		t.Fatal("Server replacement checks", checks)
	}
	old := c
	old.backupExpires = time.Time{}
	if plan.Digest(old) != plan.Digest(c) || bytes.Equal(invocation(old), invocation(c)) {
		t.Fatal("runtime deadline must affect only the invoked policy")
	}
}

func TestServerUpdateBackupDeadline(t *testing.T) {
	s, cfg := example(t, "combined", true)
	proof := proofFixture()
	proof.Expires = time.Unix(4_000_000_000, 123_456_789)
	c, err := prepare(s, "update-server", cfg, func(string) (recovery.VerifiedBackup, error) { return proof, nil })
	if err != nil {
		t.Fatal(err)
	}
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
		if _, err := exec.LookPath(python); err != nil {
			t.Skip("Python unavailable")
		}
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "testdata/update_server.py")
	cmd.Stdin = bytes.NewReader(invocation(c))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestPinnedAgentRollout(t *testing.T) {
	s, cfg := example(t, "agent", true)
	c, err := prepare(s, "agent-v2.99.2", cfg, nil)
	if err != nil || !bytes.Contains(invocation(c), []byte(`if current != "2.99.2":`)) || len(c.Impact.Restarts) != 1 {
		t.Fatal(c, err)
	}
	for _, fact := range []string{"Portainer Server 2.99.2", "No downgrades", "interrupts management", "timer stays off", "rollback"} {
		if !strings.Contains(strings.Join(c.Impact.Review(), " "), fact) {
			t.Fatal("missing Agent decision", fact, c.Impact.Review())
		}
	}
	if checks := strings.Join(c.Impact.ReviewChecks(), " "); strings.Contains(checks, "Compose") ||
		!strings.Contains(checks, "Agent's health and version") || !strings.Contains(checks, "connection in Portainer") {
		t.Fatal("standalone Agent checks", checks)
	}
	if _, err = prepare(s, "agent-vlatest", cfg, nil); err == nil {
		t.Fatal("unpinned agent accepted")
	}
	s.Maintenance.Enabled = true
	if _, err = prepare(s, c.Target, cfg, nil); err == nil {
		t.Fatal("competing timer accepted")
	}
	s, cfg = example(t, "combined", true)
	if _, err = prepare(s, c.Target, cfg, nil); err == nil {
		t.Fatal("combined update accepted")
	}
}

func TestRefuseUnsupportedTargets(t *testing.T) {
	s, cfg := example(t, "agent", true)
	for _, u := range []string{"http://management", "https://bad@management", "https://mgmt.a/admin", "https://mgmt.a/api/status?a"} {
		if _, err := newConfig(s, []byte(u)); err == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
	for _, change := range []func(*discovery.Container){
		func(c *discovery.Container) { c.Project = "managed" },
		func(c *discovery.Container) { c.Name = "other" },
		func(c *discovery.Container) { c.Ports = nil },
		func(c *discovery.Container) { c.State = "exited" },
		func(c *discovery.Container) { c.Image = "portainer/agent:latest" },
		func(c *discovery.Container) { c.Volumes = []string{"unknown"} },
	} {
		original := s.Containers[0]
		change(&s.Containers[0])
		if _, err := prepare(s, "update", cfg, nil); err == nil {
			t.Fatal("unsupported agent accepted")
		}
		s.Containers[0] = original
	}
}

func TestEmbeddedPythonPolicy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("embedded updater needs Python on Linux")
	}
	for _, tc := range []struct {
		agent    bool
		server   string
		expected string
	}{
		{false, "", "traefik"}, {true, "", "traefik,agent"}, {true, image, "portainer"},
	} {
		// Use a private module name so the embedded main() cannot run.
		program := script(tc.agent, tc.server, strings.Repeat("c", 64))
		program = append(program, []byte(`
class Fake(Updater):
    def __init__(self):
        self.config={"core":{"portainer_without_backup":True}}
        self.calls=[]
    def agent(self,*,check=False):self.calls.append("agent")
    def core_update(self,name,*,check=False):self.calls.append(name)
    def state(self,name):return {}
fake=Fake()
fake.run()
print(",".join(fake.calls))
`)...)
		cmd := exec.Command("python3", "-I", "-B", "-c", "import sys; exec(compile(sys.stdin.read(), 'updater.py', 'exec'), {'__name__':'test'})")
		cmd.Stdin = bytes.NewReader(program)
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != tc.expected {
			t.Fatalf("%v %s", err, out)
		}
	}
}
