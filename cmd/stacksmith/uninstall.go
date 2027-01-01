package main

import (
	"bytes"
	"errors"
	"regexp"
	"slices"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/retire"
)

const removalGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md"

// An erasure request is always local. Never reinterpret an omitted scope,
// positional "purge" or a remote apply as consent to delete private data.
var eraseHost = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$")

func (o options) validateUninstall(command []string) error {
	local := o.host == "" && !o.all && o.config == "" && len(o.roots) == 0
	if o.erase != "" && (!slices.Equal(o.args, []string{"apply"}) || !plan.ValidID.MatchString(o.id) ||
		!eraseHost.MatchString(o.erase) || !local || o.purge || len(o.reconciled) > 0) {
		return errors.New("Use --erase HOST only with apply --plan ID on the host named in the erasure review.")
	}
	if o.purge && (!slices.Equal(command, []string{"uninstall", "all"}) || !local) {
		return errors.New("To review permanent data loss on this host, use uninstall all --purge --plan.")
	}
	if len(o.reconciled) != 0 && (!slices.Equal(command, []string{"uninstall", "cli"}) || !local) {
		return errors.New("--reconciled is only for a local uninstall cli preview")
	}
	if len(command) == 0 || command[0] != "uninstall" {
		return nil
	}
	if !local || len(command) > 2 || len(command) == 2 && !slices.Contains([]string{"cli", "services", "all"}, command[1]) ||
		len(command) == 1 && (o.preview || o.args[0] == "plan") {
		return errors.New("Run uninstall on the installed Linux host. For a preview, choose cli, services or all and add --plan.")
	}
	return nil
}

func removalName(target string) string {
	switch target {
	case "cli":
		return "Stacksmith removal"
	case "services":
		return "managed service removal"
	case "all":
		return "CLI and managed service removal"
	case "purge":
		return "CLI, service and permanent data removal"
	default:
		return "removal options"
	}
}

func (p printer) filterProblem(err error) bool {
	issue, ok := errors.AsType[*retire.FilterError](err)
	if !ok {
		return false
	}
	// Once an approval was consumed, show the apply outcome and its
	// journal lookup instead of claiming nothing was removed.
	if _, attempted := errors.AsType[*control.ApplyError](err); attempted {
		return false
	}
	p.title("Removal blocked. This request removed nothing.")
	p.text(issue.Error())
	p.text("Keep the filter and CLI in place. Check the setup record on this host")
	if plan.ValidID.MatchString(issue.ReviewID) {
		p.raw(sudoCLI + "work " + issue.ReviewID)
	} else {
		p.raw(sudoCLI + "work --verbose")
	}
	p.raw(removalGuide + "#check-who-installed-the-filter")
	return true
}

// CLI-only blockers such as the Docker socket filter are often exactly
// why someone wants to review service retirement. Leave those choices
// available, with their own ownership and consumer checks.
func (g *guide) chooseRemoval(x control.RemovalReport) error {
	var view bytes.Buffer
	p := g.p
	p.out = &view
	p.removal(x)
	p.raw("")
	choices := cli.Section{Title: "What do you want to review on " + x.Host + "?"}
	if x.LocalChecksPassed && x.Clear() {
		choices.Commands = append(choices.Commands, cli.Command{Text: "cli", Description: "Remove just the command."})
	}
	choices.Commands = append(choices.Commands,
		cli.Command{Text: "services", Description: "Retire managed services and schedules. Keep the CLI."},
		cli.Command{Text: "all", Description: "Retire managed services and schedules, then remove the CLI."},
	)
	p.sections(choices)
	p.text("All choices keep settings, credentials, volumes, backups and history.")
	p.text("Check external jobs, other hosts and Portainer registrations with their owners before continuing.")
	for {
		p.title("Type a choice to review it. Enter cancels.")
		s, err := g.readDecision(&view)
		if err != nil || s == "" {
			return err
		}
		switch s {
		case "cli":
			if x.LocalChecksPassed && x.Clear() {
				return g.task([]string{"uninstall", "cli"})
			}
			g.diag.warn("Resolve the CLI dependencies above or review service removal first.")
		case "services", "all":
			return g.task([]string{"uninstall", s})
		default:
			g.diag.warn("Type a choice from the list. Enter cancels.")
		}
	}
}

