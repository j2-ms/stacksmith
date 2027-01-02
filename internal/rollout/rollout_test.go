package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

type harness struct {
	coordinator
	legacy    bool
	clock     time.Time
	stored    Progress
	snapshots map[string]discovery.Snapshot
	applied   []string
	plans     map[string]string
	unhealthy string
	server    string
	calls     int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	cfg := settings{Server: "https://management.example.com", Endpoints: map[string]int{"charlie": 10, "alpha": 11, "bravo": 12}, BatchSize: 2}
	h := &harness{clock: time.Unix(1800000000, 0).UTC(), snapshots: map[string]discovery.Snapshot{}, plans: map[string]string{}, server: "2.99.2"}
	h.inv = fleet.Inventory{SchemaVersion: 1, Hosts: map[string]fleet.Host{"core": {Address: "core.ts.net", Role: "combined"}}}
	h.config = cfg
	for n, id := range cfg.Endpoints {
		h.inv.Hosts[n] = fleet.Host{Role: "agent", Address: n + ".ts.net"}
		h.snapshots[n] = discovery.Snapshot{
			SchemaVersion: 1, Host: n, Docker: true, Role: "agent", OS: "linux",
			Maintenance: discovery.Maintenance{Installed: true, ConfigKnown: true, TimerKnown: true, StatusURL: cfg.Server + "/api/status"},
			Containers:  []discovery.Container{{ID: fmt.Sprintf("%064x", id), Kind: "agent", Name: "portainer_agent", Image: "portainer/agent:2.99.1", State: "running"}},
		}
	}
	h.now = func() time.Time { return h.clock }
	h.status = func(context.Context) (string, error) { return h.server, nil }
	h.check = func(ctx context.Context, id int, a discovery.Container) error {
		for n, endpoint := range h.config.Endpoints {
			if endpoint == id && h.snapshots[n].Containers[0].ID == a.ID && !(h.unhealthy == n && slices.Contains(h.applied, n)) {
				return nil
			}
		}
		return errors.New("unverified")
	}
	h.save = func(p Progress) error {
		b, _ := json.Marshal(p)
		h.stored = Progress{}
		return json.Unmarshal(b, &h.stored)
	}
	h.remote = func(ctx context.Context, inv fleet.Inventory, n string, args []string) ([]fleet.Result, error) {
		h.calls++
		if n == "" || inv.Hosts[n].Role != "agent" {
			t.Fatalf("unscoped or non-agent call: %q", n)
		}
		var reply any
		switch args[0] {
		case "discover":
			reply = h.snapshots[n]
		case "plan":
			if !slices.Equal(args, []string{"plan", "maintenance", "agent-v2.99.2"}) {
				t.Fatalf("unbound plan %v", args)
			}
			p := plan.New(h.clock, plan.Request{Action: "maintenance", Target: args[2]}, h.snapshots[n], "test", plan.Impact{Restarts: []string{"portainer_agent"}})
			if h.legacy {
				p.SchemaVersion, p.Expires, p.ID = 1, p.Created.Add(plan.Lifetime), ""
				p.ID = plan.Digest(p)
			}
			h.plans[n] = p.ID
			reply = p
		case "apply":
			if !slices.Equal(args, []string{"apply", "--plan", h.plans[n]}) || h.stored.Pending != n {
				t.Fatal("unapproved or unjournalled apply")
			}
			h.applied = append(h.applied, n)
			h.snapshots[n].Containers[0].Image = "portainer/agent:2.99.2"
			h.snapshots[n].Containers[0].ID = plan.Digest(n)
			reply = map[string]any{"schemaVersion": 1, "action": "maintenance", "target": "agent-v2.99.2", "id": h.plans[n], "host": n, "status": "applied"}
		default:
			t.Fatal(args)
		}
		out, _ := json.Marshal(reply)
		return []fleet.Result{{Name: n, Role: "agent", Output: out}}, nil
	}
	return h
}
func (h *harness) step(target string) error {
	_, err := h.run(context.Background(), h.stored, target)
	return err
}
func (h *harness) must(t *testing.T, target string) {
	t.Helper()
	if err := h.step(target); err != nil {
		t.Fatalf("%s: %s", target, err)
	}
}
func TestCanaryThenApproval(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:bravo")
	if len(h.stored.Batch) != 1 || h.stored.Batch[0].Host != "bravo" || len(h.applied) != 0 {
		t.Fatal(h.stored)
	}
	if h.step("approve:abc") == nil {
		t.Fatal("partial ID accepted")
	}
	first := "approve:" + h.stored.Approval
	h.must(t, first)
	if len(h.applied) != 1 || h.stored.Status != "verified" || h.step(first) == nil {
		t.Fatal(h.stored)
	}
	h.must(t, "next")
	if len(h.stored.Batch) != 2 || h.stored.Batch[0].Host != "alpha" || len(h.applied) != 1 {
		t.Fatal(h.stored)
	}
	h.must(t, "approve:"+h.stored.Approval)
	if !slices.Equal(h.applied, []string{"bravo", "alpha", "charlie"}) || h.stored.Status != "complete" || len(h.stored.Verified) != 3 {
		t.Fatal(h.stored)
	}
}
func TestHaltOnUncertainApply(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:bravo")
	h.must(t, "approve:"+h.stored.Approval)
	h.must(t, "next")
	h.unhealthy = "alpha"
	approve := "approve:" + h.stored.Approval
	if h.step(approve) == nil || h.stored.Pending != "alpha" || h.step("next") == nil || h.step(approve) == nil || h.step("resume") == nil {
		t.Fatal("continued after failed check")
	}
	h.unhealthy = ""
	h.must(t, "resume")
	if len(h.applied) != 2 || len(h.stored.Verified) != 2 {
		t.Fatal("resume must never reapply")
	}
	h.must(t, "next")
	h.must(t, "approve:"+h.stored.Approval)
	if !slices.Equal(h.applied, []string{"bravo", "alpha", "charlie"}) {
		t.Fatal(h.applied)
	}
}

