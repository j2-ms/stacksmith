package cliupdate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestInstallationKeepsRemovalFingerprint(t *testing.T) {
	// Existing removal plans hash these exact JSON fields in order.
	id := Installation{Digest: "abc", Device: 4, Inode: 56, Changed: 1770000000123456789}
	want := `{"Digest":"abc","Device":4,"Inode":56,"Changed":1770000000123456789}`
	if data, err := json.Marshal(Removal(id)); err != nil || string(data) != want {
		t.Fatalf("removal fingerprint changed: %s (%v)", data, err)
	}
	reinstalled := id
	reinstalled.Inode++
	if plan.Digest(id) == plan.Digest(reinstalled) {
		t.Fatal("byte-identical reinstall reused the old identity")
	}
}

func TestPublishedSelectionBindsEveryIdentity(t *testing.T) {
	const commit = "0123456789012345678901234567890123456789"
	const ref = "ab12345678901234567890123456789012345678"
	const choice = "v1.10.0 " + commit + " 123 " + ref + "\n"
	review := Change{Current: "v1.9.12"}
	if err := review.selectStable([]byte(choice)); err != nil || review.Tag != "v1.10.0" ||
		review.Commit != commit || review.TagObject != ref || review.ReleaseID != "123" {
		t.Fatal(review, err)
	}
	for _, edit := range []string{
		strings.Replace(choice, " 123 ", " 456 ", 1),
		strings.Replace(choice, ref, commit, 1),
	} {
		updated := Change{Current: review.Current, Tag: review.Tag, Commit: review.Commit}
		if err := updated.selectStable([]byte(edit)); err != nil || plan.Digest(updated) == plan.Digest(review) {
			t.Fatal("missing changed release identity", updated, err)
		}
	}
	for _, invalid := range []string{
		choice + choice, strings.TrimSpace(choice), choice + "unexpected", "private-data",
		strings.Replace(choice, " 123 ", " 0 ", 1),
		strings.Replace(choice, ref, "bad", 1),
		strings.Replace(choice, commit, ref, 1),
		strings.Replace(choice, "v1.", "v2.", 1),
		strings.Replace(choice, "v1.", "v01.", 1),
	} {
		again := review
		if err := again.selectStable([]byte(invalid)); err == nil || strings.Contains(err.Error(), "private-data") {
			t.Errorf("accepted or disclosed changed selection %q: %v", invalid, err)
		}
	}
}

func TestPublishedUpdatesOnlyMoveForward(t *testing.T) {
	const suffix = " 0123456789012345678901234567890123456789 1 0123456789012345678901234567890123456789\n"
	for _, tc := range []struct {
		current, proposed string
		allow             bool
	}{
		{"v1.9.9", "v1.10.0", true},
		{"v1.10.0", "v1.9.9", false},
		{"v1.0.0", "v1.0.0", false},
		{"v1.0.2", "v1.0.10", true},
		{"v1.0.2", "v2.0.0", true},
		{"v10000000000000000000000.0.0", "v2.0.0", false},
		{"dev", "v1.0.0", false},
	} {
		change := Change{Current: tc.current}
		if err := change.selectStable([]byte(tc.proposed + suffix)); (err == nil) != tc.allow {
			t.Errorf("%v: %v", tc, err)
		}
		if tc.allow && !strings.Contains(strings.Join(change.Impact().Changes, " "), "publisher") {
			t.Fatal("missing publisher trust warning")
		}
	}
	strict := Change{Current: "v1.1.0", Tag: "v1.0.0"}
	if !strings.Contains(strings.Join(strict.Impact().Changes, " "), "Strict downgrade") {
		t.Fatal("missing explicit downgrade warning")
	}
}
