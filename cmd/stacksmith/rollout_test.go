package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func TestRolloutStatusReportsBothUnavailableInputs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an ordinary account without coordinator access")
	}
	t.Chdir(t.TempDir())
	for _, asJSON := range []bool{false, true} {
		args := []string{"rollout", "status", "--inventory", "missing.yml"}
		if asJSON {
			args = append(args, "--json")
		}
		var out, diag bytes.Buffer
		if code := execute(t.Context(), args, &out, &diag); code != 1 {
			t.Fatalf("exit %d: %s %s", code, out.String(), diag.String())
		}
		message := strings.Join(strings.Fields(diag.String()), " ")
		if asJSON {
			var failure struct {
				SchemaVersion int
				Error         struct{ Code, Message string }
			}
			if diag.Len() != 0 || json.Unmarshal(out.Bytes(), &failure) != nil ||
				failure.SchemaVersion != 1 || failure.Error.Code != "operation.failed" {
				t.Fatal(out.String(), diag.String())
			}
			message = failure.Error.Message
		} else if out.Len() != 0 {
			t.Fatal(out.String())
		}
		for _, want := range []string{"Inventory file not found", "missing.yml", "trusted Linux coordinator operator"} {
			if !strings.Contains(message, want) {
				t.Fatalf("missing %q in %q", want, message)
			}
		}
	}
}

func TestSavedRolloutGuidance(t *testing.T) {
	o := options{args: []string{"rollout", "status"}, inventory: "fleet.yml"}
	for _, tc := range []struct {
		scope, pending, want, action string
	}{
		{"unknown", "", "cannot check inventory and settings", ""},
		{"mismatch", "worker", "Select the original inventory", ""},
		{"matched", "", "Review a fresh batch", "next"},
		{"matched", "worker", "verify without repeating the change", "resume"},
	} {
		x := rollout.Progress{Status: "approval-required", Canary: "worker", Scope: tc.scope, Pending: tc.pending, Expired: true, Next: "rollout approve:stale"}
		if x.Pending != "" {
			x.Status = "verification-required"
			x.Expired = false
			if err := json.Unmarshal([]byte(`{"batch":[{"host":"worker"}]}`), &x); err != nil {
				t.Fatal(err)
			}
		}
		var buf bytes.Buffer
		(printer{out: &buf, width: 44}).render(x, o, 0)
		s := strings.Join(strings.Fields(buf.String()), " ")
		if !strings.Contains(s, "Saved Agent rollout") || !strings.Contains(s, "Selected inventory fleet.yml") ||
			!strings.Contains(s, tc.want) || strings.Contains(s, "approve:") || strings.Contains(s, "approval-required") ||
			tc.pending != "" && !strings.Contains(s, "Change unconfirmed on worker") {
			t.Fatal(s)
		}
		if tc.action == "" && strings.Contains(s, "stacksmith rollout") ||
			tc.action != "" && !strings.Contains(buf.String(), "\nsudo stacksmith rollout "+tc.action+" --inventory fleet.yml\n") {
			t.Fatal(buf.String())
		}
	}
}

func TestRolloutWithholdsUnsafeCommands(t *testing.T) {
	for _, tc := range []struct{ record, want, avoid string }{
		{`{"status":"verification-required","scope":"matched","batch":[{"host":"two"}],"pending":"one","next":"rollout resume"}`,
			"Pending host and batch disagree", "rollout resume"},
		{`{"status":"approval-required","batch":[{"host":"one","expires":"2000-01-01T00:00:00Z"}],"next":"rollout approve:stale"}`,
			"batch expired", "approval-required"},
		{`{"status":"approval-required","scope":"matched","batch":[{"host":"one","expires":"2000-01-01T00:00:00Z"}],"next":"rollout approve:stale"}`,
			"batch expired", "approval-required"},
	} {
		var x rollout.Progress
		if err := json.Unmarshal([]byte(tc.record), &x); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		(printer{out: &buf, width: 44}).rollout(x, options{inventory: "fleet.yml"})
		s := strings.Join(strings.Fields(buf.String()), " ")
		if !strings.Contains(s, tc.want) || strings.Contains(s, tc.avoid) || strings.Contains(s, "approve:") {
			t.Fatal(s)
		}
	}
}

