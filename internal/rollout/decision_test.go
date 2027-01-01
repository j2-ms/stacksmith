package rollout

import (
	"context"
	"slices"
	"strings"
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

func TestStopBetweenBatchesWithoutContactingHosts(t *testing.T) {
	for _, when := range []string{"after canary", "after resume"} {
		t.Run(when, func(t *testing.T) {
			h := newHarness(t)
			h.must(t, "start:alpha")
			h.must(t, "approve:"+h.stored.Approval)
			first := strings.TrimPrefix(h.savedStatus(h.stored).Discard, "rollout ")
			if when == "after resume" {
				h.must(t, "next")
				if h.step(first) == nil {
					t.Fatal("a stale decision stopped a new batch")
				}
				h.unhealthy = "bravo"
				if h.step("approve:"+h.stored.Approval) == nil || h.stored.Pending != "bravo" ||
					h.savedStatus(h.stored).Discard != "" || h.step("discard:"+h.stored.discardID()) == nil {
					t.Fatal("an unconfirmed attempt could be withdrawn", h.stored)
				}
				h.unhealthy = ""
				h.must(t, "resume")
				if len(h.stored.Batch) != 1 || h.stored.Batch[0].Host != "charlie" || h.step(first) == nil {
					t.Fatal("stale decision ignored verified progress", h.stored)
				}
			}

			h.server = ""
			if h.step("next") == nil {
				t.Fatal("staged with an unavailable Server")
			}
			h.remote, h.check, h.status = nil, nil, nil
			h.clock = h.clock.Add(36 * time.Hour)
			status := h.savedStatus(h.stored)
			id, ok := strings.CutPrefix(status.Discard, "rollout discard:")
			if !ok || !plan.ValidID.MatchString(id) || status.Approval != "" || status.Next != "rollout next" ||
				h.step("approve:"+id) == nil || h.step("discard:") == nil || h.step("discard:"+id[:10]) == nil {
				t.Fatal("expected a separate stop command bound to this progress", status)
			}
			h.must(t, "discard:"+id)
			if !h.stored.ValidSaved() || h.stored.Status != "discarded" || !slices.Equal(h.stored.Verified, status.Verified) ||
				len(h.stored.Batch) != 0 || h.step("discard:"+id) == nil || h.step("next") == nil {
				t.Fatal("stopping lost evidence or left a reusable decision", h.stored)
			}
		})
	}
}

func TestStopRequiresMatchingVerifiedProgress(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:alpha")
	h.must(t, "approve:"+h.stored.Approval)
	h.remote, h.check, h.status, h.save = nil, nil, nil, nil
	original := h.stored
	for _, change := range []func(*Progress){
		func(p *Progress) { p.Pending = "bravo" },
		func(p *Progress) { p.Approval = plan.Digest("unexpected") },
		func(p *Progress) { p.Verified = nil },
		func(p *Progress) { p.Canary = "bravo" },
		func(p *Progress) { p.Binding = plan.Digest("other inventory") },
	} {
		h.stored = original
		change(&h.stored)
		status := h.savedStatus(h.stored)
		if status.Discard != "" || status.Next != "" || h.step("discard:"+h.stored.discardID()) == nil || h.step("next") == nil {
			t.Fatal("offered to stop or replace inconsistent progress", status)
		}
	}
}

func TestMissingPendingHostCannotEraseAnUnconfirmedAttempt(t *testing.T) {
	h := newHarness(t)
	h.must(t, "start:alpha")
	h.must(t, "approve:"+h.stored.Approval)
	h.must(t, "next")
	h.unhealthy = "bravo"
	if h.step("approve:"+h.stored.Approval) == nil || h.stored.Pending != "bravo" {
		t.Fatal("expected an unconfirmed Agent", h.stored)
	}
	h.unhealthy = ""
	h.stored.Pending = "" // Damaged progress still says verification is required.
	before, calls := plan.Digest(h.stored), h.calls
	status := h.savedStatus(h.stored)
	if status.Next != "" || status.Discard != "" || h.step("discard:"+h.stored.discardID()) == nil ||
		h.step("next") == nil || h.calls != calls || plan.Digest(h.stored) != before {
		t.Fatal("lost an unconfirmed attempt", h.stored)
	}
}
