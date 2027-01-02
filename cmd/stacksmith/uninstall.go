package main

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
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
		return "Permanent removal"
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

func rolloutFinding(reason string) string {
	switch reason {
	case control.OpenAgentReview:
		return "An Agent rollout is open on this host."
	case control.UnreadableRollout:
		return "Cannot read rollout progress. Preserve the saved records."
	case control.RolloutBetweenBatches:
		return "An unfinished rollout is between verified batches."
	case control.RolloutAwaitingApproval:
		return "An unfinished rollout has a batch awaiting review."
	case control.RolloutNeedsVerification:
		return "An unfinished rollout needs verification."
	}
	return ""
}

func (p printer) rolloutStatus() {
	p.text("Check the Agent rollout on its coordinator.")
	p.text("Use the original inventory. Include the same --inventory path if you used one.")
	p.raw(sudoCLI + "rollout status")
}

// An Agent review can outlive its batch. Its presence alone doesn't
// identify the rollout, or prove the coordinator has stopped using it.
func (p printer) checkAgentReviews() {
	p.text("Once the rollout ends, check unused reviews on this Agent")
	p.raw(sudoCLI + "work --verbose")
	p.text("Match the host and full plan ID to the coordinator journal. Leave unmatched reviews alone.")
}

// The picker has individual findings. A direct removal can carry the same
// checks joined with ". " by RemovalChecks.Err. Group only the exact unit
// pairs. The live filter socket has a separate Traefik handoff.
func (p printer) unitHandoffs(reasons []string) bool {
	const handoff = "Hand off its consumers and retire the unit separately"
	var units, other []string
	for _, reason := range reasons {
		parts := strings.Split(reason, ". ")
		start := 0
		for i := 1; i < len(parts); i++ {
			if parts[i] != handoff {
				continue
			}
			switch parts[i-1] {
			case "stacksmith-filter.socket present", "stacksmith-filter.service present",
				"stacksmith-observer.timer present", "stacksmith-observer.service present":
				if start < i-1 {
					other = append(other, strings.Join(parts[start:i-1], ". "))
				}
				units = append(units, strings.TrimSuffix(parts[i-1], " present"))
				start = i + 1
			}
		}
		if start < len(parts) {
			other = append(other, strings.Join(parts[start:], ". "))
		}
	}
	if len(units) == 0 {
		return false
	}
	for _, reason := range other {
		p.detail(explanation(reason))
	}
	if len(units) == 1 {
		p.raw(units[0] + " present.")
		p.text(handoff + ".")
		return true
	}
	p.text("Hand off anything that uses these units. Retire each unit separately.")
	for _, unit := range units {
		p.raw(unit)
	}
	return true
}

// A host can have both an Agent review and unreadable coordinator
// progress. Show each finding in its section but the status command once.
func (p printer) removalReasons(reasons []string, statusShown bool) bool {
	var other []string
	for _, reason := range reasons {
		if finding := rolloutFinding(reason); finding != "" {
			p.text(finding)
		} else {
			other = append(other, reason)
		}
	}
	if len(other) < len(reasons) {
		if !statusShown {
			p.rolloutStatus()
			statusShown = true
		}
		if slices.Contains(reasons, control.RolloutNeedsVerification) {
			p.text("If an Agent is pending, check its journal and running container. Do not repeat the approval.")
		}
		if slices.Contains(reasons, control.OpenAgentReview) {
			p.checkAgentReviews()
		}
	}
	if !p.unitHandoffs(other) {
		for _, reason := range other {
			p.detail(explanation(reason))
		}
	}
	return statusShown
}

func (p printer) blockedWork(reasons []string, verbose bool) {
	if p.removalReasons(reasons, false) && verbose {
		p.text("Rollout status reads saved progress without contacting Agents or approving a change.")
	}
}

func (p printer) removalBlocker(o options, err error) bool {
	cmd, target := o.localCommand()
	blocked, ok := errors.AsType[*control.WorkBlockers](err)
	if ok && slices.ContainsFunc(blocked.Reasons, func(reason string) bool { return rolloutFinding(reason) != "" }) {
		if cmd == "apply" {
			p.text("Change did not start.")
		}
		p.blockedWork(blocked.Reasons, o.verbose)
		return true
	}
	if cmd != "uninstall" || target != "cli" {
		return false
	}
	var reasons []string
	if ok {
		reasons = blocked.Reasons
	} else if issue, found := errors.AsType[progress.Failure](err); found && issue.Error() == err.Error() {
		reasons = []string{issue.Error()}
	}
	if !p.unitHandoffs(reasons) {
		return false
	}
	p.next("Check removal without saving a plan", "sudo", installedCLI, "work", "removal")
	return true
}

