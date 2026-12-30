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

func command(ctx context.Context, stdin []byte, exe string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + journalDir, "LC_ALL=C", "SYSTEMD_COLORS=0"}
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Cancel = func() error { return cmd.Process.Signal(termSignal) }
	cmd.WaitDelay = 30 * time.Second
	if exe == "python3" {
		isolateUpdater(cmd)
	}
	b, err := cmd.Output()
	// Never forward raw child diagnostics, Docker inspect output or environment.
	if err != nil {
		return "", progress.Failure(exe + " maintenance command failed. Review local configuration and pending journals")
	}
	return strings.TrimSpace(string(b)), nil
}

func units() map[string][]byte {
	svc := bytes.Replace(lf(service), []byte("/usr/bin/python3 "), []byte("/usr/bin/python3 -I -B "), 1)
	return map[string][]byte{"service": svc, "timer": lf(timer)}
}

func Plan(ctx context.Context, s discovery.Snapshot, target string) (Change, error) {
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
		return Change{}, errors.New("maintenance needs /usr/bin/python3 version 3.10 or newer")
	}
	var cfg []byte
	if target == "install" {
		for _, p := range []string{scriptPath, configPath, journalDir, "/etc/systemd/system/timers.target.wants/stacksmith-maintenance.timer"} {
			if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				return Change{}, errors.New("existing maintenance files or journal detected; preserve the installation")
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
			return Change{}, errors.New("expected a protected legacy or Core installation")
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
	return prepare(s, target, cfg, func(imageID string) (string, error) {
		return recovery.VerifyServerBackup(ctx, imageID)
	})
}

func install(ctx context.Context, c Change) error {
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
	current, err := Plan(ctx, s, c.Target)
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
		if err := install(ctx, current); err != nil {
			return err
		}
	}
	args := []string{"-I", "-B", "-"}
	if c.Target == "install" || c.Target == "enable" {
		args = append(args, "--check")
	}
	// Execute the embedded policy rather than arbitrary code from disk.
	// Both variants acquire the legacy flock and use its recovery journal.
	if _, err := command(ctx, invocation(c), "python3", args...); err != nil {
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
