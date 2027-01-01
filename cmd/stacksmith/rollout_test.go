package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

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
		{"unknown", "", "Cannot check the saved scope", ""},
		{"mismatch", "worker", "Select the original inventory", ""},
		{"matched", "", "Expired. Stage for fresh review", "next"},
		{"matched", "worker", "Verify without replay", "resume"},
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
			tc.pending != "" && !strings.Contains(s, "Unconfirmed apply on worker") {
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