func TestStopBetweenVerifiedBatches(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, w := range []int{20, 44, 80} {
		var buf bytes.Buffer
		p := printer{out: &buf, width: w, ascii: true}
		o := options{args: []string{"rollout", "status"}, inventory: "private fleet.yml"}
		x := rollout.Progress{Status: "verified", Scope: "matched", Canary: "spark", Discard: "rollout discard:" + id}
		if err := json.Unmarshal([]byte(`{"verified":[{"host":"spark"}]}`), &x); err != nil {
			t.Fatal(err)
		}
		p.rollout(x, o)
		message := strings.Join(strings.Fields(buf.String()), " ")
		if strings.Contains(message, "host plan IDs") || strings.Contains(message, "Unused reviews") {
			t.Fatal("no unused reviews remain", buf.String())
		}
		for _, want := range []string{"stop this rollout", "Verified Agents stay in place", "rollout next --inventory 'private fleet.yml'", "rollout discard:" + id + " --inventory 'private fleet.yml'"} {
			if !strings.Contains(message, want) {
				t.Errorf("missing %q at %d columns: %s", want, w, buf.String())
			}
		}
		buf.Reset()
		x.Pending = "spark"
		p.rollout(x, o)
		if strings.Contains(buf.String(), "discard:") || strings.Contains(buf.String(), "rollout next") {
			t.Fatal(buf.String())
		}
	}
}

func checkRolloutPlanID(t *testing.T, got, id string, visible bool) {
	t.Helper()
	want := 0
	if visible {
		want = 1
	}
	if strings.Count(got, id) != want || visible && !strings.Contains(got, "Host plan ID: "+id) {
		t.Fatalf("expected %d host plan IDs for %s: %s", want, id, got)
	}
}

func TestRolloutFreshBatchKeepsPlanIDsInVerboseOutput(t *testing.T) {
	for _, state := range []string{"expired", "changed coordinator", "after resume", "saved after resume"} {
		x := rolloutPreview(t)
		stale := x.Approval
		x.Scope, x.Approval = "matched", ""
		x.Discard = "rollout discard:" + plan.Digest("stop")
		switch state {
		case "expired":
			x.Expired = true
		case "changed coordinator":
			x.ReviewChanged = true
		default:
			x.Status, x.Canary = "verified", "first"
			if err := json.Unmarshal([]byte(`{"verified":[{"host":"first"}]}`), &x); err != nil {
				t.Fatal(err)
			}
			x.Verified[0].PlanID = plan.Digest("verified")
			if state == "after resume" {
				x.Scope, x.Discard = "", ""
			}
		}
		before := plan.Digest(x)
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				o := options{args: []string{"rollout", "status"}, inventory: "selected.yml", verbose: verbose}
				got := inspectionScreen(t, width, o, x, 0)
				text := strings.Join(strings.Fields(got), " ")
				checkRolloutPlanID(t, got, x.Batch[0].PlanID, verbose)
				if len(x.Verified) > 0 {
					checkRolloutPlanID(t, got, x.Verified[0].PlanID, verbose)
				}
				if strings.Contains(text, "Save the remaining") || strings.Contains(got, stale) || strings.Contains(got, "approve:") ||
					strings.Contains(text, "Earlier review for spark") != (x.Status == "verified") ||
					strings.Contains(text, "Verified Agents stay in place") != (len(x.Verified) > 0 && x.Discard != "") ||
					strings.Contains(got, x.Batch[0].PreviousID) != verbose || plan.Digest(x) != before {
					t.Fatal(state, width, got)
				}
				last := "sudo stacksmith " + x.Discard + " --inventory selected.yml"
				if state == "after resume" {
					last = "sudo stacksmith rollout status --inventory selected.yml"
				}
				for _, part := range []string{"Unused reviews stay on the Agent hosts",
					"sudo stacksmith rollout next --inventory selected.yml", last} {
					var ok bool
					if _, text, ok = strings.Cut(text, part); !ok {
						t.Fatal(state, width, part, got)
					}
				}
			}
		}
	}
}

