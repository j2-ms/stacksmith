package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/rollout"
)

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
			tc.action != "" && !strings.Contains(buf.String(), "\nsudo /usr/local/bin/stacksmith rollout "+tc.action+" --inventory fleet.yml\n") {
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
