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
	if !m.Installed {
		return Change{}, errors.New("no installed maintenance timer identified. Check status and any incomplete evidence")
	}
	if !m.TimerKnown || !m.NextRunKnown || (m.TimerFileState != "enabled" && m.TimerFileState != "disabled") ||
		(m.TimerState != "active" && m.TimerState != "inactive") || m.TimerState == "inactive" && m.NextRun != "" ||
		m.ServiceState == "" || m.ServiceState == "absent" {
		return Change{}, errors.New("cannot establish maintenance timer and service state. Review systemd and the next scheduled run")
	}
	for _, issue := range s.Issues {
		if strings.HasPrefix(issue, "maintenance.") && issue != "maintenance.journal-unreadable" {
			return Change{}, errors.New("incomplete maintenance identity. Review status and preserve the installation")
		}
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
	job := string(owner) + " " + discovery.TimerName
	i := plan.Impact{
		Changes: []string{}, Restarts: []string{}, Downtime: "none from pausing the timer",
		Preserves:    []string{"the service, its result, updater files and journals", "workloads, images, volumes and other schedulers"},
		Verification: []string{"confirm " + job + " is inactive, disabled at boot and has no next run"},
		Recovery:     "Check status and resolve outstanding recovery before resuming. A missed run may start immediately. ",
	}
	if m.Disabled() {
		i.Preserves = append(i.Preserves, job+" is already disabled. Apply only verifies it")
	} else {
		i.Changes = append(i.Changes, "Stop and disable only "+job+" (now "+m.TimerState+", "+m.TimerFileState+" at boot)")
	}
	// Include every exception, even when the timer is already off.
	warnings := len(i.Preserves)
	if m.ServiceRunning() {
		i.Preserves = append(i.Preserves, "The service is "+m.ServiceState+". An in-flight update can still change workloads")
	}
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		i.Preserves = append(i.Preserves, "Last service failure retained. Review its journal")
	}
	if len(m.Pending) > 0 {
		i.Preserves = append(i.Preserves, "Pending recovery remains for "+strings.Join(m.Pending, ", "))
	}
	if slices.Contains(s.Issues, "maintenance.journal-unreadable") {
		i.Preserves = append(i.Preserves, "Maintenance journal unreadable. Recovery status remains unknown")
	}
	if owner == legacyJob {
		i.Recovery += "Only the legacy owner should resume the timer after separate approval."
	} else {
		i.Recovery += "Review a separate maintenance enable plan."
	}
	if m.Disabled() {
		review := []string{"No next run. The timer stays off at boot."}
		review = append(review, i.Preserves[warnings:]...)
		if owner == legacyJob {
			review = append(review, "Only the legacy owner should resume this timer.")
		}
		if len(i.Preserves) > warnings {
			review = append(review, "Resolve outstanding recovery first. A missed run may start immediately when you resume.")
		}
		return i.WithResult(review...)
	}
	review := []string{i.Changes[0], "The service keeps running if active. No other schedules change."}
	review = append(review, i.Preserves[warnings:]...)
	if owner == legacyJob {
		review = append(review, "Only the legacy owner should resume this timer.")
	}
	return i.WithReview(append(review, "A missed run may start immediately when you resume.")...)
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
