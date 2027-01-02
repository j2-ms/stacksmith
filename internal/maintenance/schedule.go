package maintenance

import (
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

// ErrNoTimer means the inspection did not identify an installed timer.
// A partial inspection cannot rule one out.
var ErrNoTimer = errors.New("No installed maintenance timer identified. Check status and any incomplete evidence.")

// LegacyTimer identifies a known legacy script for read-only guidance.
// Planning verifies the script, settings and units independently.
func LegacyTimer(m discovery.Maintenance) bool {
	return m.ScriptSHA256 == sum(lf(legacy))
}

// A failed timer is different from an active timer whose service failed.
// The latter may still schedule work, even while recovery is pending.
// Share the gate with the direct pause planner. It separately verifies
// the bytes, effective units and boot link with administrator access.
func pauseState(s discovery.Snapshot) error {
	m := s.Maintenance
	switch {
	case !m.Installed:
		return ErrNoTimer
	case m.TimerFileState == "enabled-runtime":
		return errors.New("The timer is enabled only until reboot. Ask the owner to check its runtime link and schedule in systemd.")
	case m.TimerState == "failed":
		return errors.New("The timer failed. Check the timer journal and boot setting with the owner before changing the schedule.")
	case m.ScriptSHA256 != "" && !LegacyTimer(m) && m.ScriptSHA256 != sum(script(true, "", "")) && m.ScriptSHA256 != sum(script(false, "", "")):
		return errors.New("The updater script is unrecognized. Check ownership with the administrator before changing the schedule.")
	case !m.TimerKnown || !m.NextRunKnown || m.TimerFileState != "enabled" && m.TimerFileState != "disabled" ||
		m.TimerState != "active" && m.TimerState != "inactive" || m.TimerState == "inactive" && m.NextRun != "" ||
		m.ServiceState == "" || m.ServiceState == "absent":
		return errors.New("Cannot confirm the timer, service and next run. Check systemd on this host before changing the schedule.")
	}
	for _, issue := range s.Issues {
		if strings.HasPrefix(issue, "maintenance.") && issue != "maintenance.journal-unreadable" {
			return errors.New("Cannot verify this installation. Check maintenance in status before changing the schedule.")
		}
	}
	return nil
}

// UnreadableUpdaterFiles names only the paths that discovery could not
// read safely. Never infer that these files are missing.
func UnreadableUpdaterFiles(s discovery.Snapshot) []string {
	var files []string
	if slices.Contains(s.Issues, "maintenance.config-unreadable") {
		files = append(files, configPath)
	}
	if slices.Contains(s.Issues, "maintenance.script-unreadable") {
		files = append(files, scriptPath)
	}
	return files
}

// ScheduleChoice is guidance, never permission. The menu and status use
// the same snapshot. Neither starts another privileged inspection.
func ScheduleChoice(s discovery.Snapshot) (action, reason string) {
	m := s.Maintenance
	if m.TimerKnown && m.NextRunKnown && m.TimerState == "absent" && m.ServiceState == "absent" && !m.Installed {
		switch {
		case s.MaintenanceBlocker() != nil:
			return "", "Check recovery and the private maintenance records with the administrator before installing anything."
		case len(m.History) > 0 || m.ServiceResult != "" && m.ServiceResult != "success":
			return "", "Review earlier maintenance with its owner before installing an updater."
		case !s.Docker || !slices.Contains([]string{"server", "agent", "combined"}, s.Role):
			return "", "No timer found. Check Docker access and the Server or Agent on this host before installing an updater."
		}
		return "install", "No timer found. A one-time service upgrade does not need a schedule."
	}
	if len(UnreadableUpdaterFiles(s)) > 0 {
		return "", "Cannot read the private updater files safely."
	}
	if !m.Installed {
		return "", "Cannot confirm the schedule. Check systemd and the private updater files on this host."
	}
	if err := pauseState(s); err != nil {
		return "", err.Error()
	}
	switch {
	case !m.Disabled():
		return "disable", "Pausing affects only this timer. Stacksmith checks its owner first."
	case slices.Contains(s.Issues, "maintenance.journal-unreadable"):
		return "", "Wait for the administrator to confirm recovery before resuming."
	case m.ServiceRunning() || m.ServiceState == "failed" || len(m.Pending) > 0 || m.ServiceResult != "" && m.ServiceResult != "success" ||
		slices.ContainsFunc(s.Containers, func(c discovery.Container) bool { return c.Name == "portainer_agent__stacksmith_previous" }):
		return "", "Check active work and recovery with the owner before resuming."
	case LegacyTimer(m):
		return "", "Only the legacy owner can resume this schedule."
	case m.PortainerAutoUpdate:
		return "", "Stacksmith cannot resume automatic Server updates. Review this schedule with the owner."
	case !s.Docker || !slices.Contains([]string{"server", "agent", "combined"}, s.Role):
		return "", "Have an administrator check Docker and the installed Server or Agent before resuming."
	case m.ScriptSHA256 != "" && m.ScriptSHA256 != sum(script(s.Role != "server", "", "")):
		return "", "Check the updater and the current Server or Agent role with the owner before resuming."
	}
	return "enable", "Stacksmith checks the timer, private settings and recovery before resuming. A missed run may start immediately."
}