func TestVerificationSaveFailureKeepsPendingHost(t *testing.T) {
	for _, tc := range []struct{ status, host, next string }{
		{"verified", "bravo", "rollout next"},
		{"complete", "charlie", "rollout status"},
	} {
		for _, when := range []string{"before write", "after write"} {
			t.Run(tc.status+"/"+when, func(t *testing.T) {
				h := newHarness(t)
				h.must(t, "start:alpha")
				h.must(t, "approve:"+h.stored.Approval)
				h.must(t, "next")
				approval := "approve:" + h.stored.Approval
				save := h.save
				h.save = func(p Progress) error {
					if p.Status != tc.status {
						return save(p)
					}
					if when == "after write" {
						if err := save(p); err != nil {
							t.Fatal(err)
						}
					}
					return errors.New("PRIVATE storage diagnostic")
				}
				p, err := h.run(t.Context(), h.stored, approval)
				if _, ok := errors.AsType[ReviewError](err); !ok || !strings.Contains(err.Error(), tc.host) ||
					!strings.Contains(err.Error(), "saved") || strings.Contains(err.Error(), "PRIVATE") ||
					!p.canResume() || p.Pending != tc.host || p.Batch[0].PlanID != h.plans[tc.host] || p.Approval != "" {
					t.Fatal("lost an unconfirmed save", p, err)
				}
				want := []string{"alpha", "bravo"}
				if tc.status == "complete" {
					want = append(want, "charlie")
				}
				h.save = save
				if !slices.Equal(h.applied, want) || h.step(approval) == nil {
					t.Fatal("continued or reused an approval", h.applied)
				}
				if when == "before write" {
					if status := h.savedStatus(h.stored); status.Pending != tc.host || status.Next != "rollout resume" || status.Discard != "" {
						t.Fatal("did not retain the pending host", status)
					}
					h.must(t, "resume")
				}
				if status := h.savedStatus(h.stored); status.Pending != "" || status.Status != tc.status ||
					status.Next != tc.next || !slices.Equal(h.applied, want) {
					t.Fatal("lost verified progress or repeated an apply", status, h.applied)
				}
			})
		}
	}
}