// CLI-only blockers such as the Docker socket filter are often exactly
// why someone wants to review service retirement. Leave those choices
// available, with their own ownership and consumer checks.
func (g *guide) chooseRemoval(x control.RemovalReport) error {
	cliOnly := x.LocalChecksPassed && x.Clear()
	services := !x.ServicesBlocked
	all := services && !x.AllBlocked
	reasons := slices.Concat(x.Blockers, x.Unavailable)
	for _, job := range x.ServiceJobs {
		if !slices.Contains(reasons, job) {
			reasons = append(reasons, job)
		}
	}
	if !services && !cliOnly {
		g.diag.title("Removal blocked on " + x.Host)
		if x.State == "absent" {
			g.diag.missingState()
		}
		g.diag.blockedWork(reasons, g.defaults.verbose)
		return applyFailed
	}
	var view bytes.Buffer
	p := g.p
	p.out = &view
	if x.State == "absent" {
		p.missingState()
		p.raw("")
	}
	if !cliOnly || !services {
		switch {
		case !services:
			p.title(x.Host + p.sep() + "Service removal is blocked")
		case !all:
			p.title(x.Host + p.sep() + "CLI removal is blocked")
		default:
			p.title("CLI-only removal is blocked")
		}
		p.removalReasons(reasons, false)
		p.raw("")
	}
	choices := cli.Section{Title: "What do you want to review on " + x.Host + "?"}
	if cliOnly {
		choices.Commands = append(choices.Commands, cli.Command{Text: "cli", Description: "Remove just the command. Keep services running."})
	}
	if services {
		choices.Commands = append(choices.Commands, cli.Command{Text: "services", Description: "Stop and remove managed services and schedules. Keep the CLI."})
	}
	if all {
		choices.Commands = append(choices.Commands, cli.Command{Text: "all", Description: "Remove those services, schedules and the CLI."})
	}
	prompt := "Type a choice. Enter cancels."
	if len(choices.Commands) == 1 {
		p.text(choices.Commands[0].Description)
		p.text("Settings, credentials, volumes, backups and history stay here.")
		prompt = "Type " + choices.Commands[0].Text + " to review. Enter cancels."
	} else {
		p.sections(choices)
		p.text("All choices keep settings, credentials, volumes, backups and history.")
		if all {
			p.text("For an erasure preview, cancel here and run")
			p.shell("stacksmith uninstall all --purge --plan")
		}
	}
	p.title(prompt)
	for {
		s, err := g.readDecision(&view)
		if err != nil || s == "" {
			return err
		}
		if slices.ContainsFunc(choices.Commands, func(c cli.Command) bool { return c.Text == s }) {
			return g.task([]string{"uninstall", s})
		}
		switch {
		case len(choices.Commands) == 1:
			g.diag.warn(prompt)
		case s == "cli" && !cliOnly:
			g.diag.warn("Resolve the CLI dependencies above or review service removal first.")
		default:
			g.diag.warn("Choose from the list or press Enter to cancel.")
		}
	}
}

func (p printer) retainedInventory(id string) {
	if dir := control.ErasureDirectory(id); dir != "" {
		p.text("Check for the retained private inventory")
		p.raw(dir + "/review.json")
	}
}

