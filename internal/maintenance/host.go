package maintenance

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

var ErrPython = errors.New("maintenance needs /usr/bin/python3 version 3.10 or newer")

var ErrUpdaterFiles = errors.New("expected a protected legacy or Core installation")

func checkedFile(path string) error {
	if err := state.CheckPath(filepath.Dir(path), false); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0022 != 0 || !rootOwned(fi) {
		return errors.New("expected a root-owned file without group or world write permissions")
	}
	return nil
}

// The original installation uses mode 0644 for its nonsecret configuration
// and units. Accept protected regular files, never links or writable inputs.
func readProtected(path string, limit int64) ([]byte, error) {
	if err := checkedFile(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("maintenance file unavailable or too large")
	}
	return b, nil
}

func composeTrust(cfg []byte) error {
	parsed, valid := parseConfig(cfg)
	if !valid {
		return errors.New("unsupported maintenance configuration")
	}
	if c := parsed.Core; c != nil {
		if state.CheckPath(c.Directory, false) != nil || len(c.Files) == 0 {
			return errors.New("review the core Compose project directory ownership first")
		}
		for _, path := range c.Files {
			if !filepath.IsAbs(path) || filepath.Clean(path) != path || checkedFile(path) != nil {
				return errors.New("review the core Compose file ownership first")
			}
		}
		if err := state.CheckPath(c.Directory+"/.env", true); err != nil {
			return errors.New("expected a root-only core environment file")
		}
	}
	return nil
}

type commandOutput struct{ buf bytes.Buffer }

func (out *commandOutput) Write(b []byte) (int, error) {
	if out.buf.Len()+len(b) > 8<<20 {
		return 0, errors.New("maintenance command output too large")
	}
	return out.buf.Write(b)
}

func command(ctx context.Context, stdin []byte, exe string, args ...string) (string, error) {
	output, err := execute(ctx, stdin, exe, args...)
	if err != nil {
		return "", err
	}
	return output, nil
}

// Only the typed updater result reader may consume partial stdout.
func execute(ctx context.Context, stdin []byte, exe string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + journalDir, "LC_ALL=C", "SYSTEMD_COLORS=0"}
	if exe == "docker" {
		cmd.Env = append(cmd.Env, "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_CONFIG=/etc/stacksmith/docker")
	}
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Cancel = func() error { return cmd.Process.Signal(termSignal) }
	cmd.WaitDelay = 30 * time.Second
	if exe == "python3" {
		isolateUpdater(cmd)
		if lock, ok := ctx.Value(guardKey{}).(*os.File); ok {
			cmd.ExtraFiles = []*os.File{lock}
		}
	}
	var output commandOutput
	cmd.Stdout = &output
	// Never forward raw child diagnostics, Docker inspect output or environment.
	if err := cmd.Run(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exe == "python3" && exit.ExitCode() == backupExpiredExit {
			return output.buf.String(), progress.Failure("The Portainer backup expired before replacement. Check the maintenance journal and review a new backup")
		}
		return output.buf.String(), progress.Failure(exe + " maintenance command failed. Review local configuration and pending journals")
	}
	return strings.TrimSpace(output.buf.String()), nil
}

func units() map[string][]byte {
	svc := bytes.Replace(lf(service), []byte("/usr/bin/python3 "), []byte("/usr/bin/python3 -I -B "), 1)
	return map[string][]byte{"service": svc, "timer": lf(timer)}
}

func Plan(ctx context.Context, s discovery.Snapshot, target string) (Change, error) {
	return planChange(ctx, s, target, backupPhase(ctx))
}

func planChange(ctx context.Context, s discovery.Snapshot, target string, phase recovery.BackupCheck) (Change, error) {
	if err := ctx.Err(); err != nil {
		return Change{}, err
	}
	if s.OS != "linux" || os.Geteuid() != 0 {
		return Change{}, errors.New("maintenance planning requires root on the target Linux host")
	}
	if target == "disable" {
		return planDisable(ctx, s)
	}
	if _, err := command(ctx, nil, "python3", "-I", "-B", "-c", "import sys; sys.exit(sys.version_info < (3, 10))"); err != nil {
		return Change{}, ErrPython
	}
	var cfg []byte
	var history string
	if target == "install" {
		for _, p := range []string{scriptPath, configPath, "/etc/systemd/system/timers.target.wants/stacksmith-maintenance.timer"} {
			if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				return Change{}, errors.New("Maintenance files already exist. Check this host with stacksmith status before changing the installation.")
			}
		}
		if _, err := os.Lstat(journalDir); !errors.Is(err, os.ErrNotExist) {
			history = oneTimeHistory(s.Maintenance.History)
			if history == "" || checkJournal(s) != nil {
				return Change{}, errors.New("Existing maintenance records need review. Preserve the installation and verify who owns its history.")
			}
		}
		if err := verifyUnits(ctx, absent, nil); err != nil {
			return Change{}, err
		}
		data, err := state.Read(statusPath)
		if err != nil {
			return Change{}, errors.New("set a root-only /etc/stacksmith/status-url for the trusted Portainer server")
		}
		cfg, err = newConfig(s, data)
		if err != nil {
			return Change{}, err
		}
	} else {
		if checkedFile(configPath) != nil || checkedFile(scriptPath) != nil {
			return Change{}, ErrUpdaterFiles
		}
		if target == "enable" {
			if err := verifyUnits(ctx, coreJob, nil); err != nil {
				return Change{}, err
			}
		}
		if _, err := os.Lstat(journalDir); !errors.Is(err, os.ErrNotExist) {
			if state.CheckPath(journalDir, false) != nil {
				return Change{}, errors.New("unsafe maintenance journal directory")
			}
			if _, err := os.Lstat(journalDir + "/lock"); !errors.Is(err, os.ErrNotExist) && checkedFile(journalDir+"/lock") != nil {
				return Change{}, errors.New("unsafe maintenance lock file")
			}
		}
		var err error
		cfg, err = readProtected(configPath, 65536)
		if err != nil {
			return Change{}, errors.New("maintenance configuration is unavailable")
		}
	}
	if err := composeTrust(cfg); err != nil {
		return Change{}, err
	}
	c, err := prepare(s, target, cfg, func(imageID string) (recovery.VerifiedBackup, error) {
		return phase.VerifyServerBackup(ctx, imageID)
	})
	if history != "" && err == nil {
		c.History = history
		c.Impact.Preserves = append(c.Impact.Preserves, "Keep the completed one-time service upgrade records under the scheduler's lock.")
	}
	return c, err
}

