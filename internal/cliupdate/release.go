// Package cliupdate replaces only the installed Linux CLI, under the normal
// host plan, approval, lock and audit protocol. It never inspects services.
package cliupdate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
)

const binary = "/usr/local/bin/stacksmith"

// InstalledPath is the one path allowed for a protected local task.
const InstalledPath = binary

// Installation distinguishes a reinstall from the original copy even when
// the bytes match. Only a local handoff or removal binds to this inode.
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
	// ErrBeforeChange means Apply stopped before attempting rename or unlink.
	// Staging and a recovery copy may already exist.
	ErrBeforeChange = errors.New("stopped before changing the installed CLI path")

	// ErrVerification marks failures of the installed release verifier. Its
	// diagnostic already names the failed check and the safe next action.
	ErrVerification = errors.New("cannot verify")

	errUnknownVersion = errors.New("The installed build has no known stable version. Check the active copy and its source before updating.")
	ErrReleaseSyntax  = errors.New("Use update cli --tag vX.Y.Z --commit SHA with a stable tag and its independently approved 40-character commit SHA.")
	ErrLatest         = errors.New("No newer version selected")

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
	payload                 []byte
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
	if c.ReleaseID != "" {
		policy = "Published stable. You trust the publisher to select this revision."
	} else if ValidateTag(c.Current) == nil && ValidateTag(c.Tag) == nil && compareVersions(c.Tag, c.Current) < 0 {
		policy = "Strict downgrade. Confirm compatibility and independent approval for this older version."
	}
	return plan.Impact{
		Changes: []string{
			fmt.Sprintf("Replace %s with %s for Linux %s", c.Current, c.Tag, runtime.GOARCH),
			binary, policy, "Source commit", c.Commit,
			"Current SHA-256", c.Before, "Proposed SHA-256", c.After,
		},
		Preserves:    []string{"All services, containers, configuration, data and timers"},
		Restarts:     []string{},
		Downtime:     "None. Running processes keep their original executable.",
		Recovery:     "Restore the previous executable from " + c.Previous(),
		Verification: []string{"Re-verify both binaries and the exact signed checksum list", "Confirm " + c.Tag + " at the installed path and review fresh plans for pending work"},
	}
}