func rolloutPreview(t *testing.T) rollout.Progress {
	t.Helper()
	var x rollout.Progress
	err := json.Unmarshal([]byte(`{"schemaVersion":1,"status":"approval-required","version":"2.99.2","canary":"spark",
		"batch":[{"host":"spark","endpoint":3,"previousImage":"portainer/agent:2.99.1"}],
		"impact":"Agent replacement may briefly interrupt management. Applications and timers remain untouched. Verify each agent from Portainer before advancing."}`), &x)
	if err != nil {
		t.Fatal(err)
	}
	x.Binding = plan.Digest("inventory")
	x.Executable = plan.Digest("coordinator")
	x.Batch[0].PlanID = plan.Digest("Agent plan")
	x.Batch[0].PreviousID = plan.Digest("Agent container")
	x.Approval = plan.Digest(x)
	x.Next = "rollout approve:stale"
	return x
}

func TestRolloutReviewAndLostReply(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			x := rolloutPreview(t)
			o := options{args: []string{"rollout", "status"}, inventory: "private fleet.yml", verbose: verbose}
			x.Scope = "matched"
			before := plan.Digest(x)
			got := inspectionScreen(t, width, o, x, 0)
			text := strings.Join(strings.Fields(got), " ")
			for _, want := range []string{"review this batch", "No hosts contacted", "Server version: 2.99.2",
				"spark (first Agent), environment 3", "portainer/agent:2.99.1", "interrupt management",
				"Applications and timers remain untouched", "After independent approval", "without another prompt",
				"stop this rollout without contacting Agents", "Unused reviews stay on the Agent hosts"} {
				if !strings.Contains(text, want) {
					t.Fatal(want, got)
				}
			}
			for _, action := range []string{"approve", "discard"} {
				command := "\nsudo stacksmith rollout " + action + ":" + x.Approval + " --inventory 'private fleet.yml'\n"
				if strings.Count(got, command) != 1 {
					t.Fatal(got)
				}
			}
			checkRolloutPlanID(t, got, x.Batch[0].PlanID, verbose)
			if strings.Contains(text, "save the host plan IDs") || strings.Contains(got, x.Batch[0].PreviousID) != verbose ||
				strings.Contains(got, "approval-required") || strings.Contains(got, "stale") || strings.Contains(got, x.Binding) ||
				strings.Contains(got, x.Executable) || plan.Digest(x) != before {
				t.Fatal(got)
			}
			x.Status, x.Approval, x.Pending = "verification-required", "", "spark"
			other := x.Batch[0]
			other.Host, other.PlanID = "second", plan.Digest("second")
			x.Batch = append(x.Batch, other)
			got = inspectionScreen(t, width, o, x, 0)
			checkRolloutPlanID(t, got, other.PlanID, true)
			text = strings.Join(strings.Fields(got), " ")
			if strings.Count(got, x.Batch[0].PlanID) != 1 || strings.Contains(got, "approve:") ||
				strings.Contains(got, "discard:") || strings.Contains(got, "rollout next") || strings.Contains(got, "interrupt management") {
				t.Fatal(got)
			}
			for _, want := range []string{"Change unconfirmed on spark", "Do not repeat it", "sudo stacksmith work " + x.Batch[0].PlanID,
				"/var/lib/stacksmith/operations.jsonl", "verify without repeating", "sudo stacksmith rollout resume --inventory 'private fleet.yml'"} {
				var ok bool
				if _, text, ok = strings.Cut(text, want); !ok {
					t.Fatal(want, got)
				}
			}
		}
	}
}

