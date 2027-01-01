// Package cliupdate replaces only the installed Linux CLI, under the normal
// host plan, approval, lock and audit protocol. It never inspects services.
package cliupdate

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/scripts"
)

const binary = "/usr/local/bin/stacksmith"

// InstalledPath is the one path allowed for a protected local task.
const InstalledPath = binary

// A trial verifies two releases and may fetch temporary Cosign twice.
// These limits bound each network operation, never the operator's decision.
func verificationLimit(candidate bool) time.Duration {
	if candidate {
		return 7 * time.Minute
	}
	return 5 * time.Minute
}

// Installation distinguishes a reinstall from the original copy even when
// the bytes match. Local tasks, trials and removal bind to this inode.
type Installation struct {
	Digest        string
	Device, Inode uint64
	Changed       int64
}

type selectionKey struct{}

// WithSelection binds an ordinary user's public comparison to the protected
// preview. It can only restrict a fresh resolution, never supply its result.
func WithSelection(ctx context.Context, digest string) context.Context {
	return context.WithValue(ctx, selectionKey{}, digest)
}

func (c Change) checkSelection(ctx context.Context) error {
	if expected, _ := ctx.Value(selectionKey{}).(string); expected != "" && expected != plan.Digest(c) {
		return errors.New("The installed copy or the published release changed. Check the version again before updating.")
	}
	return nil
}

var (
	// ErrInstallation names only the expected path, never the path of an
	// unexpected executable or a private filesystem diagnostic.
	ErrInstallation = errors.New("Cannot confirm the protected installation at " + binary + ". Check which copy runs. The file and its parent directories must be owned by root and writable only by root.")

	// ErrBeforeChange means Apply stopped before attempting rename or unlink.
	// Staging and a recovery copy may already exist.
	ErrBeforeChange = errors.New("stopped before changing the installed CLI path")

	// ErrVerification marks failures of the installed release verifier. Its
	// diagnostic already names the failed check and the safe next action.
	ErrVerification = errors.New("cannot verify")

	errUnknownVersion  = errors.New("The installed build has no known stable version. Check the active copy and its source before updating.")
	ErrReleaseSyntax   = errors.New("Use update cli --tag vX.Y.Z --commit SHA with a stable tag and its independently approved 40-character commit SHA.")
	ErrCandidateSyntax = errors.New("Use update cli --candidate vX.Y.Z on this host. Name one published prerelease without --tag or --commit.")
	ErrLatest          = errors.New("No newer version selected")

	stable      = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	reviewed    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	publication = regexp.MustCompile(`^([0-9v.]{1,64}) ([0-9a-f]{40}) ([1-9][0-9]{0,19}) ([0-9a-f]{40})\n$`)
)

func beforeChange(err error) error {
	return fmt.Errorf("%w: %w", ErrBeforeChange, err)
}

func ValidateTag(tag string) error {
	if !stable.MatchString(tag) {
		return errors.New("use a stable vX.Y.Z tag")
	}
	return nil
}

func Validate(tag, commit string) error {
	if ValidateTag(tag) != nil || !reviewed.MatchString(commit) {
		return ErrReleaseSyntax
	}
	return nil
}

func ValidateCandidate(tag string) error {
	if len(tag) > 64 || ValidateTag(tag) != nil {
		return ErrCandidateSyntax
	}
	return nil
}

// Compare canonical vX.Y.Z versions without narrowing any component to a
// machine integer. ValidateTag already excludes leading zeroes.
func compareVersions(a, b string) int {
	left, right := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i, digits := range left {
		if order := cmp.Compare(len(digits), len(right[i])); order != 0 {
			return order
		}
		if order := strings.Compare(digits, right[i]); order != 0 {
			return order
		}
	}
	return 0
}

// Apply fetches and verifies a fresh copy. Bind the release ID and exact
// Git object as well as the commit so replacing a publication or annotated
// tag cannot silently reuse the original approval.
type Change struct {
	Current, Tag, Commit    string
	ReleaseID, TagObject    string
	Before, After, Manifest string
	PinnedReleaseID         string `json:",omitempty"`
	Trial                   *Trial `json:",omitempty"`
	payload                 []byte
	reviewID                string
	needsRecoveryTool       bool
	previousTool            string
}

// The original first-update instructions pin the helper from 08ab1d0d.
// Trust only the bytes reviewed with that guide and the running updater's
// own embedded copy. Never accept a name, version or proposed release alone.
const originalTool = "4e9b766893f7e73aa8f0e04e9d0124f636c4eb03b85f7fc6015d57971c75a520"

func embeddedTool() string { return fmt.Sprintf("%x", sha256.Sum256(scripts.Recovery)) }

func KnownRecoveryTool(digest string) bool {
	return digest == originalTool || digest == embeddedTool()
}

// Bind a trial to one installation, even across a byte-identical reinstall.
// Inventory covers both publications and every candidate file and bundle.
type Trial struct {
	Installation Installation
	StableCommit string
	Inventory    string
}

