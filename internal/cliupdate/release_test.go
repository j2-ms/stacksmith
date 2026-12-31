package cliupdate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/scripts"
)

func TestTrialVerificationLeavesTimeForTheDecision(t *testing.T) {
	ordinary, trial := verificationLimit(false), verificationLimit(true)
	if ordinary != 5*time.Minute || trial <= ordinary || 2*trial+time.Minute > plan.Lifetime {
		t.Fatalf("verification budgets %s (stable) and %s (trial) with %s lifetime", ordinary, trial, plan.Lifetime)
	}
}

func TestInstalledRecoveryHelperCompatibility(t *testing.T) {
	// A previous install leaves this helper in place, even after CLI removal.
	// Updating the guide's checksum alone would strand those installations.
	const installed = "4e9b766893f7e73aa8f0e04e9d0124f636c4eb03b85f7fc6015d57971c75a520"
	if got := fmt.Sprintf("%x", sha256.Sum256(scripts.Recovery)); got != installed {
		t.Fatal("scripts/recover changed. Add a migration for installed helpers and test update, reinstall and rollback before changing these bytes (#86).")
	}
}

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

func TestTrialBindsInstallationAndInventoryAndKeepsOfflineEvidence(t *testing.T) {
	c := Change{Current: "v0.6.0", Tag: "v0.7.0", Commit: strings.Repeat("c", 40), ReleaseID: "42",
		Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64)}
	if data, err := json.Marshal(c); err != nil || strings.Contains(string(data), "Trial") {
		t.Fatalf("changed ordinary plan fingerprint: %s (%v)", data, err)
	}
	if ordinary := c.Impact(); ordinary.Downtime != "None. Running processes keep their original executable." ||
		strings.Contains(strings.Join(ordinary.Verification, " "), "candidate") {
		t.Fatal("trial warning changed the ordinary stable review", ordinary)
	}
	c.Trial = &Trial{Installation: Installation{Digest: c.Before, Inode: 14},
		StableCommit: strings.Repeat("f", 40), Inventory: strings.Repeat("d", 64)}
	review := c.Impact()
	if !strings.Contains(review.Downtime, "new CLI calls fail") || len(review.Restarts) != 0 || review.Review() != nil {
		t.Fatal("missing trial availability risk or unexpected restart", review)
	}
	summary := strings.Join(review.Changes, " ") + " " + review.Recovery + " " + strings.Join(review.Verification, " ")
	for _, expected := range []string{"One-time prerelease", c.Current, c.Tag, c.Commit, c.Before, c.After, c.Trial.Inventory,
		"Docker filter, observer and other jobs", "next CLI call", "after rollback",
		"Release 42", "offline rollback", "sudo stacksmith-recover", "stable", "refuse a downgrade", c.Trial.StableCommit + "/docs/release.md#interruption-and-rollback"} {
		if !strings.Contains(summary, expected) {
			t.Error("missing", expected)
		}
	}
	if !strings.HasSuffix(review.Recovery, " "+c.Previous()) ||
		!strings.HasSuffix(strings.Join(review.Changes, " "), "Current SHA-256 "+c.Before+" Proposed SHA-256 "+c.After) {
		t.Fatal("offline rollback can no longer read the plan")
	}
	first := plan.Digest(c)
	c.Trial.Installation.Inode++
	if plan.Digest(c) == first {
		t.Fatal("reinstall reused the trial approval")
	}
	c.Trial.Installation.Inode--
	c.Trial.Inventory = strings.Repeat("e", 64)
	if plan.Digest(c) == first {
		t.Fatal("changed inventory reused the trial approval")
	}
}

func TestNewRecoveryToolRequiresItsOwnEvidence(t *testing.T) {
	c := Change{Current: "v1.2.3", Tag: "v1.2.4", Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64), ReleaseID: "42"}
	installed := c.Impact()
	c.needsRecoveryTool = true
	missing := c.Impact()
	if plan.Digest(installed) == plan.Digest(missing) || len(installed.Review()) == 0 || len(missing.Review()) != 0 ||
		!strings.Contains(installed.Recovery, "sudo stacksmith-recover export") ||
		strings.Contains(missing.Recovery, "sudo stacksmith-recover export") ||
		!strings.Contains(strings.Join(missing.Changes, " "), binary+"-recover") ||
		!strings.HasSuffix(missing.Recovery, " "+c.Previous()) {
		t.Fatal("missing tool must be disclosed without recommending an unavailable export")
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
}

func TestStrictUpdatesKeepFullReview(t *testing.T) {
	const commit = "0123456789012345678901234567890123456789"
	pinned := Change{
		Current: "v1.0.0", Tag: "v1.1.0", Commit: commit, PinnedReleaseID: "42",
		Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64), Manifest: strings.Repeat("c", 64),
	}
	// The same verified binaries qualify for a short review when the
	// publisher selected the release. A strict pin records its ID separately.
	stable := pinned
	stable.ReleaseID, stable.TagObject, stable.PinnedReleaseID = pinned.PinnedReleaseID, commit, ""
	if len(stable.Impact().Review()) == 0 {
		t.Fatal("expected a short review for the published stable update")
	}
	for _, tc := range []struct{ current, policy string }{
		{"v1.0.0", "Strict selection"},
		{"v1.2.0", "Strict downgrade"},
	} {
		pinned.Current = tc.current
		impact := pinned.Impact()
		if impact.Review() != nil {
			t.Errorf("%s received a short review", tc.policy)
		}
		changes := strings.Join(impact.Changes, " ")
		for _, evidence := range []string{tc.policy, commit, pinned.Before, pinned.After} {
			if !strings.Contains(changes, evidence) {
				t.Errorf("%s review missing %q", tc.policy, evidence)
			}
		}
	}
}