func (p printer) offlineRemoval(target, id string) {
	p.title("If the terminal disconnects")
	if target != "services" {
		p.text("Check the exact installed path, then look for other shell copies.")
		p.raw("ls -ld /usr/local/bin/stacksmith")
		p.raw("type -a stacksmith")
	}
	if target == "purge" {
		p.text("Keep the review privately off this host. Erasure removes local evidence last. Missing records alone cannot confirm completion.")
	}
	if plan.ValidID.MatchString(id) {
		p.title("Single-use plan ID")
		p.raw(id)
		p.text("Look up this removal in the private journal. A start without a final result needs investigation.")
		p.raw("sudo grep -F " + id + " /var/lib/stacksmith/operations.jsonl")
	}
	if target != "cli" {
		p.text("Check the reviewed containers, networks, volumes and systemd units independently.")
		p.raw(removalGuide)
	}
}

func (p printer) erasureDecision(x plan.Plan, o options) {
	if p.guided || o.host != "" || o.all || !x.Matches(x.ID) || !eraseHost.MatchString(x.Host) {
		return
	}
	p.warn("Permanent loss. Save independent backups and the review first. The next command authorizes erasure without another question.")
	p.command(o.command("apply", "--plan", x.ID, "--erase", x.Host)...)
}

func (p printer) removalReceipt(x control.Receipt) {
	switch x.Target {
	case "cli":
		p.title(x.Host + p.sep() + "Removed the CLI only.")
		p.text("No services stopped. Settings, schedules, backups and journals remain.")
	case "services":
		p.title(x.Host + p.sep() + "Retired the reviewed services. The CLI remains.")
	case "all":
		p.title(x.Host + p.sep() + "Retired the reviewed services and removed the CLI.")
	case "purge":
		p.title(x.Host + p.sep() + "Removed the CLI and erased the reviewed local data.")
		p.text("Keep the private off-host review. The local journal has been erased.")
	default:
		p.warn("Check the removal scope and receipt on this host.")
		return
	}
	if x.Target != "cli" {
		if r := x.Retirement; r != nil {
			if len(r.Reviewed) > 0 {
				p.title("Confirmed retired")
				for _, name := range r.Reviewed {
					p.raw(name)
				}
			}
			if len(r.Volumes) > 0 {
				title := "Retained Docker volumes"
				if x.Target == "purge" {
					title = "Confirmed erased Docker volumes"
				}
				p.title(title)
				for _, v := range r.Volumes {
					p.raw(v.Name)
				}
			}
		}
		if x.Target != "purge" {
			p.text("Retained private settings, volumes, backups and history.")
			p.raw("/etc/stacksmith")
			p.raw("/var/lib/stacksmith")
		}
		p.text("Applications, independent backups and external records remain. Review DNS, credentials, observer readers and Portainer registration with their owners.")
		p.raw(removalGuide)
	}
	if x.Target != "services" {
		p.text("Check the installed path and other copies separately.")
		p.raw("ls -ld " + cliupdate.InstalledPath)
		p.raw("type -a stacksmith")
	}
	p.text("Removal ID")
	p.raw(x.ID)
}

func (p printer) deferredRemoval(x plan.Plan) {
	p.text("The earlier interruptions still need independent review. Do not apply their IDs.")
	p.text("Review the new removal with the owner")
	p.raw(sudoCLI + "work " + x.ID)
	p.text("Only after both of you confirm the handoff, this starts removal without another question")
	p.raw(sudoCLI + "apply --plan " + x.ID)
	p.text("To abandon only this unused removal instead")
	p.raw(sudoCLI + "work discard " + x.ID)
}