func (c *Change) selectStable(result []byte) error {
	m := publication.FindSubmatch(result)
	if m == nil || Validate(string(m[1]), string(m[2])) != nil {
		return fmt.Errorf("%w the published stable revision. Stop and check the publication", ErrVerification)
	}
	tag, commit := string(m[1]), string(m[2])
	if (c.Tag != "" || c.Commit != "") && (c.Tag != tag || c.Commit != commit) {
		return errors.New("published stable target changed. Review a fresh plan")
	}
	c.Tag, c.Commit, c.ReleaseID, c.TagObject = tag, commit, string(m[3]), string(m[4])
	if ValidateTag(c.Current) != nil {
		return errUnknownVersion
	}
	switch compareVersions(tag, c.Current) {
	case -1:
		return fmt.Errorf("The installed version %s is newer than the published stable version %s. Refusing a downgrade.", c.Current, tag)
	case 0:
		return fmt.Errorf("Published stable matches the running version %s. %w.", tag, ErrLatest)
	}
	return nil
}

func (c Change) Previous() string { return binary + ".previous-" + c.Before }

func (c Change) Impact() plan.Impact {
	policy := "Strict selection from independent approval"
	if c.Trial != nil {
		policy = "One-time prerelease on this host only. You trust the publisher to select this revision. Ordinary updates still check stable and refuse a downgrade."
	} else if c.ReleaseID != "" {
		policy = "Published stable. You trust the publisher to select this revision."
	} else if ValidateTag(c.Current) == nil && ValidateTag(c.Tag) == nil && compareVersions(c.Tag, c.Current) < 0 {
		policy = "Strict downgrade. Confirm compatibility and independent approval for this older version."
	}
	changes := []string{fmt.Sprintf("Replace %s with %s for Linux %s", c.Current, c.Tag, runtime.GOARCH),
		binary, policy}
	if c.Trial != nil || c.ReleaseID == "" {
		release := "this version"
		if c.Trial != nil {
			release = "the candidate"
		}
		changes = append(changes, "The Docker filter, observer and other jobs use "+release+" on their next CLI call.")
		if c.Trial == nil && ValidateTag(c.Tag) == nil && compareVersions(c.Tag, "v0.6.0") <= 0 {
			// This preview alone writes v2, even on an otherwise empty host.
			changes = append(changes, c.Tag+" cannot read the v2 review saved for this change.")
			if c.Tag == "v0.5.0" || c.Tag == "v0.6.0" {
				changes = append(changes, "Saved work will report uncertainty and block first-update preparation.")
			}
			changes = append(changes, "Keep the records. Use a compatible CLI to manage saved work.")
		}
		changes = append(changes,
			"Confirm that the previous CLI can still read your settings and data. A rollback only restores the executable.",
			"After a disconnect, check this host offline", "sudo stacksmith-recover")
	}
	if c.needsRecoveryTool {
		// The full plan binds the old and new helper bytes. A different
		// helper at apply time always requires a new decision.
		if c.previousTool == "" {
			changes = append(changes, "Also install the offline recovery tool at", binary+"-recover")
		} else {
			changes = append(changes,
				"Replace the earlier offline recovery tool before the CLI", binary+"-recover",
				"Keep the verified earlier tool at", binary+"-recover.previous-"+c.previousTool,
				"The new tool can check earlier updates even if the CLI cannot start.")
		}
		changes = append(changes, "Recovery tool SHA-256", embeddedTool())
	}
	impact := plan.Impact{
		Changes: append(changes, "Source commit", c.Commit,
			"Current SHA-256", c.Before, "Proposed SHA-256", c.After,
		),
		Preserves:    []string{"All services, containers, configuration, data and timers"},
		Restarts:     []string{},
		Downtime:     "None. Running processes keep their original executable.",
		Recovery:     "Check offline after a disconnect\nsudo stacksmith-recover\nA separate decision can restore " + c.Current + " from " + c.Previous(),
		Verification: []string{"Re-verify both binaries and the exact signed checksum list", "Check offline recovery and the previous CLI before replacement", "Confirm " + c.Tag + " at the installed path and review fresh plans for pending work"},
	}
	if c.Trial != nil {
		impact.Downtime = "Running processes keep their version. If the candidate cannot start, new CLI calls fail."
		impact.Recovery = "Check even if the candidate cannot start\nsudo stacksmith-recover\nA separate offline rollback decision can restore " + c.Current + " from " + c.Previous()
		impact.Verification = []string{
			"Verified the signed stable copy and all six candidate files with their bundles.",
			"Release " + c.ReleaseID + " declares compatibility with " + c.Current + ". The CLI update leaves service data in place.",
			"Candidate inventory SHA-256", c.Trial.Inventory,
			"https://github.com/j2-ms/stacksmith/blob/" + c.Trial.StableCommit + "/docs/release.md#interruption-and-rollback",
			"After promotion the installed version stays in place. A newer stable version needs a fresh decision.",
			"The Docker filter, observer and other jobs use the candidate on their next CLI call. Check those callers again after rollback.",
		}
	}
	if c.needsRecoveryTool {
		impact.Recovery = "Keep this full review privately off-host. The recovery tool can check this update after approval.\n" + impact.Recovery
		return impact
	}
	impact.Recovery = "For a private off-host copy before approval\nsudo stacksmith-recover export\n" + impact.Recovery
	if c.Trial == nil && c.ReleaseID != "" && plan.ValidID.MatchString(c.Before) && plan.ValidID.MatchString(c.After) {
		// The full, exportable review is saved before this decision. It
		// stays available without a running CLI, network or terminal history.
		impact = impact.WithReview(
			"Signed stable release verified.",
			"Only the CLI changes. Services stay up.",
			"Finish pending work first. Other saved changes will need a new review.",
			"I'll keep "+c.Current+" for offline recovery.",
			"For a private copy before approval", "sudo stacksmith-recover export",
			"After a disconnect", "sudo stacksmith-recover",
		)
	}
	return impact
}
