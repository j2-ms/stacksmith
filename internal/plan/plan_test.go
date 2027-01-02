package plan

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestResultRequiresPositiveLocalEvidence(t *testing.T) {
	for _, i := range []Impact{
		{}, Impact{}.WithReview("Nothing listed"), Impact{Changes: []string{"change"}}.WithResult("checked"),
		Impact{Restarts: []string{"server"}}.WithResult("checked"), Impact{BackupRequired: true}.WithResult("checked"),
	} {
		if len(i.Result()) != 0 {
			t.Fatalf("skipped decision for %+v", i)
		}
	}
	i := Impact{Verification: []string{"original check"}}.WithResultChecks([]string{"checked"}, []string{"completed check"})
	if !slices.Equal(i.Result(), []string{"checked"}) || !slices.Equal(i.ReviewChecks(), []string{"completed check"}) {
		t.Fatal(i)
	}
	encoded, err := json.Marshal(i)
	var saved Impact
	if err != nil || json.Unmarshal(encoded, &saved) != nil || len(saved.Result()) != 0 || Digest(saved) != Digest(i) ||
		!slices.Equal(saved.ReviewChecks(), i.Verification) {
		t.Fatal("a saved or remote impact cannot bypass approval", string(encoded))
	}
	i.Verification = append(i.Verification, "New evidence")
	if len(i.Result()) != 0 || !slices.Equal(i.ReviewChecks(), i.Verification) {
		t.Fatal("stale result after impact changed")
	}
}

func TestShortReviewStaysLocalAndFollowsTheWholeImpact(t *testing.T) {
	i := Impact{Changes: []string{"Remove this CLI"}, Verification: []string{"Check local callers"}}
	p := New(time.Now(), Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: "cedar"}, nil, i)
	p.Impact = i.WithReview("Local checks passed.")
	if !p.Matches(p.ID) || !slices.Equal(p.Impact.Review(), []string{"Local checks passed."}) {
		t.Fatal("display changed the plan identity or was unavailable")
	}
	b, err := json.Marshal(p)
	var saved Plan
	if err != nil || json.Unmarshal(b, &saved) != nil || !saved.Matches(p.ID) || saved.Impact.Review() != nil {
		t.Fatal("reading a saved record must not supply the short review")
	}
	// Removal may gain reconciliation requirements after local checks.
	p.Impact.Verification = append(p.Impact.Verification, "Earlier outcomes remain unconfirmed")
	if p.Impact.Review() != nil {
		t.Fatal("a stale summary hid a new warning")
	}
}

func TestReviewChecksAreLocalAndBoundToTheFullImpact(t *testing.T) {
	i := Impact{Verification: []string{"expiry", "integrity"}}
	local := i.WithReviewChecks([]string{"verified until tomorrow"}, []string{"integrity"})
	if Digest(local) != Digest(i) || !slices.Equal(local.ReviewChecks(), []string{"integrity"}) {
		t.Fatal("changed the saved impact or lost the compact checks")
	}
	local.Verification = append(local.Verification, "new warning")
	if !slices.Equal(local.ReviewChecks(), local.Verification) {
		t.Fatal("stale checks hid new evidence")
	}
}

func TestTimerPredictionDoesNotExpireApproval(t *testing.T) {
	now := time.Now()
	r := Request{Action: "maintenance", Target: "disable"}
	s := discovery.Snapshot{Host: "spark", Maintenance: discovery.Maintenance{
		Installed: true, TimerKnown: true, TimerFileState: "enabled", TimerState: "active",
		NextRunKnown: true, NextRun: "2026-12-30T04:02:00Z", Schedule: "*-*-* 04:00:00 UTC",
	}}
	build := func() Plan { return New(now, r, s, "v1", Impact{}) }
	p := build()
	s.Maintenance.NextRun = "2026-12-30T04:07:30Z"
	if p.Verify(now, p.ID, build()) != nil || s.Maintenance.NextRun == "" {
		t.Fatal("volatile next-run prediction invalidated the plan or was lost from status")
	}
	for _, modify := range []func(*discovery.Maintenance){
		func(m *discovery.Maintenance) { m.TimerFileState = "disabled" },
		func(m *discovery.Maintenance) { m.TimerState = "inactive" },
		func(m *discovery.Maintenance) { m.NextRun = "" },
		func(m *discovery.Maintenance) { m.NextRunKnown = false },
		func(m *discovery.Maintenance) { m.Schedule = "daily" },
		func(m *discovery.Maintenance) { m.RandomDelay = "5min" },
		func(m *discovery.Maintenance) { m.ServiceState = "activating" },
		func(m *discovery.Maintenance) { m.ScriptSHA256 = "changed" },
		func(m *discovery.Maintenance) { m.Pending = []string{"agent"} },
	} {
		before := s.Maintenance
		modify(&s.Maintenance)
		if p.Verify(now, p.ID, build()) == nil {
			t.Fatalf("accepted state change %+v", s.Maintenance)
		}
		s.Maintenance = before
	}
}

func TestFreshness(t *testing.T) {
	now := time.Now()
	s := discovery.Snapshot{Host: "spark"}
	r := Request{Action: "adopt"}
	p := New(now, r, s, "v1", Impact{})
	if p.Verify(now, p.ID, p) != nil {
		t.Fatal("valid approval rejected")
	}
	changes := []Plan{New(now, r, s, "v2", Impact{}), New(now, r, discovery.Snapshot{Host: "other"}, "v1", Impact{}), New(now, Request{Action: "join"}, s, "v1", Impact{}), New(now, r, s, "v1", Impact{BackupRequired: true})}
	for _, q := range changes {
		if p.Verify(now, p.ID, q) == nil {
			t.Fatal("drift accepted")
		}
	}
	if p.Verify(p.Expires, p.ID, p) == nil || p.Verify(now.Add(-time.Second), p.ID, p) == nil {
		t.Fatal("accepted stale plan")
	}
	bad := p
	bad.Host = "other"
	if bad.Verify(now, p.ID, p) == nil || bad.Verify(now, p.ID, bad) == nil {
		t.Fatal("tampered plan")
	}
}
