package rollout

import (
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestReturnToRolloutTomorrow(t *testing.T) {
	h := newHarness(t)
	h.executable = plan.Digest("coordinator")
	h.must(t, "start:alpha")
	canary := h.stored.Approval
	h.clock = h.clock.Add(36 * time.Hour)
	p := h.savedStatus(h.stored)
	if p.Approval != canary || p.Expired || p.Next != "rollout approve:"+canary {
		t.Fatal(p)
	}
	h.must(t, "approve:"+canary)
	h.must(t, "next")
	batch := h.stored.Approval
	h.clock = h.clock.Add(36 * time.Hour)
	h.executable = plan.Digest("replacement")
	p = h.savedStatus(h.stored)
	if p.Approval != "" || !p.ReviewChanged || p.Next != "rollout next" || h.step("approve:"+batch) == nil || len(h.applied) != 1 {
		t.Fatal("old decision survived replacement", p)
	}
	h.must(t, "next")
	if h.stored.Approval == batch || h.step("approve:"+batch) == nil || h.step("discard:"+batch) == nil {
		t.Fatal("superseded batch accepted")
	}
	h.clock = h.clock.Add(36 * time.Hour)
	h.must(t, "approve:"+h.stored.Approval)
	if h.stored.Status != "complete" || len(h.applied) != 3 {
		t.Fatal(h.stored)
	}
}

func TestDiscardBatchKeepsVerifiedWorkAndNeverClearsPending(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:alpha")
	h.must(t, "approve:"+h.stored.Approval)
	h.must(t, "next")
	batch, calls := h.stored.Approval, h.calls
	h.must(t, "discard:"+batch)
	if h.calls != calls || !h.stored.ValidSaved() || h.stored.Status != "discarded" || len(h.stored.Verified) != 1 || h.stored.Verified[0].Host != "alpha" || h.stored.Approval != "" || len(h.stored.Batch) != 0 || h.step("approve:"+batch) == nil || h.step("next") == nil {
		t.Fatal(h.stored)
	}
	h.must(t, "start:bravo")
	h.unhealthy = "bravo"
	batch = h.stored.Approval
	if h.step("approve:"+batch) == nil || h.step("discard:"+batch) == nil || h.stored.Pending != "bravo" || len(h.applied) != 2 {
		t.Fatal("discard erased an uncertain attempt", h.stored)
	}
}