func install(ctx context.Context, c Change, history []string) error {
	if c.History != "" {
		lock, err := openMaintenanceLock(false)
		if err != nil {
			return err
		}
		defer lock.Close()
		// Once handed over to a scheduler, these records can never again
		// qualify as history from a standalone upgrade alone.
		pending, unreadable := discovery.MaintenanceJournals()
		if len(pending)+len(unreadable) != 0 || oneTimeHistory(history) != c.History || state.WriteNew(journalDir+"/scheduler", []byte("Core installation started\n")) != nil {
			return progress.Failure("Check retained maintenance records before installing the scheduler")
		}
	} else if _, err := os.Lstat(journalDir); !errors.Is(err, os.ErrNotExist) {
		return progress.Failure("Review the new maintenance records before installing the scheduler")
	}
	dir := filepath.Dir(scriptPath)
	if err := state.CheckPath(filepath.Dir(dir), false); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := state.CheckPath(dir, false); err != nil {
		return err
	}
	// Never overwrite, including after a partial install. Publish timer last.
	files := []struct {
		path string
		data []byte
	}{
		{configPath, c.config}, {scriptPath, script(c.WithAgent, "", "")},
		{unitPath + "service", units()["service"]}, {unitPath + "timer", units()["timer"]},
	}
	for _, file := range files {
		if err := state.WriteNew(file.path, file.data); err != nil {
			return progress.Failure("Installation interrupted. Inspect retained files. No overwrite attempted")
		}
	}
	if _, err := command(ctx, nil, "systemd-analyze", "verify", unitPath+"service", unitPath+"timer"); err != nil {
		return err
	}
	if _, err := command(ctx, nil, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	return verifyUnits(ctx, coreJob, nil)
}

func Apply(ctx context.Context, c Change) error {
	collect := discovery.Collect
	if c.Target == "disable" {
		collect = discovery.CollectMaintenance
	}
	s, err := collect(ctx)
	if err != nil {
		return err
	}
	current, err := planChange(ctx, s, c.Target, recovery.BeforeUpdater)
	if err != nil {
		return err
	}
	if plan.Digest(current) != plan.Digest(c) {
		return errors.New("maintenance inputs changed; create a new plan")
	}
	if c.Target == "disable" {
		return disableTimer(ctx, current, s.Maintenance)
	}
	if c.Target == "install" {
		if err := install(ctx, current, s.Maintenance.History); err != nil {
			return err
		}
	}
	args := []string{"-I", "-B", "-"}
	if c.Target == "install" || c.Target == "enable" {
		args = append(args, "--check")
	}
	// Execute the embedded policy rather than arbitrary code from disk.
	// Both variants acquire the legacy flock and use its recovery journal.
	phase := updaterPhase(c.Target)
	progress.Report(ctx, phase)
	done := progress.Wait(ctx, phase)
	output, err := execute(ctx, invocation(current), "python3", args...)
	done()
	if len(current.Services) > 0 {
		err = current.report(ctx, output, err)
	}
	if err != nil {
		return err
	}
	if c.Target == "enable" {
		if err := verifyUnits(ctx, coreJob, nil); err != nil {
			return err
		}
		if _, err := command(ctx, nil, "systemctl", "enable", "--now", "stacksmith-maintenance.timer"); err != nil {
			return err
		}
		for _, check := range []string{"is-active", "is-enabled"} {
			if _, err := command(ctx, nil, "systemctl", check, "stacksmith-maintenance.timer"); err != nil {
				return err
			}
		}
	}
	return nil
}

func updaterPhase(target string) string {
	switch target {
	case "install", "enable":
		return "Checking the installed updater"
	case "update-server":
		return "Running the Portainer Server updater and checking the result"
	case "update":
		return "Running service maintenance and checking the results"
	default:
		return "Updating the Portainer Agent and checking its health"
	}
}
