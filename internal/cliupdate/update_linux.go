package cliupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"github.com/j2-ms/stacksmith/scripts"
)

// Only accept the verifier's known failure classes and fixed asset names.
// Even apparently printable stderr from a tool can contain a private URL.
var diagnosis = regexp.MustCompile(`(?:^|\n)Verification failed: (cannot download|download timed out for|cannot confirm signature for|signature check timed out for|missing or unsafe file) ((?:SHA256SUMS|LICENSE|NOTICE|install\.sh|stacksmith-linux-(?:amd64|arm64))(?:\.sigstore\.json)?)\n$`)
var releaseID = regexp.MustCompile(`^[1-9][0-9]{0,19}\n$`)

func verificationFailure(tag string, stderr []byte) error {
	reason := "check trusted Bash, curl, executable temporary storage and Sigstore access"
	if m := diagnosis.FindSubmatch(stderr); m != nil {
		action := "Check the approved tag, network and free space"
		switch string(m[1]) {
		case "cannot confirm signature for", "signature check timed out for":
			action = "Stop and check approval and Sigstore access"
		case "missing or unsafe file":
			action = "Stop and check the release and download directory"
		}
		reason = fmt.Sprintf("%s %s. %s", m[1], m[2], action)
	} else if bytes.HasSuffix(stderr, []byte("Verification failed: unexpected file list or checksum mismatch\n")) {
		reason = "unexpected file list or checksum mismatch. Stop and report the discrepancy privately"
	} else if bytes.HasSuffix(stderr, []byte("Verification failed: temporary Cosign checksum mismatch\n")) {
		reason = "temporary Cosign checksum mismatch. Stop and report the discrepancy privately"
	} else if bytes.HasSuffix(stderr, []byte("Verification failed: cannot download temporary Cosign\n")) {
		reason = "cannot download temporary Cosign. Check HTTPS access to GitHub and available space"
	}
	return fmt.Errorf("%w %s: %s", ErrVerification, tag, reason)
}

func trustedExecutable(fi os.FileInfo) bool {
	return fi.Mode().IsRegular() && fi.Mode()&0100 != 0 &&
		fi.Mode()&(os.ModeSetuid|os.ModeSetgid|0022) == 0 && fi.Sys().(*syscall.Stat_t).Uid == 0
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return hashFile(f)
}

func hashFile(f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func installed() (string, error) {
	id, err := InstalledIdentity()
	return id.Digest, err
}

// InstalledIdentity hashes the same file descriptor it identifies. Check
// the live name after hashing in case another process replaced it meanwhile.
func InstalledIdentity() (Installation, error) {
	if err := state.CheckPath(filepath.Dir(binary), false); err != nil {
		return Installation{}, err
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return Installation{}, err
	}
	defer f.Close()
	digest, err := hashFile(f)
	if err != nil {
		return Installation{}, err
	}
	running, err := f.Stat()
	if err != nil {
		return Installation{}, err
	}
	fi, err := os.Lstat(binary)
	if err != nil || !trustedExecutable(fi) {
		return Installation{}, errors.New("expected a protected root-owned executable at " + binary)
	}
	if !os.SameFile(fi, running) {
		return Installation{}, errors.New("run the currently installed " + binary)
	}
	stat := running.Sys().(*syscall.Stat_t)
	return Installation{digest, uint64(stat.Dev), stat.Ino, stat.Ctim.Nano()}, nil
}

// CheckStable uses the embedded resolver only. No private state, service
// probes, installer downloads or temporary files are needed for comparison.
func CheckStable(ctx context.Context, version string) (Change, error) {
	c := Change{Current: version}
	before, err := installed()
	if err != nil {
		return c, err
	}
	if ValidateTag(version) != nil {
		return c, errUnknownVersion
	}
	c.Before = before
	progress.Report(ctx, "Checking the latest stable version")
	defer progress.Wait(ctx, "Checking the latest stable version")()
	err = c.resolve(ctx)
	if err == nil || errors.Is(err, ErrLatest) {
		if current, check := installed(); check != nil || current != before {
			return c, errors.New("The installed Stacksmith changed during the check. Confirm the active copy before starting again.")
		}
	}
	return c, err
}

func (c *Change) resolve(ctx context.Context) error {
	result, err := verifier(ctx, "/", "--resolve").Output()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w the stable release. Check trusted Python 3, GitHub API access, rate limits and publication metadata", ErrVerification)
	}
	return c.selectStable(result)
}

