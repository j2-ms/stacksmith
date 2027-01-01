package rollout

import (
	"context"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestMixedBatchExpiryStopsBeforeFirstDispatch(t *testing.T) {
	for _, when := range []string{"overnight", "during recheck"} {
		t.Run(when, func(t *testing.T) {
			h := newHarness(t)
			h.must(t, "start:alpha")
			h.must(t, "approve:"+h.stored.Approval)
			remote := h.remote
			h.remote = func(ctx context.Context, inv fleet.Inventory, name string, args []string) ([]fleet.Result, error) {
				h.legacy = name == "charlie"
				return remote(ctx, inv, name, args)
			}
			h.must(t, "next")
			if len(h.stored.Batch) != 2 || !h.stored.Batch[0].Expires.IsZero() || h.stored.Batch[1].Expires.IsZero() {
				t.Fatal("expected a current Agent followed by a legacy Agent", h.stored)
			}
			before, calls := plan.Digest(h.stored), h.calls
			if when == "overnight" {
				h.clock = h.clock.Add(24 * time.Hour)
			} else {
				h.remote = func(ctx context.Context, inv fleet.Inventory, name string, args []string) ([]fleet.Result, error) {
					if name == "bravo" && args[0] == "discover" {
						h.clock = h.stored.Batch[1].Expires
					}
					return remote(ctx, inv, name, args)
				}
			}
			if h.step("approve:"+h.stored.Approval) == nil || len(h.applied) != 1 || before != plan.Digest(h.stored) ||
				when == "overnight" && h.calls != calls || h.savedStatus(h.stored).Next != "rollout next" {
				t.Fatal("stale batch changed a host or consumed approval", h.stored)
			}
		})
	}
}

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