func TestEarlierPlanExpiresDuringStaging(t *testing.T) {
	h := newHarness(t)
	h.legacy = true
	h.must(t, "start:bravo")
	h.must(t, "approve:"+h.stored.Approval)
	before := plan.Digest(h.stored)
	remote := h.remote
	h.remote = func(ctx context.Context, inv fleet.Inventory, name string, args []string) ([]fleet.Result, error) {
		if name == "charlie" && args[0] == "plan" {
			h.clock = h.clock.Add(plan.Lifetime)
		}
		return remote(ctx, inv, name, args)
	}
	p, err := h.run(t.Context(), h.stored, "next")
	if err == nil || !strings.Contains(err.Error(), "expired") || len(p.Batch) != 2 ||
		p.Approval != "" || p.Next != "" || before != plan.Digest(h.stored) || len(h.applied) != 1 {
		t.Fatal("published a stale batch or lost verified progress", p, err)
	}
	h.remote = remote
	h.must(t, "next")
	if h.stored.Approval == "" || h.stored.batchExpired(h.clock) {
		t.Fatal(h.stored)
	}
}

func TestRolloutDrift(t *testing.T) {
	for name, change := range map[string]func(*harness){
		"server":    func(h *harness) { h.server = "2.99.3" },
		"identity":  func(h *harness) { h.snapshots["alpha"].Containers[0].ID = plan.Digest("other") },
		"inventory": func(h *harness) { delete(h.inv.Hosts, "core") },
		"endpoint":  func(h *harness) { h.config.Endpoints["bravo"] = 7 },
		"expiry":    func(h *harness) { h.clock = h.clock.Add(15 * time.Minute) },
		"pending": func(h *harness) {
			s := h.snapshots["alpha"]
			s.Maintenance.Pending = []string{"agent"}
			h.snapshots["alpha"] = s
		},
		"timer":         func(h *harness) { s := h.snapshots["alpha"]; s.Maintenance.Active = true; h.snapshots["alpha"] = s },
		"role":          func(h *harness) { s := h.snapshots["alpha"]; s.Role = "combined"; h.snapshots["alpha"] = s },
		"write failure": func(h *harness) { h.save = func(Progress) error { return errors.New("full disk") } },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.legacy = name == "expiry"
			h.must(t, "start:alpha")
			change(h)
			if h.step("approve:"+h.stored.Approval) == nil || len(h.applied) > 0 {
				t.Fatal("drift accepted")
			}
		})
	}
}

func TestAgentReviewExplainsTheFirstBlockingCheck(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*discovery.Snapshot)
	}{
		{"schema", "Linux host", func(s *discovery.Snapshot) { s.SchemaVersion = 2 }},
		{"identity", "Linux host", func(s *discovery.Snapshot) { s.Host = "PRIVATE" }},
		{"platform", "Linux host", func(s *discovery.Snapshot) { s.OS = "windows" }},
		{"inventory", "Docker inventory incomplete", func(s *discovery.Snapshot) { s.Docker = false }},
		{"role", "standalone Agent", func(s *discovery.Snapshot) { s.Role = "combined" }},
		{"updater", "maintenance settings", func(s *discovery.Snapshot) { s.Maintenance.Installed = false }},
		{"config", "maintenance settings", func(s *discovery.Snapshot) { s.Maintenance.ConfigKnown = false }},
		{"core", "standalone Agent", func(s *discovery.Snapshot) { s.Maintenance.Core = true }},
		{"pending", "Preserve the journal", func(s *discovery.Snapshot) { s.Maintenance.Pending = []string{"PRIVATE"} }},
		{"Server", "Server address", func(s *discovery.Snapshot) { s.Maintenance.StatusURL = "https://PRIVATE.test/api/status" }},
		{"timer unknown", "Check systemd", func(s *discovery.Snapshot) { s.Maintenance.TimerKnown = false }},
		{"at boot", "disabled at boot", func(s *discovery.Snapshot) { s.Maintenance.Enabled = true }},
		{"running", "inactive", func(s *discovery.Snapshot) { s.Maintenance.Active = true }},
		{"policy", "Automatic Server updates", func(s *discovery.Snapshot) { s.Maintenance.PortainerAutoUpdate = true }},
		{"maintenance", "Maintenance checks incomplete", func(s *discovery.Snapshot) { s.Issues = []string{"maintenance.PRIVATE"} }},
		{"state", "healthy standalone Agent", func(s *discovery.Snapshot) { s.Containers[0].State = "exited" }},
		{"rollback", "check recovery", func(s *discovery.Snapshot) { s.Containers[0].Name = "portainer_agent__stacksmith_previous" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			s := h.snapshots["alpha"]
			tc.change(&s)
			h.snapshots["alpha"] = s
			if err := h.step("start:alpha"); err == nil || !strings.Contains(err.Error(), tc.want) ||
				!strings.Contains(err.Error(), "alpha") || strings.Contains(err.Error(), "PRIVATE") ||
				h.calls != 1 || len(h.plans) != 0 || len(h.applied) != 0 || h.stored.Status != "" {
				t.Fatal(err, h.calls, h.plans, h.applied, h.stored.Status)
			}
		})
	}
}

