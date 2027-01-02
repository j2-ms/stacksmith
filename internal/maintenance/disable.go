package maintenance

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

// A rebuild can leave no running containers. Recognize the installed code
// and its units directly, without inferring ownership from the current role
// or running any part of the updater (even its preflight can create files).
func timerOwner(m discovery.Maintenance, data, implementation []byte) installation {
	cfg, valid := parseConfig(data)
	if !valid || !m.ConfigKnown || cfg.StatusURL != m.StatusURL || (cfg.Core != nil) != m.Core ||
		sum(implementation) != m.ScriptSHA256 {
		return absent
	}
	if bytes.Equal(implementation, lf(legacy)) {
		return legacyJob
	}
	if !bytes.Equal(implementation, script(true, "", "")) && (cfg.Core == nil || !bytes.Equal(implementation, script(false, "", ""))) {
		return absent
	}
	role := "agent"
	if cfg.Core != nil {
		role = "server"
	}
	expected, err := newConfig(discovery.Snapshot{Role: role}, []byte(m.StatusURL))
	if err != nil || !bytes.Equal(data, expected) {
		return absent
	}
	return coreJob
}

func planDisable(ctx context.Context, s discovery.Snapshot) (Change, error) {
	m := s.Maintenance
	if err := pauseState(s); err != nil {
		return Change{}, err
	}
	data, configErr := readProtected(configPath, 65536)
	implementation, scriptErr := readProtected(scriptPath, discovery.MaxProbeBytes)
	owner := timerOwner(m, data, implementation)
	if configErr != nil || scriptErr != nil || owner == absent ||
		owner == coreJob && (state.CheckPath(configPath, true) != nil || state.CheckPath(scriptPath, true) != nil) {
		return Change{}, errors.New("unrecognized or modified maintenance installation. Check the protected configuration and script with their owner")
	}
	if err := verifyUnits(ctx, owner, &m); err != nil {
		return Change{}, err
	}
	return Change{
		Target: "disable", ConfigDigest: sum(data), ScriptDigest: m.ScriptSHA256,
		Impact: disableImpact(s, owner),
	}, nil
}

func disableImpact(s discovery.Snapshot, owner installation) plan.Impact {
	m := s.Maintenance
	paused := m.Disabled()
	job := string(owner) + " " + discovery.TimerName
	i := plan.Impact{
		Changes: []string{}, Restarts: []string{}, Downtime: "none from pausing the timer",
		Preserves:    []string{"the service, its result, updater files and journals", "workloads, images, volumes and other schedulers"},
		Verification: []string{"confirm " + job + " is inactive, disabled at boot and has no next run"},
		Recovery:     "Check status and resolve outstanding recovery before resuming. A missed run may start immediately. ",
	}
	if paused {
		i.Preserves = append(i.Preserves, job+" is already disabled. Apply only verifies it")
	} else {
		i.Changes = append(i.Changes, "Stop and disable only "+job+" (now "+m.TimerState+", "+m.TimerFileState+" at boot)")
	}
	// Include every exception, even when the timer is already off. Keep the
	// original wording in the saved impact used for approval.
	var warnings []string
	if m.ServiceRunning() {
		serviceState := "The service is " + m.ServiceState + ". "
		i.Preserves = append(i.Preserves, serviceState+"An in-flight update can still change workloads")
		warnings = append(warnings, serviceState+"The update can still change workloads.")
	}
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		i.Preserves = append(i.Preserves, "Last service failure retained. Review its journal")
		warnings = append(warnings, "The last run failed. Review the service journal.")
	}
	if len(m.Pending) > 0 {
		services := strings.Join(m.Pending, ", ")
		i.Preserves = append(i.Preserves, "Pending recovery remains for "+services)
		warnings = append(warnings, "Recovery pending for "+services+". Keep the journal and rollback containers.")
	}
	if slices.Contains(s.Issues, "maintenance.journal-unreadable") {
		i.Preserves = append(i.Preserves, "Maintenance journal unreadable. Recovery status remains unknown")
		warnings = append(warnings, "Cannot read the maintenance journal. Recovery status remains unknown.")
	}
	if owner == legacyJob {
		i.Recovery += "Only the legacy owner should resume the timer after separate approval."
	} else {
		i.Recovery += "Review a separate maintenance enable plan."
	}
	review := []string{"No next run. The timer stays off at boot."}
	if !paused {
		ownerName := "Stacksmith timer"
		if owner == legacyJob {
			ownerName = "Legacy timer"
		}
		review = []string{ownerName + ": " + discovery.TimerName}
		switch {
		case !m.Enabled:
			review = append(review, "Stop the active timer. It is already disabled at boot.")
		case !m.Active:
			review = append(review, "Disable the timer at boot. It is already inactive.")
		default:
			review = append(review, "Stop the active timer. Disable it at boot.")
		}
		scope := "No other schedules change."
		if !m.ServiceRunning() {
			scope = "Any update in progress can finish. " + scope
		}
		review = append(review, scope)
	}
	review = append(review, warnings...)
	if owner == legacyJob {
		review = append(review, "Only the legacy owner should resume this timer.")
	}
	const missed = "Resuming can start a missed run immediately."
	if paused {
		if len(warnings) > 0 {
			review = append(review, "Resolve outstanding recovery first. "+missed)
		}
		return i.WithResultChecks(review, []string{"Verified the timer owner, systemd settings and boot link."})
	}
	return i.WithReviewChecks(append(review, missed), []string{
		"Recheck the systemd files and confirm no boot link or next run remains.",
	})
}

func disableArgs(m discovery.Maintenance) []string {
	if m.Disabled() {
		return nil
	}
	if !m.Enabled {
		return []string{"stop", "--job-mode=fail", discovery.TimerName}
	}
	return []string{"disable", "--now", "--job-mode=fail", discovery.TimerName}
}

func disableTimer(ctx context.Context, approved Change, m discovery.Maintenance) error {
	const unconfirmed = progress.Failure("Could not confirm timer shutdown. Check status, the boot link and recovery on this host before further action")
	if args := disableArgs(m); args != nil {
		progress.Report(ctx, "Pausing only "+discovery.TimerName)
		if _, err := command(ctx, nil, "systemctl", args...); err != nil {
			return unconfirmed
		}
	}
	progress.Report(ctx, "Verifying scheduling and boot state")
	after, err := discovery.CollectMaintenance(ctx)
	if err != nil || !after.Maintenance.Disabled() {
		return unconfirmed
	}
	// A running service may legitimately finish while the timer is stopped.
	// Recheck identity and effective units, without requiring service or
	// journal outcomes to stay frozen.
	checked, err := planDisable(ctx, after)
	if err != nil || approved.ConfigDigest != checked.ConfigDigest || approved.ScriptDigest != checked.ScriptDigest {
		return unconfirmed
	}
	return nil
}
