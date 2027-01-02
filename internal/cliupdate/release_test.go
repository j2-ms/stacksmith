package cliupdate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/scripts"
)

func TestTrialVerificationLimitsNetworkTime(t *testing.T) {
	ordinary, trial := verificationLimit(false), verificationLimit(true)
	if ordinary != 5*time.Minute || trial != 7*time.Minute {
		t.Fatalf("verification budgets %s (stable) and %s (trial)", ordinary, trial)
	}
}

// Passing main CI is required before publication. The actual v0.6.0
// updater can trial and return with its own v1 records. That alone cannot
// justify a declaration covering the v2 work written by this revision.
func TestTrialDeclarationCoversSavedReviewFormat(t *testing.T) {
	check := func(tag string, schema int) bool {
		return ValidateTag(tag) == nil && (schema == 1 || compareVersions(tag, "v0.6.0") > 0)
	}
	if !check("v0.6.0", 1) || check("v0.6.0", 2) || !check("v1.2.3", 2) {
		t.Fatal("a trial must account for the saved work left after rollback")
	}
	base, err := os.ReadFile("../../.github/trial-base")
	if os.IsNotExist(err) {
		return // direct stable release or development without a proposed trial
	}
	tag, newline := strings.CutSuffix(string(base), "\n")
	review := plan.New(time.Now(), plan.Request{Action: "update", Target: "cli"}, discovery.Snapshot{}, nil, plan.Impact{})
	if err != nil || !newline || !check(tag, review.SchemaVersion) {
		t.Fatal("do not declare rollback to a CLI that cannot read this release's saved reviews. Test deferred and discarded work with a compatible stable reader first")
	}
}

func TestInstalledRecoveryHelperCompatibility(t *testing.T) {
	current := fmt.Sprintf("%x", sha256.Sum256(scripts.Recovery))
	// Any shipped tool can remain installed indefinitely after an update
	// or rollback. Exercise every migration against the native fixtures.
	const reviewed = "4d77855ec02ec63e4080b36a5f2b7673d878215b715207181cc7424c982f1f80"
	if current != reviewed {
		t.Fatal("review the changed tool and test migration from every shipped revision in the native fixtures")
	}
	if !KnownRecoveryTool(current) || originalTool == v070Tool {
		t.Fatal("the updater must recognize the current helper and two distinct predecessors")
	}
	for _, prior := range []string{originalTool, v070Tool} {
		if current == prior || !KnownRecoveryTool(prior) || !strings.Contains(string(scripts.Recovery), `"`+prior+`"`) {
			t.Fatalf("the signed installer and updater must recognize the reviewed predecessor %s", prior)
		}
	}
	for _, other := range []string{"", "v1", strings.Repeat("f", 64), current + "0", originalTool[:63], v070Tool[:63], strings.ToUpper(v070Tool)} {
		if KnownRecoveryTool(other) {
			t.Fatal("unrecognized recovery tool accepted")
		}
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
	if !strings.Contains(review.Downtime, "new CLI calls fail") || len(review.Restarts) != 0 || len(review.Review()) == 0 {
		t.Fatal("missing trial availability risk or unexpected restart", review)
	}
	checkDecision(t, c, review, "One-time prerelease", c.Commit, "Docker filter", "fail", "compatibility", "only the executable", "sudo stacksmith-recover")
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
	other := c
	other.After = strings.Repeat("d", 64)
	if !c.AddsRecoveryTool(installed) || c.AddsRecoveryTool(missing) || other.AddsRecoveryTool(installed) {
		t.Fatal("diagnose a newly required tool only when the reviewed release is unchanged")
	}
	if plan.Digest(installed) == plan.Digest(missing) || len(installed.Review()) == 0 || !strings.Contains(strings.Join(missing.Review(), " "), "Also install stacksmith-recover") ||
		!strings.Contains(installed.Recovery, "sudo stacksmith-recover export") ||
		strings.Contains(missing.Recovery, "sudo stacksmith-recover export") ||
		!strings.Contains(strings.Join(missing.Changes, " "), binary+"-recover") ||
		!strings.HasSuffix(missing.Recovery, " "+c.Previous()) {
		t.Fatal("missing tool must be disclosed without recommending an unavailable export")
	}
	c.previousTool = originalTool
	replacement := c.Impact()
	if !c.AddsRecoveryTool(installed) || c.AddsRecoveryTool(missing) || c.AddsRecoveryTool(replacement) {
		t.Fatal("cannot call a changed recovery tool the only new effect if it was already in scope")
	}
	if plan.Digest(missing) == plan.Digest(replacement) || !strings.Contains(strings.Join(replacement.Review(), " "), "Also replace stacksmith-recover") ||
		strings.Contains(replacement.Recovery, "sudo stacksmith-recover export") {
		t.Fatal("replacing an earlier tool requires a separate choice")
	}
	for _, item := range []string{binary + "-recover.previous-" + originalTool, embeddedTool(), "before the CLI"} {
		if !strings.Contains(strings.Join(replacement.Changes, " "), item) {
			t.Error("missing helper migration evidence", item)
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
}

func TestStrictUpdatesKeepPolicyAndEvidence(t *testing.T) {
	const commit = "0123456789012345678901234567890123456789"
	pinned := Change{
		Current: "v1.0.0", Tag: "v1.1.0", Commit: commit, PinnedReleaseID: "42",
		Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64), Manifest: strings.Repeat("c", 64),
	}
	// A strict pin records its ID separately and retains its approval policy.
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
		checkDecision(t, pinned, impact, tc.policy, commit, "Docker filter", "settings and data", "sudo stacksmith-recover")
		changes := strings.Join(impact.Changes, " ")
		lead, _, _ := strings.Cut(changes, "Source commit")
		for _, item := range []string{pinned.Tag, "Docker filter", "next CLI call", "settings and data", "sudo stacksmith-recover"} {
			if !strings.Contains(lead, item) {
				t.Errorf("pinned review must explain %q before the hashes", item)
			}
		}
		for _, evidence := range []string{tc.policy, commit, pinned.Before, pinned.After} {
			if !strings.Contains(changes, evidence) {
				t.Errorf("%s review missing %q", tc.policy, evidence)
			}
		}
	}
}

func TestPinnedReviewExplainsWhatTheSelectedCLIWillRead(t *testing.T) {
	for _, tc := range []struct {
		tag                  string
		incompatible, bridge bool
	}{
		{"v0.4.0", true, false},
		{"v0.5.0", true, true},
		{"v0.6.0", true, true},
		{"v0.7.0", false, false},
		{"v0.7.1", false, false},
		{"v1.0.0", false, false},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			c := Change{Current: "v1.1.0", Tag: tc.tag, Commit: strings.Repeat("c", 40),
				Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64)}
			impact := c.Impact()
			lead, evidence, ok := strings.Cut(strings.Join(impact.Changes, " "), "Source commit")
			if !ok || len(impact.Review()) == 0 || !strings.HasSuffix(evidence, "Current SHA-256 "+c.Before+" Proposed SHA-256 "+c.After) {
				t.Fatal("lost the full review or offline evidence", impact)
			}
			for _, warning := range []string{tc.tag + " cannot read the v2 review saved for this change", "Keep the records", "compatible CLI"} {
				if strings.Contains(lead, warning) != tc.incompatible || strings.Contains(strings.Join(impact.Review(), " "), warning) != tc.incompatible {
					t.Errorf("incorrect saved work warning %q in %s", warning, lead)
				}
			}
			if strings.Contains(lead, "uncertainty and block first-update preparation") != tc.bridge || strings.Contains(strings.Join(impact.Review(), " "), "block first-update preparation") != tc.bridge {
				t.Errorf("incorrect first-update advice in %s", lead)
			}
			olderTool := tc.tag == "v0.7.0" || tc.tag == "v0.7.1"
			for _, text := range []string{lead, strings.Join(impact.Review(), " ")} {
				if strings.Contains(text, "block future CLI updates and erasure") != olderTool {
					t.Errorf("incorrect recovery tool advice in %s", text)
				}
			}
		})
	}
}

