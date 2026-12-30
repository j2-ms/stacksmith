package cliupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

// The installed stable verifier establishes the rollback target. The
// candidate policy consumes only that selection and reads public metadata.
// Neither policy is supplied by the proposed release.
func resolveCandidate(ctx context.Context, current, tag, directory string) (candidate, error) {
	var selected candidate
	stable, err := verifier(ctx, "/", "--resolve").Output()
	if err != nil {
		if ctx.Err() != nil {
			return selected, ctx.Err()
		}
		return selected, fmt.Errorf("%w the rollback release. Check GitHub API access and the stable publication", ErrVerification)
	}
	m := publication.FindSubmatch(stable)
	if m == nil || string(m[1]) != current {
		return selected, errors.New("Start a trial only from the current stable CLI. Check the active copy and run stacksmith update first.")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	args := []string{scripts.ResolveCandidate, "--resolve", tag}
	if directory != "" {
		args = append(args, directory)
	}
	cmd := policy(ctx, "/", `exec python3 -ISB -c "$@"`, args...)
	cmd.Stdin = bytes.NewReader(stable)
	result, err := cmd.Output()
	if ctx.Err() != nil {
		return selected, ctx.Err()
	}
	if err != nil || json.Unmarshal(result, &selected) != nil ||
		selected.Tag != tag || selected.Stable != current || selected.StableCommit != string(m[2]) ||
		Validate(tag, selected.Commit) != nil || !reviewed.MatchString(selected.TagObject) || selected.ReleaseID == "" {
		return candidate{}, fmt.Errorf("%w candidate %s. Check GitHub API access, its publication, files and compatibility with %s. Keep the stable CLI", ErrVerification, tag, current)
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
	first, err := resolveCandidate(ctx, c.Current, c.Tag, "")
	if err != nil {
		return err
	}
	if c.Commit != "" && c.Commit != first.Commit {
		return errors.New("The candidate revision changed. Check the publication before a new review.")
	}
	stableDir := filepath.Join(work, "stable")
	if err = download(ctx, work, "--download", c.Current, first.StableCommit, stableDir); err != nil {
		return err
	}
	if digest, err := fileDigest(filepath.Join(stableDir, "stacksmith-linux-"+runtime.GOARCH)); err != nil || digest != c.Before {
		return errors.New("The installed CLI does not match the signed stable recovery version. Check the active file before a trial.")
	}
	if err = download(ctx, work, "--download-all", c.Tag, first.Commit, dir); err != nil {
		return err
	}
	progress.Report(ctx, "Rechecking the candidate, signatures and stable recovery target")
	verified, err := resolveCandidate(ctx, c.Current, c.Tag, dir)
	if err != nil {
		return err
	}
	if verified != first {
		return errors.New("The candidate or stable release changed during verification. Review a fresh plan.")
	}
	c.Commit, c.ReleaseID, c.TagObject = first.Commit, first.ReleaseID.String(), first.TagObject
	c.Trial = &Trial{Installation: installation, StableCommit: first.StableCommit, Inventory: first.inventory}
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