func TestRolloutFinishedAndChangedCoordinator(t *testing.T) {
	o := options{args: []string{"rollout", "status"}, inventory: "selected.yml"}
	x := rolloutPreview(t)
	x.Scope, x.ReviewChanged = "matched", true
	got := inspectionScreen(t, 44, o, x, 0)
	if strings.Contains(got, x.Approval) || !strings.Contains(got, "coordinator changed") || !strings.Contains(got, "rollout next") {
		t.Fatal(got)
	}
	x.Batch, x.Approval, x.ReviewChanged = nil, "", false
	if err := json.Unmarshal([]byte(`{"verified":[{"host":"spark","checked":"2027-01-02T04:05:06Z"}]}`), &x); err != nil {
		t.Fatal(err)
	}
	x.Verified[0].PlanID, x.Verified[0].ContainerID = plan.Digest("first"), plan.Digest("container")
	for _, status := range []string{"complete", "discarded"} {
		x.Status = status
		for _, verbose := range []bool{false, true} {
			o.verbose = verbose
			got = inspectionScreen(t, 44, o, x, 0)
			checkRolloutPlanID(t, got, x.Verified[0].PlanID, verbose)
			if strings.Contains(got, "interrupt management") || strings.Contains(got, "rollout next") ||
				strings.Contains(got, "approve:") || strings.Contains(got, "discard:") || !strings.Contains(got, "spark") ||
				strings.Contains(got, x.Verified[0].ContainerID) != verbose ||
				strings.Contains(got, "04:05:06 UTC") != verbose || strings.Contains(got, "work --verbose") != (status == "discarded") ||
				strings.Contains(got, "Verified Agents stay in place") != (status == "discarded") {
				t.Fatal(got)
			}
		}
	}
}

func TestRolloutStoppedGuidesHostReviewChecks(t *testing.T) {
	for _, scope := range []string{"", "matched"} {
		x := rollout.Progress{Status: "discarded", Scope: scope}
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				o := options{inventory: "fleet.yml", verbose: verbose}
				got := inspectionScreen(t, width, o, x, 0)
				if strings.Contains(got, "work discard") || strings.Contains(got, "sudo stacksmith rollout") ||
					strings.Contains(got, "Verified Agents") {
					t.Fatal(got)
				}
				text := strings.Join(strings.Fields(got), " ")
				for _, part := range []string{"rollout stopped", "unused reviews on each Agent host",
					"sudo stacksmith work --verbose", "host and full plan ID", "earlier batch", "coordinator journal",
					"/var/lib/stacksmith/operations.jsonl", "Leave unmatched reviews alone"} {
					var ok bool
					if _, text, ok = strings.Cut(text, part); !ok {
						t.Fatal(part, got)
					}
				}
			}
		}
	}
}

func TestRolloutFlagsAnExpiredOrChangedReviewBeforeDisplayingApproval(t *testing.T) {
	o := options{args: []string{"rollout", "status"}, inventory: "fleet.yml"}
	for _, change := range []string{"deadline", "binding", "host", "inventory"} {
		x := rolloutPreview(t)
		x.Scope = "matched"
		switch change {
		case "deadline":
			x.Batch[0].Expires = time.Now().Add(-time.Hour)
		case "binding":
			x.Binding = plan.Digest("other")
		case "host":
			x.Batch[0].Host = "other"
		case "inventory":
			o.inventory = "https://PRIVATE.test/path"
		}
		got := inspectionScreen(t, 20, o, x, 0)
		checkRolloutPlanID(t, got, x.Batch[0].PlanID, change == "binding" || change == "host")
		if strings.Contains(got, x.Approval) || strings.Contains(got, "approve:") || strings.Contains(got, "discard:") ||
			strings.Contains(got, "PRIVATE") || strings.Contains(got, "rollout next") != (change == "deadline") {
			t.Fatal(got)
		}
	}
}

func TestRolloutStaleDecisionPointsToSavedProgress(t *testing.T) {
	var out bytes.Buffer
	o := options{args: []string{"rollout", "approve:" + plan.Digest("stale")}, inventory: "same fleet.yml"}
	(printer{out: &out, width: 20, ascii: true}).failure(o, rollout.ReviewError("Batch expired. Review a fresh batch."))
	if !strings.Contains(out.String(), "\nsudo stacksmith rollout status --inventory 'same fleet.yml'\n") ||
		strings.Contains(out.String(), "approve:") || strings.Contains(out.String(), "rollout next") || strings.Contains(out.String(), "--help") {
		t.Fatal(out.String())
	}
}