// Run the installed policy with no inherited shell or tool configuration.
// A canceled request also terminates downloads and verifier subprocesses.
func verifier(ctx context.Context, work string, args ...string) *exec.Cmd {
	return policy(ctx, work, scripts.VerifyRelease, args...)
}

func policy(ctx context.Context, work, script string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/bash", append([]string{"-p", "-c", script, "start"}, args...)...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + work, "TMPDIR=" + work}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func Plan(ctx context.Context, r plan.Request, version string) (Change, error) {
	c := Change{Tag: r.Tag, Commit: r.Commit, Current: version}
	if r.Candidate {
		if r.PublishedStable || ValidateCandidate(c.Tag) != nil || c.Commit != "" && Validate(c.Tag, c.Commit) != nil {
			return c, ErrCandidateSyntax
		}
	} else if !r.PublishedStable {
		if err := Validate(c.Tag, c.Commit); err != nil {
			return c, err
		}
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return c, errors.New("CLI replacement requires Linux amd64 or arm64")
	}
	installation, err := InstalledIdentity()
	if err != nil {
		return c, err
	}
	before := installation.Digest
	work, err := os.MkdirTemp(state.Home, ".release-*")
	if err != nil {
		return c, err
	}
	defer os.RemoveAll(work)
	dir := filepath.Join(work, "assets")
	ctx, cancel := context.WithTimeout(ctx, verificationLimit(r.Candidate))
	defer cancel()
	if !r.Candidate {
		if r.PublishedStable && r.Tag != "" {
			progress.Report(ctx, "Rechecking the selected release before installation")
			defer progress.Wait(ctx, "Rechecking the signed release before installation")()
		} else {
			defer progress.Wait(ctx, "Verifying the signed Stacksmith release")()
		}
	}
	if r.PublishedStable {
		c.Before = before
		if err := c.resolve(ctx); err != nil {
			return c, err
		}
		if err := c.checkSelection(ctx); err != nil {
			return c, err
		}
	}
	if r.Candidate {
		err = c.verifyTrial(ctx, work, dir, installation)
	} else {
		if !r.PublishedStable || r.Tag == "" {
			progress.Report(ctx, "Checking the signature and downloads for "+c.Tag)
		}
		err = download(ctx, work, "--download", c.Tag, c.Commit, dir)
	}
	if err != nil {
		return c, err
	}
	if r.PublishedStable {
		// Fetches and signatures can take minutes. A reissued release or
		// moved tag must invalidate the plan even if the version is unchanged.
		release, object := c.ReleaseID, c.TagObject
		if err := c.resolve(ctx); err != nil {
			return c, err
		}
		if c.ReleaseID != release || c.TagObject != object {
			return c, errors.New("The published release changed during verification. Review a new plan.")
		}
	} else if !r.Candidate && compareVersions(c.Tag, "v0.6.0") > 0 {
		// Earlier tags predate candidate publication. Preserve their
		// independent pins without a new GitHub API dependency.
		progress.Report(ctx, "Checking that the pinned version is a published stable release")
		record, err := policy(ctx, "/", `exec python3 -ISB -c "$@"`, scripts.ResolveCandidate, "--published", c.Tag, c.Commit).Output()
		if err != nil || !releaseID.Match(record) {
			return c, fmt.Errorf("%w %s as a published stable release. Check the GitHub API and approval. Use --candidate for trials", ErrVerification, c.Tag)
		}
		c.PinnedReleaseID = string(bytes.TrimSpace(record))
	}
	if current, err := InstalledIdentity(); err != nil || current.Digest != before || r.Candidate && current != installation {
		return c, errors.New("The installed Stacksmith changed during verification. Check the active copy.")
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
	tool, err := InspectRecoveryTool()
	if err != nil {
		return c, err
	}
	if tool != embeddedTool() {
		c.needsRecoveryTool, c.previousTool = true, tool
	} else {
		c.helperVerified = true
	}
	c.Before, c.After, c.Manifest, c.payload = before, after, fmt.Sprintf("%x", sha256.Sum256(manifest)), data
	return c, nil
}

func download(ctx context.Context, work, mode, tag, commit, dir string) error {
	cmd := verifier(ctx, work, mode, tag, commit, dir)
	if mode == "--download-all" {
		defer progress.Wait(ctx, "Verifying the candidate and its release files")()
	}
	if _, err := cmd.Output(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("%w %s: release verification timed out. Check network and Sigstore access", ErrVerification, tag)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Output retains a bounded prefix and suffix of stderr on failure.
		if exit, ok := err.(*exec.ExitError); ok {
			return verificationFailure(tag, exit.Stderr)
		}
		return fmt.Errorf("%w %s: local verifier could not start. Check /bin/bash and the private staging directory", ErrVerification, tag)
	}
	return nil
}

func starts(ctx context.Context, path, version string) bool {
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, path, "--json", "--version")
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	return err == nil && string(out) == fmt.Sprintf("{\"schemaVersion\":1,\"version\":%q}\n", version)
}

