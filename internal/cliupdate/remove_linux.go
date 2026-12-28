package cliupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

func PlanRemoval(ctx context.Context) (Removal, error) {
	unlock, err := lockForRemoval(ctx)
	if err != nil {
		return Removal{}, err
	}
	defer unlock()
	return inspectRemoval()
}

// The independent Python updater uses this flock. Never create a maintenance
// directory or lock file on a machine without it.
func lockForRemoval(ctx context.Context) (func(), error) {
	// Do the potentially slow manager probes first. An updater may have
	// created its first lock and started work during these checks.
	if err := dependencies(ctx); err != nil {
		return nil, err
	}
	const dir = "/var/lib/stacksmith-maintenance"
	if err := state.CheckPath(dir, false); errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	} else if err != nil {
		return nil, err
	}
	const lock = dir + "/lock"
	if err := state.CheckPath(lock, true); errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	} else if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lock, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("maintenance lock busy or unavailable. Check the updater before removal")
	}
	return func() { f.Close() }, nil
}

func inspectRemoval() (Removal, error) {
	if err := discovery.CheckJournals(); err != nil {
		return Removal{}, err
	}
	digest, err := installed()
	if err != nil {
		return Removal{}, err
	}
	fi, err := os.Lstat(binary)
	if err != nil {
		return Removal{}, err
	}
	stat := fi.Sys().(*syscall.Stat_t)
	return Removal{digest, uint64(stat.Dev), stat.Ino, stat.Ctim.Nano()}, nil
}

func dependencies(ctx context.Context) error {
	// A stopped service may still be activated tomorrow. Also check the unit
	// files on disk when the system manager is offline or needs a reload.
	if _, err := os.Lstat("/run/stacksmith/docker.sock"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("filter socket present or unreadable. Hand off Traefik discovery before CLI removal")
	}
	init, err := os.ReadFile("/proc/1/comm")
	if err != nil {
		return errors.New("cannot establish the service manager. Check CLI dependencies before removal")
	}
	_, err = os.Stat("/run/systemd/system")
	running := !errors.Is(err, os.ErrNotExist) || strings.TrimSpace(string(init)) == "systemd"
	for _, unit := range []string{"stacksmith-filter.socket", "stacksmith-filter.service", "stacksmith-observer.timer", "stacksmith-observer.service"} {
		blocked := fmt.Errorf("%s may need this CLI. Hand off its consumers and retire the unit separately", unit)
		for _, dir := range []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"} {
			if _, err := os.Lstat(filepath.Join(dir, unit)); !errors.Is(err, os.ErrNotExist) {
				return blocked
			}
		}
		if running && !unitAbsent(ctx, unit) {
			return blocked
		}
	}
	return ctx.Err()
}

func unitAbsent(ctx context.Context, unit string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "--no-pager", "--property=LoadState,ActiveState,UnitFileState", unit)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "SYSTEMD_COLORS=0"}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	var missing, inactive bool
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch line {
		case "LoadState=not-found":
			missing = true
		case "ActiveState=inactive":
			inactive = true
		case "UnitFileState=":
		default:
			return false
		}
	}
	return missing && inactive
}

func (r Removal) Apply(ctx context.Context) error {
	unlock, err := lockForRemoval(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	dir, err := os.Open(filepath.Dir(binary))
	if err != nil {
		return err
	}
	defer dir.Close()
	fresh, err := inspectRemoval()
	if err != nil {
		return err
	}
	if fresh != r {
		return errors.New("installed CLI changed. Review a fresh removal plan")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// One unlink, under both operation locks. Never follow a symlink, glob
	// for related names or remove any retained user or service state.
	if err = syscall.Unlink(binary); err != nil {
		return err
	}
	if err = dir.Sync(); err != nil {
		return errors.New("CLI unlinked but directory sync failed. Check the installed path and operation journal")
	}
	if _, err = os.Lstat(binary); !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot confirm CLI removal. Check the installed path and operation journal")
	}
	return nil
}
