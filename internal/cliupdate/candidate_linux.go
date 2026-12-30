package cliupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/scripts"
)

type candidate struct {
	Tag, Commit, TagObject string
	ReleaseID              json.Number
	Stable, StableCommit   string
	inventory              string
}

// Preserve the complete stable selection, including the release and Git
// object IDs, across both downloads.
type trialBase struct {
	selection, tag, commit string
}

func resolveTrialBase(ctx context.Context, current string) (trialBase, error) {
	stable, err := verifier(ctx, "/", "--resolve").Output()
	if err != nil {
		if ctx.Err() != nil {
			return trialBase{}, ctx.Err()
		}
		return trialBase{}, fmt.Errorf("%w the rollback release. Check GitHub API access, rate limits and the stable publication", ErrVerification)
	}
	m := publication.FindSubmatch(stable)
	if m == nil || string(m[1]) != current {
		return trialBase{}, errors.New("Start a trial only from the current stable CLI. Check the active copy and run stacksmith update first.")
	}
	return trialBase{string(stable), current, string(m[2])}, nil
}

// Both policies come from the installed CLI. The candidate policy consumes
// the stable selection and reads public metadata.
func (base trialBase) resolveCandidate(ctx context.Context, tag, directory string) (candidate, error) {
	var selected candidate
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	args := []string{scripts.ResolveCandidate, "--resolve", tag}
	if directory != "" {
		args = append(args, directory)
	}
	cmd := policy(ctx, "/", `exec python3 -ISB -c "$@"`, args...)
	cmd.Stdin = strings.NewReader(base.selection)
	result, err := cmd.Output()
	if ctx.Err() != nil {
		return selected, ctx.Err()
	}
	if err != nil || json.Unmarshal(result, &selected) != nil ||
		selected.Tag != tag || selected.Stable != base.tag || selected.StableCommit != base.commit ||
		Validate(tag, selected.Commit) != nil || !reviewed.MatchString(selected.TagObject) || selected.ReleaseID == "" {
		return candidate{}, fmt.Errorf("%w candidate %s. Check GitHub API access, rate limits, publication, files and compatibility with %s. Keep the stable CLI", ErrVerification, tag, base.tag)
	}
	// This is the same canonical record used to approve promotion. Include
	// the final LF and every asset, including the six verification bundles.
	selected.inventory = fmt.Sprintf("%x", sha256.Sum256(result))
	return selected, nil
}

func (c *Change) verifyTrial(ctx context.Context, work, dir string, installation Installation) error {
	c.Before = installation.Digest
	if ValidateTag(c.Current) != nil || compareVersions(c.Tag, c.Current) <= 0 {
		return errors.New("Choose a candidate newer than the installed stable CLI.")
	}
	progress.Report(ctx, "Checking the one-time candidate and the way back to "+c.Current)
	if !c.recoveryReady(ctx, false) {
		return errors.New("Cannot establish offline recovery. Check the saved executable and rollback tools before starting a trial.")
	}
	base, err := resolveTrialBase(ctx, c.Current)
	if err != nil {
		return err
	}
	// Only a new review needs to discover the candidate commit. Resume and
	// apply already pin it in the plan. Always re-read the full inventory
	// against the verified bytes before returning a review or consuming a plan.
	var first candidate
	if c.Commit == "" {
		first, err = base.resolveCandidate(ctx, c.Tag, "")
		if err != nil {
			return err
		}
		c.Commit = first.Commit
	}
	stableDir := filepath.Join(work, "stable")
	if err = download(ctx, work, "--download", c.Current, base.commit, stableDir); err != nil {
		return err
	}
	if digest, err := fileDigest(filepath.Join(stableDir, "stacksmith-linux-"+runtime.GOARCH)); err != nil || digest != c.Before {
		return errors.New("The installed CLI does not match the signed stable recovery version. Check the active file before a trial.")
	}
	if err = download(ctx, work, "--download-all", c.Tag, c.Commit, dir); err != nil {
		return err
	}
	progress.Report(ctx, "Rechecking the candidate, signatures and stable recovery target")
	latest, err := resolveTrialBase(ctx, c.Current)
	if err != nil {
		return err
	}
	if latest != base {
		return errors.New("The stable recovery release changed. Review a fresh plan.")
	}
	verified, err := latest.resolveCandidate(ctx, c.Tag, dir)
	if err != nil {
		return err
	}
	if verified.Commit != c.Commit || first.inventory != "" && verified != first {
		return errors.New("The candidate or stable release changed during verification. Review a fresh plan.")
	}
	c.ReleaseID, c.TagObject = verified.ReleaseID.String(), verified.TagObject
	c.Trial = &Trial{Installation: installation, StableCommit: base.commit, Inventory: verified.inventory}
	return nil
}

// Check the tools used by docs/release.md's offline rollback, then start
// the exact protected backup after syncing it and before the live rename.
func (c Change) recoveryReady(ctx context.Context, saved bool) bool {
	const check = `export PATH=/usr/bin:/bin
	for tool in stat flock sha256sum mktemp ln mv sync rm; do type -P "$tool" >/dev/null || exit 1; done
	PATH=/usr/bin:/bin:/usr/local/bin python3 -ISB -c 'import hashlib, json, os, sys'`
	if policy(ctx, "/", check).Run() != nil {
		return false
	}
	path := c.Previous()
	info, err := os.Lstat(path)
	if !saved && errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !trustedExecutable(info) {
		return false
	}
	digest, err := fileDigest(path)
	return err == nil && digest == c.Before && (!saved || starts(ctx, path, c.Current))
}