func (p printer) removalReview(x plan.Plan, lines []string) {
	target := x.Request.Target
	if target == "purge" && !p.guided {
		p.title(x.Host + p.sep() + "Preview only. Erasure is permanent.")
	} else if target == "purge" {
		p.title(x.Host + p.sep() + "Permanent removal. No undo.")
	} else {
		p.title(x.Host + p.sep() + "Review " + removalName(target))
	}
	for _, line := range lines {
		if label, body, ok := strings.Cut(line, ": "); ok {
			p.heading(label)
			p.text(body)
		} else {
			p.detail(line)
		}
	}
	if target == "purge" {
		p.heading("Save first")
		p.text("Test the backup and store its password separately. Secure the journal, recovery receipts and this inventory off-host.")
		p.text("Private inventory. Removal writes receipt.json in the same folder.")
		p.raw(control.ErasureDirectory(x.ID) + "/review.json")
	} else if p.guided && (target == "cli" || target == "all") {
		p.heading("After a disconnect, check removal in the private journal")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
}

const removalCheckGuide = removalGuide + "#check-a-disconnect-without-stacksmith"

func (p printer) erasureHelp(verbose bool) {
	p.heading("After a disconnect")
	p.text("Match review.json and receipt.json to this host and the full ID")
	p.raw("/root/stacksmith-removal-*")
	p.text("A missing receipt leaves the result unknown.")
	if verbose {
		p.text("The directory ends in the first 16 characters of the ID. A started.json file alone cannot confirm removal. Check the host against the inventory before acting.")
	}
	p.raw(removalCheckGuide)
}

func (p printer) offlineRemoval(target, id string) {
	if target == "purge" || target == "" {
		p.heading("Check the private removal record")
		if plan.ValidID.MatchString(id) {
			p.raw(control.ErasureDirectory(id))
		} else {
			p.text("For erasure, match the host and review under /root/stacksmith-removal-*. Check the operation journal for other removals.")
		}
		p.text("Match receipt.json to review.json. Missing files cannot confirm erasure.")
	} else if plan.ValidID.MatchString(id) {
		p.heading("Check the journal on the original host")
		p.raw("sudo grep -F " + id + " /var/lib/stacksmith/operations.jsonl")
	} else {
		p.text("Check the last confirmed step in the journal")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if target != "services" {
		p.raw("ls -ld " + cliupdate.InstalledPath)
	}
	p.raw(removalCheckGuide)
}

func (p printer) erasureDecision(x plan.Plan, o options) {
	if p.guided || o.host != "" || o.all || !x.Matches(x.ID) || !eraseHost.MatchString(x.Host) {
		return
	}
	p.raw("")
	p.warn("This command erases data immediately without another question.")
	p.command(o.command("apply", "--plan", x.ID, "--erase", x.Host)...)
}

func (p printer) removalReceipt(x control.Receipt, verbose bool) {
	switch x.Target {
	case "cli":
		p.title(x.Host + p.sep() + "Removed the CLI only.")
		p.text("Services, settings, schedules, backups and history remain.")
	case "services":
		if x.NoChangesNeeded {
			p.title(x.Host + p.sep() + "No managed services needed removal.")
			p.text("The CLI and retained data stay here.")
			return
		}
		p.title(x.Host + p.sep() + "Removed the reviewed services. The CLI remains.")
	case "all":
		p.title(x.Host + p.sep() + "Removed the reviewed services and CLI.")
	case "purge":
		p.title(x.Host + p.sep() + "Removed Stacksmith and erased the reviewed local data.")
		p.text("Private receipt")
		p.raw(control.ErasureDirectory(x.ID) + "/receipt.json")
	default:
		p.warn("Check the removal scope and receipt on this host.")
		return
	}
	if x.Target == "services" || x.Target == "all" {
		p.text("Settings, volumes, backups and history remain.")
		if verbose {
			p.raw("/etc/stacksmith")
			p.raw("/var/lib/stacksmith")
		}
	}
	if r := x.Retirement; r != nil {
		if verbose && len(r.Reviewed) > 0 {
			p.field("Removed", strings.Join(r.Reviewed, ", "))
		}
		if verbose && len(r.Volumes) > 0 {
			label := "Retained volumes"
			if x.Target == "purge" {
				label = "Erased volumes"
			}
			p.heading(label)
			for _, v := range r.Volumes {
				p.raw(v.Name)
			}
		}
		if r.Role == "combined" || r.Role == "agent" {
			p.text("Remove the Agent registration in Portainer and check shared credentials.")
		}
		if r.Role == "combined" || r.Role == "server" {
			p.text("Review unused DNS records and revoke unused credentials with their providers.")
		}
		if r.Observer {
			p.text("Revoke unused access to the health report.")
		}
	}
	if verbose && x.Target != "purge" && plan.ValidID.MatchString(x.ID) {
		p.text("Removal ID")
		p.raw(x.ID)
	}
}

func (p printer) deferredRemoval(x plan.Plan) {
	p.text("Review the interruptions with the owner. Do not apply their IDs.")
	p.text("Only after confirming the handoff, this starts removal without another question")
	p.raw(sudoCLI + "apply --plan " + x.ID)
	p.text("Use the new ID above with work ID to inspect it or work discard ID to abandon it.")
}