func checkDecision(t *testing.T, c Change, impact plan.Impact, required ...string) {
	t.Helper()
	text := strings.Join(impact.Review(), " ")
	for _, need := range required {
		if !strings.Contains(text, need) {
			t.Errorf("missing %q before the decision: %s", need, text)
		}
	}
	for _, raw := range []string{c.Before, c.After, c.Previous(), "SHA-256", "export"} {
		if strings.Contains(text, raw) {
			t.Errorf("unrequested audit evidence %q: %s", raw, text)
		}
	}
}

func TestRoutineOnlyAfterMatchingStableAndHelperChecks(t *testing.T) {
	c := Change{Current: "v1.2.3", Tag: "v1.2.4", Commit: strings.Repeat("a", 40),
		ReleaseID: "42", TagObject: strings.Repeat("b", 40), Before: strings.Repeat("c", 64)}
	ctx := WithSelection(t.Context(), plan.Digest(c))
	if c.Routine(ctx) {
		t.Fatal("a public comparison cannot authorize replacement")
	}
	c.After, c.Manifest, c.payload = strings.Repeat("d", 64), strings.Repeat("e", 64), []byte("verified")
	if c.Routine(ctx) {
		t.Fatal("missing helper check")
	}
	c.helperVerified = true
	if !c.Routine(ctx) || c.Routine(t.Context()) {
		t.Fatal("an exact selection must be present")
	}
	for name, change := range map[string]func(*Change){
		"current version": func(c *Change) { c.Current = c.Tag },
		"downgrade":       func(c *Change) { c.Current = "v2.0.0" },
		"reissued":        func(c *Change) { c.ReleaseID = "43" },
		"moved":           func(c *Change) { c.TagObject = strings.Repeat("f", 40) },
		"installation":    func(c *Change) { c.Before = strings.Repeat("f", 64) },
		"commit":          func(c *Change) { c.Commit = strings.Repeat("f", 40) },
		"same bytes":      func(c *Change) { c.After = c.Before },
		"unsigned":        func(c *Change) { c.Manifest = "" },
		"missing payload": func(c *Change) { c.payload = nil },
		"pinned":          func(c *Change) { c.PinnedReleaseID = c.ReleaseID },
		"trial":           func(c *Change) { c.Trial = &Trial{} },
		"missing tool":    func(c *Change) { c.needsRecoveryTool = true },
		"older tool":      func(c *Change) { c.previousTool = originalTool },
	} {
		t.Run(name, func(t *testing.T) {
			other := c
			change(&other)
			if other.Routine(ctx) {
				t.Fatal("an extra effect or change to the selected release cannot be automatic")
			}
		})
	}
}