func TestReturnToSavedRolloutOnAStaleDecision(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:alpha")
	before, calls := plan.Digest(h.stored), h.calls
	for _, request := range []string{"start:bravo", "resume", "approve:" + plan.Digest("old"), "discard:" + plan.Digest("old")} {
		err := h.step(request)
		if _, ok := errors.AsType[ReviewError](err); !ok || h.calls != calls || len(h.applied) != 0 || plan.Digest(h.stored) != before {
			t.Fatal(request, err, h.calls, h.applied)
		}
	}
}
func TestRejectUntrustedTargets(t *testing.T) {
	h := newHarness(t)
	for _, target := range []string{"start", "start:core", "start:", "start:bad", "approve:all", "next"} {
		if h.step(target) == nil || h.calls != 0 {
			t.Fatal(target)
		}
	}
	for _, origin := range []string{"https://user@mgmt", "http://mgmt", "https://mgmt/tree", "https://host?token=a", "https://host#api"} {
		if _, err := readSettings([]byte(`{"server":"` + origin + `"}`)); err == nil {
			t.Fatal(origin)
		}
	}
}

func TestCanaryExercisesUpgrade(t *testing.T) {
	h := newHarness(t)
	for _, tag := range []string{"2.99.2", "2.100.1"} {
		h.snapshots["bravo"].Containers[0].Image = "portainer/agent:" + tag
		if h.step("start:bravo") == nil || len(h.plans) > 0 {
			t.Fatal("planned a noop or downgrade")
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestManagementProof(t *testing.T) {
	m := management{"https://example.invalid", "synthetic", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Host != "example.invalid" {
			t.Fatal("unexpected method or destination")
		}
		data := `{"Version":"2.99.2"}`
		switch r.URL.Path {
		case "/api/status":
			if r.Header.Get("X-API-Key") != "" {
				t.Fatal("sent unnecessary token")
			}
		case "/api/endpoints/3/docker/containers/json":
			if r.Header.Get("X-API-Key") != "synthetic" {
				t.Fatal("missing authentication")
			}
			data = `[{"Id":"id","Image":"tag","ImageID":"digest","Names":["/portainer_agent"],"State":"running"}]`
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}}
	var phases []string
	ctx := progress.With(t.Context(), func(s string) { phases = append(phases, s) })
	if v, err := m.status(ctx); err != nil || v != "2.99.2" {
		t.Fatal(v, err)
	}
	a := discovery.Container{ID: "id", Image: "tag", ImageID: "digest"}
	if err := m.check(ctx, 3, a); err != nil {
		t.Fatal(err)
	}
	a.ID = "different"
	if m.check(ctx, 3, a) == nil {
		t.Fatal("wrong remote agent accepted")
	}
	if !slices.Equal(phases, []string{"Checking the Portainer Server version",
		"Checking Agent access in Portainer environment 3", "Checking Agent access in Portainer environment 3"}) {
		t.Fatal(phases)
	}
	if _, err := m.status(progress.StepsOnly(ctx)); err != nil || len(phases) != 3 {
		t.Fatal("quick checks reported as long waits", err, phases)
	}
}
