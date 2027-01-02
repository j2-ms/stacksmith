package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
)

func backOr(err error) error {
	if err == nil {
		return back
	}
	return err
}

type backupStep struct {
	id, host string
	verified bool
}

// Offer only actions consistent with the observed timer. Private ownership
// and recovery checks run under the lock before a plan can be saved.
func (g *guide) scheduleTask() ([]string, error) {
	x, _, err := g.run(g.ctx, options{args: []string{"status"}})
	if err != nil {
		return nil, err
	}
	s, ok := x.(discovery.Snapshot)
	if !ok {
		return nil, errors.New("Cannot check this host's maintenance schedule.")
	}
	g.p.title(s.Host + g.p.sep() + "Scheduled maintenance")
	for _, warning := range maintenanceWarnings(s) {
		g.p.warn(warning)
	}
	g.p.maintenance(s, g.defaults)
	action, reason := maintenance.ScheduleChoice(s)
	if reason != "" {
		g.p.text(reason)
	}
	if action == "" || action == "install" {
		// This branch returns to the shell without an in-place decision.
		closing := g.p
		closing.guided = false
		closing.scheduleNext(s, action)
		return nil, back
	}
	verb := "pause"
	if action == "enable" {
		verb = "resume"
	}
	prompt := "Type " + verb + " to review. Enter keeps the schedule."
	for {
		choice, err := g.read(prompt)
		if err != nil || choice == "" {
			return nil, backOr(err)
		}
		if choice == verb {
			return []string{"maintenance", action}, nil
		}
		g.diag.warn("Choose " + verb + " to review or press Enter to keep the schedule.")
		prompt = ""
	}
}

func (p printer) scheduleAdvice(s discovery.Snapshot) {
	if !s.Maintenance.Installed {
		// Status already identifies missing coverage and pending work.
		// An unreadable timer is not evidence of an absent installation.
		if len(s.Maintenance.Pending) > 0 || slices.ContainsFunc(s.Issues, func(issue string) bool {
			return strings.HasPrefix(issue, "maintenance.") && strings.HasSuffix(issue, "-unreadable")
		}) {
			p.scheduleNext(s, "")
		}
		return
	}
	action, reason := maintenance.ScheduleChoice(s)
	if action == "" {
		if len(maintenance.UnreadableUpdaterFiles(s)) == 0 {
			p.text(reason) // Status already names each unreadable file.
		}
		p.scheduleNext(s, action)
		return
	}
	// A healthy timer needs no decision during status. A scheduled run
	// can still start during recovery, so keep the safe pause within reach.
	m := s.Maintenance
	if action == "disable" && (len(m.Pending) > 0 || m.ServiceState == "failed" ||
		m.ServiceResult != "" && m.ServiceResult != "success" || m.PortainerAutoUpdate ||
		slices.Contains(s.Issues, "maintenance.journal-unreadable")) {
		p.scheduleNext(s, action)
	}
}

func (p printer) scheduleNext(s discovery.Snapshot, action string) {
	files := maintenance.UnreadableUpdaterFiles(s)
	switch {
	case action == "disable":
		p.next("Preview pausing the timer only", "sudo", installedCLI, "maintenance", "disable", "--plan")
	case action == "enable":
		p.next("Preview resuming the schedule", "sudo", installedCLI, "maintenance", "enable", "--plan")
	case action == "install":
		p.next("Preview installing the updater with scheduling off", "sudo", installedCLI, "maintenance", "install", "--plan")
	case os.Geteuid() != 0 && (!s.Docker || len(files) > 0 || slices.Contains(s.Issues, "maintenance.journal-unreadable")):
		p.next("Recheck with administrator access", "sudo", installedCLI, "status")
	case len(files) > 0:
		p.text("Check ownership, permissions and symbolic links")
		for _, path := range files {
			p.raw(path)
		}
	}
}

// Only a missing or expired, otherwise trustworthy backup reaches this
// flow. An uncertain verification never offers to replace the evidence.
func (g *guide) backupForUpgrade(o options, cause error) error {
	g.p.title("Service upgrade paused")
	g.p.text(explanation(cause.Error()))
	g.p.text("After backup verification, review the upgrade separately.")
	var view bytes.Buffer
	p := g.p
	p.out = &view
	p.title("Type backup to review an encrypted backup. Enter stops here.")
	for {
		s, err := g.readDecision(&view)
		if err != nil {
			return err
		}
		if s == "" {
			g.p.text("No upgrade or backup started.")
			return nil
		}
		if s == "backup" {
			break
		}
		g.diag.warn("Type backup or press Enter to stop.")
	}
	g.backup = &backupStep{}
	if err := g.task([]string{"backup", "portainer"}); err != nil || !g.backup.verified {
		return err
	}
	return g.perform(o)
}

func displayUpgradeFailure(o options, r control.Receipt, err error, diag printer, out io.Writer) int {
	if o.asJSON {
		_ = json.NewEncoder(out).Encode(map[string]any{
			"schemaVersion": 1, "error": map[string]string{"code": "operation.failed", "message": err.Error()},
			"components": r.Components,
		})
	} else {
		diag.applyFailure(o, r, err)
	}
	return 1
}

func (g *guide) chooseBaseline() ([]string, error) {
	x, _, err := g.run(g.ctx, options{args: []string{"status"}})
	if err != nil {
		return nil, err
	}
	s, ok := x.(discovery.Snapshot)
	if !ok {
		return nil, errors.New("Cannot read the local inventory.")
	}
	g.p.title(s.Host + g.p.sep() + "Record the current setup")
	if !s.Docker {
		const incomplete = "Docker inventory incomplete. The number of containers is unknown."
		if os.Geteuid() == 0 {
			g.p.warn(incomplete)
			g.diag.warn("Check Docker access on " + s.Host + " before recording a baseline. No plan saved.")
			return nil, applyFailed
		}
		yes, err := g.confirmReturn([]string{incomplete, "Nothing is recorded until you approve."},
			"Check again with sudo and review all components on "+s.Host+"?")
		if err != nil || !yes {
			return nil, backOr(err)
		}
		return []string{"plan", "adopt", "all"}, nil
	}
	detected, unchecked := adopt.Candidates(s)
	if unchecked {
		g.p.warn("Maintenance checks are incomplete. Check the timer and private settings.")
		g.p.raw(sudoCLI + "status")
		if s.Maintenance.Installed {
			g.p.text("Once verified, review maintenance separately")
			g.p.shell("stacksmith adopt --component maintenance --plan")
		}
	}
	if len(detected) == 0 {
		g.p.text("No components ready to record. No plan saved.")
		if unchecked {
			return nil, applyFailed
		}
		g.p.text("If you expected containers, check this host")
		g.p.shell("stacksmith discover")
		return nil, back
	}
	if len(detected) == 1 && !unchecked {
		// Keep the original all-components check. A saved baseline for
		// something no longer present must still block a changed inventory.
		g.p.text("Found only " + detected[0] + ". Checking all saved baselines.")
		return []string{"plan", "adopt", "all"}, nil
	}
	g.p.text("Found" + g.p.sep() + strings.Join(detected, ", "))
	g.p.text("Choose what to save for comparison. Existing baselines cannot be overwritten.")
	label, initial := "Component", "all"
	if unchecked {
		label, initial = "Component. Enter cancels.", ""
	}
	target, err := g.ask(question{label, initial, func(s string) error {
		if s == initial || slices.Contains(detected, s) {
			return nil
		}
		return errors.New("Choose a listed component.")
	}})
	if err != nil || target == "" {
		return nil, backOr(err)
	}
	return []string{"plan", "adopt", target}, nil
}
