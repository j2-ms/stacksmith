package cliupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/state"
	"github.com/j2-ms/stacksmith/scripts"
)

func installed() (string, error) {
	if err := state.CheckPath(filepath.Dir(binary), false); err != nil {
		return "", err
	}
	fi, err := os.Lstat(binary)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|0122) != 0100 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return "", errors.New("expected a protected root-owned executable at " + binary)
	}
	// A process waiting for the lock can already be running a replaced inode.
	running, err := os.Stat("/proc/self/exe")
	if err != nil || !os.SameFile(fi, running) {
		return "", errors.New("run the currently installed " + binary)
	}
	f, err := os.Open(binary)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func Plan(ctx context.Context, tag, commit string) (Change, error) {
	var c Change
	if err := Validate(tag, commit); err != nil {
		return c, err
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return c, errors.New("CLI replacement requires Linux amd64 or arm64")
	}
	before, err := installed()
	if err != nil {
		return c, err
	}
	work, err := os.MkdirTemp(state.Home, ".release-*")
	if err != nil {
		return c, err
	}
	defer os.RemoveAll(work)
	dir := filepath.Join(work, "assets")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	// Use our embedded verifier, never a script from the proposed release.
	// Pass data as positional arguments, with no inherited shell or tool config.
	cmd := exec.CommandContext(ctx, "/bin/bash", "-p", "-c", scripts.VerifyRelease,
		"verify-release.sh", "--download", tag, commit, dir)
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + work, "TMPDIR=" + work}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		return c, fmt.Errorf("release download or verification failed for %s (check the approved commit, curl and Cosign): %w", tag, err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "stacksmith-linux-"+runtime.GOARCH))
	if err != nil {
		return c, err
	}
	after := fmt.Sprintf("%x", sha256.Sum256(data))
	if before == after {
		return c, errors.New("the verified release is already installed")
	}
	return Change{Tag: tag, Commit: commit, Before: before, After: after,
		Manifest: fmt.Sprintf("%x", sha256.Sum256(manifest)), payload: data}, nil
}

// An interrupted attempt may have published the backup but not the new CLI.
// Reuse only that same inode. Never overwrite a different backup or symlink.
func preserve(path, backup string) error {
	if err := os.Link(path, backup); !errors.Is(err, os.ErrExist) {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	saved, err := os.Lstat(backup)
	if err != nil || !os.SameFile(current, saved) {
		return errors.New("conflicting backup at " + backup)
	}
	return nil
}

func (c Change) Apply(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dir, err := os.Open(filepath.Dir(binary))
	if err != nil {
		return err
	}
	defer dir.Close()
	stage, err := os.CreateTemp(dir.Name(), ".stacksmith-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err = stage.Write(c.payload); err != nil {
		return err
	}
	if err = stage.Chmod(0755); err != nil {
		return err
	}
	if err = stage.Sync(); err != nil {
		return err
	}
	if err = stage.Close(); err != nil {
		return err
	}
	// Probe only the verified candidate, before touching the live name.
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, stage.Name(), "--json", "--version")
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil || string(out) != fmt.Sprintf("{\"schemaVersion\":1,\"version\":%q}\n", c.Tag) {
		return errors.New("verified CLI failed the version check before replacement")
	}
	before, err := installed()
	if err != nil || before != c.Before {
		return errors.New("installed CLI changed since verification")
	}
	if err = preserve(binary, c.Previous()); err != nil {
		return fmt.Errorf("cannot preserve previous CLI: %w", err)
	}
	if err = dir.Sync(); err != nil {
		return err
	}
	// The rename is the commit point. The live path never goes missing.
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Rename(stage.Name(), binary); err != nil {
		return err
	}
	if err = dir.Sync(); err != nil {
		return fmt.Errorf("CLI replaced but directory sync failed, inspect %s and %s: %w", binary, c.Previous(), err)
	}
	return nil
}
