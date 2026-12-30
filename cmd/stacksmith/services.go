package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
)

func (g *guide) serviceTask() ([]string, error) {
	g.p.title("Upgrade services on this host")
	g.p.text("Check the managed Server, Agent and router for updates. Apps, other hosts and schedules stay as they are.")
	g.p.text("Before replacing Portainer Server, Stacksmith checks the backup and can help you make one.")
	s, err := g.ask(question{"Type upgrade to review or h for help. Enter goes back.", "", oneOf("", "upgrade", "h")})
	if err != nil || s == "" {
		return nil, backOr(err)
	}
	if s == "h" {
		return nil, backOr(g.readHelp([]string{"upgrade"}))
	}
	return []string{"upgrade"}, nil
}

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
	m := s.Maintenance
	if len(m.Pending) > 0 {
		g.p.warn("Recovery pending. Preserve the journal and rollback containers. Pausing prevents a later run.")
	}
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		g.p.warn("Last service result" + g.p.sep() + m.ServiceResult)
	}
	g.p.maintenance(s, options{})
	action, reason := scheduleChoice(s)
	if reason != "" {
		g.p.text(reason)
	}
	if action == "" {
		return nil, backOr(g.done())
	}
	verb := "pause"
	if action == "enable" {
		verb = "resume"
	}
	for {
		choice, err := g.read("Type " + verb + " to review. h for help. Enter goes back.")
		if err != nil || choice == "" {
			return nil, backOr(err)
		}
		if choice == "h" {
			if err := g.pages(func(p printer) { _ = p.help([]string{"maintenance", action}) }); err != nil {
				return nil, err
			}
		} else if choice == verb {
			return []string{"maintenance", action}, nil
		} else {
			g.diag.warn("Choose " + verb + ", h or Enter.")
		}
	}
}

func scheduleChoice(s discovery.Snapshot) (string, string) {
	m := s.Maintenance
	switch {
	case !m.TimerKnown || m.TimerState == "" || m.ServiceState == "" || !m.NextRunKnown:
		return "", "Cannot confirm the timer and service state. Check systemd on this host before changing the schedule."
	case m.TimerState == "absent" && m.ServiceState == "absent" && !m.Installed:
		return "", "No timer found. A one-time service upgrade does not need a schedule."
	case m.TimerState == "absent" || m.ServiceState == "absent" || m.TimerFileState != "enabled" && m.TimerFileState != "disabled":
		return "", "Incomplete or unsupported timer. Check the installation and its owner before continuing."
	case !m.Disabled():
		return "disable", "A pause leaves active work running. Stacksmith must verify the timer and its owner first."
	case m.ServiceRunning() || m.ServiceState == "failed" || len(m.Pending) > 0 || m.ServiceResult != "" && m.ServiceResult != "success":
		return "", "Check active work and recovery with the owner before resuming."
	case maintenance.LegacyTimer(m):
		return "", "Only the legacy owner can resume this schedule."
	case slices.Contains(s.Issues, "maintenance.partial") && !slices.Contains(s.Issues, "maintenance.config-unreadable"):
		return "", "The updater is incomplete. Check ownership and the missing files before resuming."
	case m.PortainerAutoUpdate || slices.Contains(s.Issues, "maintenance.config-invalid"):
		return "", "This policy cannot be resumed here. Review the settings with the owner."
	}
	return "enable", "Only a verified Core timer can resume. Stacksmith will check private settings and recovery. A missed run may start immediately."
}

// Only a missing or expired, otherwise trustworthy backup reaches this
// flow. An uncertain verification never offers to replace the evidence.
func (g *guide) backupForUpgrade(o options, cause error) error {
	g.p.warn("Service upgrade paused. No services changed.")
	g.p.text(cause.Error())
	g.p.text("Review a separate encrypted Portainer backup. After it is verified, review a new upgrade plan.")
	var view bytes.Buffer
	p := g.p
	p.out = &view
	for {
		p.title("Type backup to review it. Enter stops here.")
		s, err := g.readDecision(&view)
		if err != nil {
			return err
		}
		if s == "" {
			g.p.text("No upgrade or backup started.")
			return g.done()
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
	g.p.title("Checking the upgrade again after backup")
	return g.perform(o)
}

func displayUpgradeFailure(o options, r control.Receipt, err error, diag printer, out io.Writer) int {
	if o.asJSON {
		_ = json.NewEncoder(out).Encode(map[string]any{
			"schemaVersion": 1, "error": map[string]string{"code": "operation.failed", "message": err.Error()},
			"components": r.Components,
		})
	} else {
		diag.componentResults(r.Components)
		diag.failure(o, err)
	}
	return 1
}

func (g *guide) describeAdoption() error {
	g.p.title("Record this host's current setup")
	g.p.text("Save a reference for future comparisons. Existing owners keep control. Running services and data stay in place.")
	x, _, err := g.run(g.ctx, options{args: []string{"status"}})
	if err != nil {
		return err
	}
	s, ok := x.(discovery.Snapshot)
	if !ok {
		return errors.New("Cannot read the local inventory.")
	}
	var detected []string
	for _, c := range s.Containers {
		name := c.Kind
		if name == "other" {
			name = "applications"
		}
		if !slices.Contains(detected, name) {
			detected = append(detected, name)
		}
	}
	if s.Maintenance.Installed {
		detected = append(detected, "maintenance")
	}
	if len(detected) > 0 {
		g.p.text("Found on " + s.Host + g.p.sep() + strings.Join(detected, ", "))
	} else if s.Docker {
		g.p.text("No containers found on " + s.Host + ".")
	}
	if !s.Docker {
		g.p.warn("Docker inventory incomplete. The number of containers is unknown.")
	}
	if slices.ContainsFunc(s.Issues, func(id string) bool { return strings.HasPrefix(id, "maintenance.") }) {
		g.p.warn("Maintenance checks are incomplete. Review the timer and private settings first.")
	}
	g.p.text("The review checks existing records. It cannot overwrite a saved reference.")
	return nil
}
