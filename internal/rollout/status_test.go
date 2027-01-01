package rollout

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestSavedStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending bool
		scope   string
		next    string
	}{
		{"matching", false, "matched", "rollout approve:"},
		{"inventory", false, "mismatch", ""},
		{"different-hosts", false, "mismatch", ""},
		{"endpoint", false, "mismatch", ""},
		{"origin", false, "mismatch", ""},
		{"invalid-size", false, "unknown", ""},
		{"bad-settings", false, "unknown", ""},
		{"missing-settings", false, "unknown", ""},
		{"missing-inventory", false, "unknown", ""},
		{"expired", false, "matched", "rollout next"},
		{"pending", true, "matched", "rollout resume"},
		{"missing-batch", true, "matched", ""},
		{"different-pending", true, "matched", ""},
		{"inventory", true, "mismatch", ""},
		{"missing-settings", true, "unknown", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.legacy = tc.name == "expired"
			h.must(t, "start:alpha")
			approval := h.stored.Approval
			if tc.pending {
				h.unhealthy = "alpha"
				if h.step("approve:"+approval) == nil {
					t.Fatal("expected uncertain apply")
				}
				h.clock = h.clock.Add(plan.Lifetime)
			}
			h.stored.Next = "rollout approve:stale"
			switch tc.name {
			case "inventory":
				delete(h.inv.Hosts, "core")
			case "different-hosts":
				delete(h.inv.Hosts, "alpha")
			case "endpoint":
				h.config.Endpoints["alpha"] = 80
			case "origin":
				h.config.Server = "https://other.example.com"
			case "invalid-size":
				h.config.BatchSize = 0
			case "missing-inventory":
				h.inv = fleet.Inventory{}
			case "expired":
				h.clock = h.clock.Add(plan.Lifetime)
			case "missing-batch":
				h.stored.Batch = nil
			case "different-pending":
				h.stored.Pending = "bravo"
			}
			saved, _ := json.Marshal(h.stored)
			config, _ := json.Marshal(h.config)
			// Leave no live callbacks for status to fall through to.
			h.remote, h.status, h.check, h.save = nil, nil, nil, nil
			var reads []string
			read := func(path string) ([]byte, error) {
				reads = append(reads, path)
				switch path {
				case progressPath:
					return saved, nil
				case settingsPath:
					switch tc.name {
					case "missing-settings":
						return nil, os.ErrPermission
					case "bad-settings":
						return bytes.Replace(config, []byte("https://"), []byte("http://"), 1), nil
					}
					return config, nil
				}
				t.Fatalf("unexpected read %q", path)
				return nil, os.ErrPermission
			}
			got, err := run(t.Context(), h.inv, "status", read, h.now, h.executable)
			if err != nil || !slices.Equal(reads, []string{progressPath, settingsPath}) {
				t.Fatal(err, reads)
			}
			wantNext := tc.next
			if tc.name == "matching" {
				wantNext += approval
			}
			if got.ValidSaved() || got.Scope != tc.scope || got.Next != wantNext || got.Advice == "" || got.Pending != h.stored.Pending ||
				got.Expired != (tc.name == "expired") || (got.Approval != "") != (tc.name == "matching") ||
				!slices.Equal(got.Batch, h.stored.Batch) {
				t.Fatal(got)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "stale") || tc.name != "matching" && strings.Contains(string(raw), approval) {
				t.Fatalf("leaked stale guidance: %s", raw)
			}
			if tc.name != "missing-settings" && tc.name != "bad-settings" {
				again, err := h.run(t.Context(), h.stored, "status")
				if err != nil || plan.Digest(again) != plan.Digest(got) {
					t.Fatal("coordinator disagrees", again, err)
				}
			}
			if after, _ := json.Marshal(h.stored); !bytes.Equal(saved, after) {
				t.Fatal("status changed saved state")
			}
		})
	}
}

func TestStatusCannotConsumeOrExtendAnApproval(t *testing.T) {
	h := newHarness(t)
	h.legacy = true
	h.must(t, "start:bravo")
	first := h.stored.Approval
	h.must(t, "status")
	h.must(t, "status")
	h.must(t, "approve:"+first)
	h.must(t, "next")
	h.clock = h.clock.Add(plan.Lifetime)
	got, err := h.run(t.Context(), h.stored, "status")
	if err != nil || got.Next != "rollout next" || got.Approval != "" || !got.Expired {
		t.Fatal(got, err)
	}
	expired := h.stored.Approval
	if h.step("approve:"+expired) == nil || len(h.applied) != 1 {
		t.Fatal("accepted an expired batch")
	}
	h.must(t, "next")
	if h.stored.Approval == expired {
		t.Fatal("restaging reused approval")
	}
}

func TestIdleStatusNeedsOnlyProgress(t *testing.T) {
	h := newHarness(t)
	got, err := run(t.Context(), h.inv, "status", func(path string) ([]byte, error) {
		if path != progressPath {
			t.Fatalf("unexpected read %q", path)
		}
		return nil, os.ErrNotExist
	}, h.now, h.executable)
	if err != nil || got.Status != "idle" {
		t.Fatal(got, err)
	}
}

func TestStaleRolloutCanBeWithdrawnWithoutRevealingApproval(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		h := newHarness(t)
		h.legacy = legacy
		h.must(t, "start:alpha")
		id, calls := h.stored.Approval, h.calls
		if legacy {
			h.clock = h.clock.Add(plan.Lifetime)
		} else {
			h.executable = plan.Digest("reinstalled")
		}
		status := h.savedStatus(h.stored)
		token, ok := strings.CutPrefix(status.Discard, "rollout discard:")
		if !ok || token == id || !plan.ValidID.MatchString(token) || status.Approval != "" || status.ValidSaved() {
			t.Fatal(status)
		}
		if h.step("approve:"+token) == nil || h.step("discard:"+plan.Digest("another batch")) == nil {
			t.Fatal("accepted a mismatched batch decision")
		}
		h.must(t, "discard:"+token)
		if h.calls != calls || h.stored.Status != "discarded" || !h.stored.ValidSaved() || h.step("discard:"+token) == nil {
			t.Fatal("withdrawal contacted a host or was reusable")
		}
	}
}

func TestClosedRolloutCannotHideUnfinishedWork(t *testing.T) {
	for _, status := range []string{"discarded", "complete"} {
		for _, p := range []Progress{{Pending: "alpha"}, {Approval: plan.Digest("pending")}, {Batch: []batchPlan{{Host: "alpha"}}}} {
			p.SchemaVersion, p.Status = 1, status
			if p.ValidSaved() {
				t.Fatal("accepted unfinished work as closed", p)
			}
		}
	}
}
