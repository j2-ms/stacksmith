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
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

func CheckRemoval(ctx context.Context) (Removal, RemovalChecks) {
	r, checks, unlock := inspectRemoval(ctx)
	defer unlock()
	return r, checks
}

// The independent Python updater uses this flock. Never create a maintenance
// directory or lock file on a machine without it.
func lockForRemoval() (func(), error) {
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

// Run slow service checks first. Maintenance may have created its first
// lock in the meantime. Apply holds that lock through the final unlink.
func inspectRemoval(ctx context.Context) (Removal, RemovalChecks, func()) {
	checks := dependencies(ctx)
	unlock, err := lockForRemoval()
	if err != nil {
		checks.ServicesBlocked = true
		checks.Unavailable = append(checks.Unavailable, "maintenance lock busy or unavailable. Check the updater before removal")
		unlock = func() {}
	} else {
		pending, unreadable := discovery.MaintenanceJournals()
		checks.ServicesBlocked = checks.ServicesBlocked || len(pending)+len(unreadable) > 0
		for _, name := range pending {
			checks.Blockers = append(checks.Blockers, "pending "+name+" maintenance journal. Resolve recovery before removal")
		}
		for _, name := range unreadable {
			checks.Unavailable = append(checks.Unavailable, "unreadable "+name+" maintenance journal. Check recovery before removal")
		}
	}
	id, err := InstalledIdentity()
	if err != nil {
		checks.ServicesBlocked = true
		checks.Unavailable = append(checks.Unavailable, strings.TrimSuffix(ErrInstallation.Error(), "."))
	}
	return Removal(id), checks, unlock
}

func dependencies(ctx context.Context) RemovalChecks {
	checks := RemovalChecks{Blockers: []string{}, Unavailable: []string{}}
	jobs := CheckJobs(true, false)
	checks.ServicesBlocked = len(jobs.Unavailable) > 0
	checks.Blockers = append(checks.Blockers, jobs.Blockers...)
	checks.Unavailable = append(checks.Unavailable, jobs.Unavailable...)
	// A stopped service may still be activated tomorrow. Also check the unit
	// files on disk when the system manager is offline or needs a reload.
	if _, err := os.Lstat("/run/stacksmith/docker.sock"); err == nil {
		checks.Blockers = append(checks.Blockers, "filter socket present. Hand off Traefik discovery before CLI removal")
	} else if !errors.Is(err, os.ErrNotExist) {
		checks.Unavailable = append(checks.Unavailable, "cannot check the filter socket. Check Traefik discovery before removal")
	}
	init, err := os.ReadFile("/proc/1/comm")
	if err != nil {
		checks.Unavailable = append(checks.Unavailable, "cannot establish the service manager. Check CLI dependencies before removal")
	}
	_, err = os.Stat("/run/systemd/system")
	running := !errors.Is(err, os.ErrNotExist) || strings.TrimSpace(string(init)) == "systemd"
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, unit := range []string{"stacksmith-filter.socket", "stacksmith-filter.service", "stacksmith-observer.timer", "stacksmith-observer.service"} {
		present, unknown := false, false
		for _, dir := range []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"} {
			if _, err := os.Lstat(filepath.Join(dir, unit)); err == nil {
				present = true
				break
			} else if !errors.Is(err, os.ErrNotExist) {
				unknown = true
			}
		}
		if running && !present {
			exists, known := unitStatus(ctx, unit)
			present, unknown = exists, unknown || !known
		}
		if present {
			checks.Blockers = append(checks.Blockers, fmt.Sprintf("%s present. Hand off its consumers and retire the unit separately", unit))
		} else if unknown {
			checks.Unavailable = append(checks.Unavailable, "cannot confirm absence of "+unit+". Check the unit files and service manager")
		}
	}
	return checks
}

func unitStatus(ctx context.Context, unit string) (present, known bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "--no-pager", "--property=LoadState,ActiveState,UnitFileState", unit)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "SYSTEMD_COLORS=0"}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	return parseUnit(out)
}

func parseUnit(out []byte) (present, known bool) {
	var missing, inactive bool
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch line {
		case "LoadState=loaded", "LoadState=masked", "ActiveState=active", "ActiveState=activating", "ActiveState=reloading", "UnitFileState=enabled", "UnitFileState=static", "UnitFileState=disabled":
			return true, true
		case "LoadState=not-found":
			missing = true
		case "ActiveState=inactive":
			inactive = true
		case "UnitFileState=":
		default:
			return false, false
		}
	}
	return false, missing && inactive
}

func (r Removal) Apply(ctx context.Context) error {
	dir, err := os.Open(filepath.Dir(binary))
	if err != nil {
		return beforeChange(err)
	}
	defer dir.Close()
	fresh, checks, unlock := inspectRemoval(ctx)
	defer unlock()
	if !checks.Clear() {
		return beforeChange(checks.Err())
	}
	if fresh != r {
		return beforeChange(progress.Failure("Installed CLI changed. Review the active installation"))
	}
	if err = ctx.Err(); err != nil {
		return beforeChange(err)
	}
	// One unlink, under both operation locks. Never follow a symlink, glob
	// for related names or remove any retained user or service state.
	if err = syscall.Unlink(binary); err != nil {
		return err
	}
	if err = dir.Sync(); err != nil {
		return progress.Failure("CLI unlinked but directory sync failed. Check the installed path")
	}
	if _, err = os.Lstat(binary); !errors.Is(err, os.ErrNotExist) {
		return progress.Failure("Cannot confirm CLI removal. Check the installed path")
	}
	return nil
}