// A retry may find the very same inode. Returning to a previously installed
// release can also leave a matching, protected backup with a different inode.
// Never overwrite either one, or accept a symlink in its place.
func preserve(path, backup, expected string) error {
	if err := os.Link(path, backup); !errors.Is(err, os.ErrExist) {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	saved, err := os.Lstat(backup)
	if err == nil && os.SameFile(current, saved) {
		return nil
	}
	if err == nil && trustedExecutable(saved) && saved.Size() == current.Size() {
		if digest, err := fileDigest(backup); err == nil && digest == expected {
			return nil
		}
	}
	return errors.New("conflicting backup at " + backup)
}

func (c Change) Apply(ctx context.Context) error {
	if ctx.Err() != nil {
		return beforeChange(ctx.Err())
	}
	dir, err := os.Open(filepath.Dir(binary))
	if err != nil {
		return beforeChange(err)
	}
	defer dir.Close()
	stage, err := os.CreateTemp(dir.Name(), ".stacksmith-update-*")
	if err != nil {
		return beforeChange(err)
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err = stage.Write(c.payload); err != nil {
		return beforeChange(err)
	}
	if err = stage.Chmod(0755); err != nil {
		return beforeChange(err)
	}
	if err = stage.Sync(); err != nil {
		return beforeChange(err)
	}
	if err = stage.Close(); err != nil {
		return beforeChange(err)
	}
	// Probe only the verified candidate, before touching the live name.
	progress.Report(ctx, "Checking that Stacksmith "+c.Tag+" starts")
	if !starts(ctx, stage.Name(), c.Tag) {
		return beforeChange(progress.Failure("Verified CLI failed the version check before replacement"))
	}
	before, err := InstalledIdentity()
	if err != nil || before.Digest != c.Before || c.Trial != nil && before != c.Trial.Installation {
		return beforeChange(progress.Failure("Installed CLI changed since verification"))
	}

	if err = preserve(binary, c.Previous(), c.Before); err != nil {
		return beforeChange(progress.Failure("Cannot preserve the previous CLI. Check the recovery copy before replacement"))
	}
	if err = dir.Sync(); err != nil {
		return beforeChange(progress.Failure("Cannot confirm the recovery copy is durable. Replacement stopped"))
	}
	progress.Report(ctx, "Verifying the previous version for offline recovery")
	if !c.recoveryReady(ctx, true) || !c.checkRecovery(ctx, "--probe") {
		return beforeChange(progress.Failure("Cannot confirm the previous CLI and offline recovery"))
	}
	// Taking the backup link can change ctime. The live name must
	// still refer to this running process and the verified bytes.
	if digest, err := installed(); err != nil || digest != c.Before {
		return beforeChange(progress.Failure("Installed CLI changed during the recovery check"))
	}
	fi, err := os.Lstat(stage.Name())
	if err != nil || !trustedExecutable(fi) || fi.Size() != int64(len(c.payload)) {
		return beforeChange(progress.Failure("Unsafe staged CLI"))
	}
	if digest, err := fileDigest(stage.Name()); err != nil || digest != c.After {
		return beforeChange(progress.Failure("Staged CLI differs from the verified release"))
	}
	// The rename is the commit point. The live path never goes missing.
	if err = ctx.Err(); err != nil {
		return beforeChange(err)
	}
	if err = os.Rename(stage.Name(), binary); err != nil {
		return err
	}
	if err = dir.Sync(); err != nil {
		return progress.Failure("CLI replaced but directory sync failed. Inspect the installed path and the recovery copy")
	}
	// The staged probe established the version. Confirm the active path
	// points at those exact bytes, without executing a possibly different file.
	active, err := os.Lstat(binary)
	if err != nil || !trustedExecutable(active) || !os.SameFile(fi, active) {
		return progress.Failure("Could not confirm the active CLI after replacement. Check the installed file and the recovery copy")
	}
	if digest, err := fileDigest(binary); err != nil || digest != c.After {
		return progress.Failure("Could not confirm the installed CLI checksum. Preserve the recovery copy and check the host")
	}
	return nil
}
