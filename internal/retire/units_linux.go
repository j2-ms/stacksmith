package retire

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/j2-ms/stacksmith/contrib/observer"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

func systemdPresent() (bool, error) {
	data, err := os.ReadFile("/proc/1/comm")
	if err != nil {
		return false, errUnit
	}
	return !absent("/run/systemd/system") || strings.TrimSpace(string(data)) == "systemd", nil
}

func unitMissing(ctx context.Context, name string, live bool) bool {
	for _, dir := range []string{unitDir, "/run/systemd/system/", "/usr/local/lib/systemd/system/", "/usr/lib/systemd/system/", "/lib/systemd/system/"} {
		if !absent(dir+name) || !absent(dir+name+".d") {
			return false
		}
	}
	if !live {
		return true
	}
	out, err := run(ctx, "systemctl", "show", "--no-pager", "--all", "--property=LoadState,ActiveState", name)
	return err == nil && (out == "LoadState=not-found\nActiveState=inactive" || out == "ActiveState=inactive\nLoadState=not-found")
}

func linkMatches(name string, enabled bool) bool {
	link := bootLink(name)
	if !absent("/run" + strings.TrimPrefix(link, "/etc")) {
		return false
	}
	if !enabled {
		return absent(link)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Sys().(*syscall.Stat_t).Uid != 0 || state.CheckPath(filepath.Dir(link), false) != nil {
		return false
	}
	to, err := os.Readlink(link)
	return err == nil && (to == unitDir+name || to == "../"+name)
}

func readUnit(ctx context.Context, trigger string) (unit, error) {
	u := unit{Name: trigger}
	for _, name := range []string{trigger, partner(trigger)} {
		path := unitDir + name
		f, err := identify(ctx, path, "unit", false)
		if err != nil || !absent(path+".d") {
			return unit{}, errUnit
		}
		if trigger == observerTimer {
			data, err := os.ReadFile(path)
			if err != nil || !observer.Matches(name, data) {
				return unit{}, errUnit
			}
		}
		out, err := run(ctx, "systemctl", "show", "--all", "--no-pager", "--property="+serviceProps, name)
		if err != nil {
			return unit{}, errUnit
		}
		active, enabled, err := parseUnit(out, name, trigger)
		if err != nil {
			return unit{}, err
		}
		if name == trigger {
			u.Enabled, u.Active = enabled, active
			if !linkMatches(name, enabled) {
				return unit{}, errUnit
			}
		}
		u.Files = append(u.Files, f)
	}
	if trigger == timer {
		for _, path := range []string{"/usr/local/libexec/stacksmith-maintenance.py", "/etc/stacksmith-maintenance.json"} {
			f, err := identify(ctx, path, scheduler, false)
			if err != nil {
				return unit{}, err
			}
			u.Files = append(u.Files, f)
		}
		if !absent(state.Home + "/retired-maintenance.json") {
			return unit{}, errFiles
		}
	}
	return u, nil
}

func inspectUnits(ctx context.Context, e Evidence, s discovery.Snapshot) (services, error) {
	var found services
	live, err := systemdPresent()
	if err != nil {
		return found, err
	}
	if s.Maintenance.ServiceRunning() || len(s.Maintenance.Pending) > 0 {
		return found, errors.New("Wait for active maintenance and resolve pending recovery before removing services.")
	}
	if pending, unknown := discovery.MaintenanceJournals(); len(pending)+len(unknown) > 0 {
		return found, errors.New("Preserve the pending or unreadable maintenance journal. Check recovery before removing services.")
	}
	for _, name := range []string{timer, observerTimer, socket} {
		if unitMissing(ctx, name, live) && unitMissing(ctx, partner(name), live) &&
			linkMatches(name, false) && (name != socket || absent("/run/stacksmith/docker.sock")) {
			if name == timer && (s.Maintenance.Installed || !absent("/etc/stacksmith-maintenance.json") || !absent("/usr/local/libexec/stacksmith-maintenance.py")) {
				return found, errUnit
			}
			continue
		}
		if !live {
			return found, errUnit
		}
		switch name {
		case timer:
			if !e.Scheduler {
				return found, errors.New("No completed Stacksmith installation for this scheduler. Have its owner retire it separately.")
			}
			if err := maintenance.CheckRetirement(ctx, s); err != nil {
				return found, err
			}
		case socket:
			if !e.Filter {
				return found, errors.New("Check who installed the filter. A reused or externally managed filter needs a separate handoff.")
			}
			if ok, err := base.CheckFilterInstallation(ctx); err != nil || !ok {
				return found, errUnit
			}
		}
		u, err := readUnit(ctx, name)
		if err != nil {
			return found, err
		}
		if name == socket {
			found.Filter = &u
		} else {
			found.Schedules = append(found.Schedules, u)
		}
	}
	return found, nil
}

func stopUnit(ctx context.Context, u unit, purge bool) error {
	current, err := readUnit(ctx, u.Name)
	if err != nil || plan.Digest(current) != plan.Digest(u) {
		return errDrift
	}
	// Disable exactly the inspected boot link. systemctl disable can
	// remove additional aliases and symlinks outside this installation.
	if u.Enabled {
		link := bootLink(u.Name)
		if !linkMatches(u.Name, true) || syscall.Unlink(link) != nil || syncRemoval(link) != nil {
			return errUnit
		}
	}
	for _, name := range []string{u.Name, partner(u.Name)} {
		if name == u.Name || u.Name == socket {
			if _, err := run(ctx, "systemctl", "stop", "--job-mode=fail", name); err != nil {
				return errUnit
			}
		}
		out, err := run(ctx, "systemctl", "show", "--no-pager", "--property=ActiveState,Job", "--all", name)
		if err != nil || out != "ActiveState=inactive\nJob=" && out != "Job=\nActiveState=inactive" {
			return errUnit
		}
	}
	if u.Name == timer && !purge {
		config := u.Files[len(u.Files)-1]
		data, err := state.Read(config.Path)
		if err != nil || !config.current(ctx) || state.WriteNew(state.Home+"/retired-maintenance.json", data) != nil {
			return errFiles
		}
	}
	for _, f := range u.Files {
		if err := f.remove(ctx); err != nil {
			return err
		}
	}
	if _, err := run(ctx, "systemctl", "daemon-reload"); err != nil || !unitMissing(ctx, u.Name, true) ||
		!unitMissing(ctx, partner(u.Name), true) || !linkMatches(u.Name, false) || u.Name == socket && !absent("/run/stacksmith/docker.sock") {
		return errUnit
	}
	return nil
}
