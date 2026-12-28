package main

import (
	"bytes"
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
		}
		var buf bytes.Buffer
		(printer{out: &buf, width: 44}).render(x, o, 0)
		s := strings.Join(strings.Fields(buf.String()), " ")
		if !strings.Contains(s, "Saved Agent rollout") || !strings.Contains(s, "Selected inventory fleet.yml") ||
			!strings.Contains(s, tc.want) || strings.Contains(s, "approve:") ||
			tc.pending != "" && !strings.Contains(s, "Unconfirmed apply on worker") {
			t.Fatal(s)
		}
		if tc.action == "" && strings.Contains(s, "stacksmith rollout") ||
			tc.action != "" && !strings.Contains(buf.String(), "\nstacksmith rollout "+tc.action+" --inventory fleet.yml\n") {
			t.Fatal(buf.String())
		}
	}
}
