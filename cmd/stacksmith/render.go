package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func (p printer) version() { p.text("Stacksmith " + version) }

func (p printer) render(result any, o options, code int) {
	switch x := result.(type) {
	case string:
		// Trusted embedded license texts must be byte-identical offline.
		fmt.Fprint(p.out, x)
	case map[string]any:
		p.version()
	case []fleet.Result:
		p.fleet(x, o)
	case discovery.Snapshot:
		p.snapshot(x, o, code)
		if x.OS != "" && x.OS != "linux" {
			p.workstationAdvice()
			return
		}
		p.followUp(o)
	case report:
		p.health(x, o)
	case base.Readiness:
		p.readiness(x, o.verbose)
	case brief:
		p.brief(x, o.verbose)
		if x.Checks["unverified"]["host.unsupported"] != 0 {
			p.workstationAdvice()
		} else {
			p.followUp(o)
		}
	case []catalog.Entry:
		p.catalogue(x, o, "")
	case catalog.Preparation:
		p.preparation(x, o)
	case plan.Plan:
		p.review(x, o)
	case control.Receipt:
		p.receipt(x, o)
	case control.WorkReport:
		if len(o.args) == 3 && o.args[1] == "discard" && len(x.Items) == 1 && x.Items[0].Status == "discarded" {
			p.title(x.Host + p.sep() + "Review discarded")
			p.text("Kept your settings for " + savedTaskName(x.Items[0]) + ". Nothing started.")
			return
		}
		detail := len(o.args) > 1
		p.workReport(x, detail, detail || o.verbose)
	case control.RemovalReport:
		p.removal(x)
	case rollout.Progress:
		p.rollout(x, o)
	}
}

// Keep lower-level diagnostics and JSON stable. Add context to a fragment
// without changing a host name, command, file path or diagnostic code.
func explanation(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "No further details are available."
	}
	first, _, _ := strings.Cut(s, " ")
	switch first {
	case "cannot", "could", "expected", "requires":
		s = "Stacksmith " + s
	case "unfinished":
		s = "Stacksmith found an " + s
	case "use", "choose", "select", "supply", "check", "run", "review", "missing", "unknown", "duplicate", "invalid", "unexpected":
		s = strings.ToUpper(first[:1]) + s[1:]
	case "apply", "update", "upgrade", "work", "join", "plan", "init":
		s = "The command " + s
	}
	if !strings.ContainsAny(s[len(s)-1:], ".?!") {
		s += "."
	}
	return s
}

func (p printer) applyFailure(o options, r control.Receipt, err error) {
	p.componentResults(r.Components)
	// Only a local CLI receipt establishes that the helper was prepared.
	// The new CLI might not start, even when the final journal write fails.
	if r.Action == "update" && r.Target == "cli" {
		o.id = "" // Don't suggest starting the possibly broken CLI first.
		p.failure(o, err)
		p.text("Check this host offline before running Stacksmith again")
		p.raw("sudo stacksmith-recover")
		return
	}
	p.failure(o, err)
	if r.Action == "uninstall" {
		p.offlineRemoval(r.Target, r.ID)
	}
}

func (p printer) failure(o options, err error) {
	if p.filterProblem(err) {
		return
	}
	args := o.args
	if len(args) > 1 && args[0] == "help" {
		args = args[1:]
	}
	topic := helpTopic(args)
	if o.firstHost {
		topic = "setup"
	}
	usage := topic
	if len(args) > 1 && args[0] == "plan" {
		if args[1] != "plan" && isChange(args[1]) {
			usage = "plan " + topic
		} else {
			usage = "plan"
		}
	}
	title := "Stacksmith"
	if topics[topic].usage != "" {
		title += " " + usage
	}
	p.title(title + ": Request failed")
	if topic == "socket-filter" {
		p.text("Only systemd starts the Docker socket filter. To review installation on the Linux host")
		p.raw(sudoCLI + "init filter --plan")
		return
	}
	if suggested := correction(args); suggested != "" {
		p.text("Check the spelling. No command was run.")
		if (o.preview || len(args) > 1 && args[0] == "plan") && isChange(strings.Fields(suggested)[0]) {
			suggested = "plan " + suggested
		}
		p.suggestHelp(o, "Did you mean this task?", suggested)
		return
	}
	switch {
	case topic == "update server" && (errors.Is(err, cliupdate.ErrReleaseSyntax) || errors.Is(err, cliupdate.ErrCandidateSyntax)):
		p.text("Portainer Server uses the installed service updater. It accepts no CLI release options.")
		if o.validHelpSelection() {
			p.next("Preview Portainer Server maintenance on the selection", o.command("plan", "update", "server")...)
		} else if o.host == "" && !o.all {
			p.title("Preview Portainer Server maintenance on the Linux host")
			p.raw("stacksmith update server --plan")
		}
		return
	case topic == "resume" && (o.asJSON || !o.guidedTask() || !p.guided):
		p.text("Run this in a terminal on the original Linux host")
		p.raw("stacksmith resume")
		p.text("For scripts, read the saved work there")
		p.raw(sudoCLI + "work --json")
		return
	case errors.Is(err, cliupdate.ErrReleaseSyntax):
		p.text("Supply a stable tag and its independently approved 40-character commit SHA together. Replace vX.Y.Z and SHA in this preview.")
		p.title("Preview the specific CLI release on the Linux host")
		p.raw("stacksmith update cli --tag vX.Y.Z --commit SHA --plan")
		return
	case errors.Is(err, errAmbiguousUpdate):
		if o.all {
			p.text("No fleet-wide update started. Choose one inventory host for a routine service preview. Update the CLI locally on each host.")
			return
		}
		if o.host != "" {
			p.text("No remote update started. Update Stacksmith locally on the intended host. For routine maintenance, request a named service preview.")
			if o.validHelpSelection() {
				p.next("Preview routine services on the selected host", o.command("plan", "update")...)
			}
			return
		}
		p.text("Choose what to update. Bare update is for the installed CLI in a local terminal. For scripts, use one of these explicit previews as an administrator.")
		p.next("Preview the Stacksmith update", "sudo", installedCLI, "update", "cli", "--plan")
		p.next("Preview routine service maintenance", "sudo", installedCLI, "plan", "update")
		return
	}
	// These errors already explain the last confirmed step. In particular,
	// a cancelled operation may need a journal check after dispatch.
	if failure, ok := errors.AsType[*control.ApplyError](err); ok {
		p.detail(failure.Error())
		if plan.ValidID.MatchString(o.id) && o.host == "" {
			p.text("If Stacksmith is still installed, check this operation")
			p.raw(sudoCLI + "work " + o.id)
		}
		return
	}
	if errors.Is(err, errRetired) {
		p.retiredHelp(o, o.args)
		return
	}
	if failure, ok := errors.AsType[inventoryError](err); ok {
		p.inventoryFailure(failure)
		return
	}
	if errors.Is(err, cliupdate.ErrInstallation) {
		p.text(explanation(err.Error()))
		p.title("Check the installation on this Linux host")
		p.raw("type -a stacksmith")
		p.raw("ls -ld / /usr /usr/local /usr/local/bin " + cliupdate.InstalledPath)
		return
	}
	if errors.Is(err, cliupdate.ErrVerification) {
		p.text(explanation(err.Error()))
		return
	}
	if errors.Is(err, base.ErrDevicesChanged) && o.id != "" && o.host == "" {
		p.text(explanation(err.Error()))
		p.next("To recheck the saved plan on this host", "stacksmith", "resume")
		return
	}
	if errors.Is(err, base.ErrServerInputs) && (topic == "init server" || topic == "init combined") {
		if o.config != "" {
			p.text("Some Server settings are missing. Check the selected private file and its required inputs. No default settings were substituted.")
			return
		}
		p.text("Some Server settings are missing. Use protected files for automation.")
		p.next("Review and save missing inputs on this host", "stacksmith", "init", strings.TrimPrefix(topic, "init "), "--setup")
		return
	}
	if errors.Is(err, errRolloutPending) {
		p.text(explanation(err.Error()))
		if safeInventoryPath(o.inventory) {
			p.next("Review coordinator progress", o.command("rollout", "status")...)
		}
		return
	}
	if errors.Is(err, context.Canceled) {
		if topic == "export" {
			p.text("Interrupted. No inventory proposal was created. Keep the existing file.")
		} else {
			p.text("Interrupted.")
		}
		return
	}
	if message, ok := strings.CutSuffix(err.Error(), " "+recovery.ProvisionGuide); ok {
		p.text(message)
		p.raw(recovery.ProvisionGuide)
		return
	}
	if p.applicationError(o, err) {
		return
	}
	if helpTopic(o.args) == "uninstall" {
		p.detail(explanation(err.Error()))
		if _, blocked := errors.AsType[progress.Failure](err); blocked {
			p.next("Check removal without saving a plan", "sudo", installedCLI, "work", "removal")
			return
		}
	} else {
		p.text(explanation(err.Error()))
	}
	switch {
	case len(o.args) > 0 && topics[topic].usage != "":
		p.suggestHelp(o, "Review usage", usage)
	default:
		p.next("See all commands", "stacksmith", "--help", "--verbose")
	}
}

var revision = regexp.MustCompile(`^[a-f0-9]{40}$`)

// Impact descriptions can contain absolute paths or long digests. Keep
// these on their own logical lines even in a narrow terminal.
func (p printer) detail(s string) {
	if strings.Contains(s, "\n") {
		for _, line := range strings.Split(s, "\n") {
			p.detail(line)
		}
		return
	}
	// Keep copyable, locally supplied commands on one logical line.
	if strings.HasPrefix(s, "/") || s == "sudo stacksmith-recover" || s == "sudo stacksmith-recover export" || s == "sudo stacksmith egress verify --plan" {
		p.raw(s)
		return
	}
	words := strings.Fields(s)
	start := 0
	for i, word := range words {
		if word == "/api/status" && i > start && words[i-1] == "GET" {
			if i-1 > start {
				p.text(strings.Join(words[start:i-1], " "))
			}
			p.raw("GET /api/status")
			start = i + 1
			continue
		}
		if !strings.HasPrefix(word, "/") && !strings.HasPrefix(word, "https://") && !revision.MatchString(word) && !plan.ValidID.MatchString(word) {
			continue
		}
		if i > start {
			p.text(strings.Join(words[start:i], " "))
		}
		p.raw(word)
		start = i + 1
	}
	if start < len(words) {
		p.text(strings.Join(words[start:], " "))
	}
}

func (p printer) planSources(config string, roots []string) {
	if config != "" {
		p.text("Private bootstrap settings")
		p.raw(config)
	}
	for _, root := range roots {
		p.text("Catalogue")
		p.raw(root)
	}
}

func (p printer) impact(r plan.Request, i plan.Impact) {
	p.planSources(r.Config, r.Catalogs)
	section := func(title string, items []string) {
		p.raw("")
		p.title(title)
		if len(items) == 0 {
			p.text("None listed")
		}
		for _, item := range items {
			p.detail(item)
		}
	}
	section("Changes", i.Changes)
	section("Preserved", i.Preserves)
	section("Restarts", i.Restarts)
	p.text("Downtime" + p.sep() + i.Downtime)
	if i.BackupRequired {
		p.warn("Verified backup required")
	} else if r.ChangesCLI() && r.Action == "update" {
		p.text("When you install the update, Stacksmith saves a copy of the current version first.")
	}
	section("Recovery", []string{i.Recovery})
	section("Verification", i.Verification)
}

// Use the same task name when the operator reviews, defers, resumes or
// finishes a change. Saved requests and JSON keep their original action.
func taskName(action, target string) string {
	switch action {
	case "init":
		switch target {
		case "server":
			return "setup for Portainer Server and Traefik"
		case "combined":
			return "setup for Portainer Server, Agent and Traefik"
		case "filter":
			return "Docker socket filter"
		}
	case "adopt":
		if target == "" || target == "all" {
			return "baselines for all recognized components"
		}
		return target + " baseline"
	case "join":
		return "Agent connection to " + target
	case "prepare":
		return "file preparation for " + target
	case "upgrade":
		return "service upgrade"
	case "update", "maintenance":
		switch target {
		case "cli":
			return "Stacksmith update"
		case "", "update":
			return "routine service update"
		case "server", "update-server":
			return "Portainer Server update"
		case "install":
			return "updater installation"
		case "enable":
			return "scheduled maintenance activation"
		case "disable":
			return "scheduled maintenance pause"
		}
	case "uninstall":
		return removalName(target)
	case "backup":
		return "backup of " + target
	case "restore":
		app, _, _ := strings.Cut(target, "@")
		return "restore rehearsal for " + app
	case "recover":
		app, _, _ := strings.Cut(target, "@")
		return "recovery on a replacement host for " + app
	case "egress":
		if target == "verify" {
			return "Iron Proxy connection test"
		}
		return "Iron Proxy settings"
	}
	return strings.TrimSpace(action + " " + target)
}

func (p printer) unchanged(x plan.Plan, lines []string, verbose bool) {
	task := taskName(x.Request.Action, x.Request.Target) + " checked"
	switch x.Request.Action {
	case "upgrade":
		task = "All managed services are up to date."
	case "maintenance":
		task = "Scheduled maintenance is paused."
	case "adopt":
		task = "Existing setup"
	case "prepare":
		task = "No file changes needed for " + x.Request.Target
	}
	p.title(x.Host + p.sep() + task)
	p.planSources(x.Request.Config, x.Request.Catalogs)
	for _, line := range lines {
		p.detail(line)
	}
	if verbose {
		p.impact(x.Request, x.Impact)
	}
}

func (p printer) shortReview(x plan.Plan, lines []string) {
	r := x.Request
	title := "Review " + taskName(r.Action, r.Target)
	if r.ChangesCLI() {
		title = "Stacksmith " + version
		if r.Action == "update" {
			title += " to " + r.Tag
		} else {
			title += " removal"
		}
	}
	p.title(x.Host + p.sep() + title)
	p.planSources(r.Config, r.Catalogs)
	for _, line := range lines {
		p.detail(line)
	}
	if r.Action == "uninstall" {
		p.offlineRemoval(r.Target, x.ID)
	}
}

func (p printer) review(x plan.Plan, o options) {
	p.title(x.Host + p.sep() + "Review " + taskName(x.Request.Action, x.Request.Target))
	if x.Request.ChangesCLI() && o.host == "" {
		p.text("Current CLI " + version)
		if x.Request.Action == "update" {
			p.text("Finish any work in progress first. After this update, you will need new plans for other changes saved with this version.")
		}
	}
	if x.Request.Action == "init" && (x.Request.Target == "server" || x.Request.Target == "combined") {
		p.text("Saved a private plan. Services have not started.")
	} else {
		p.text("Saved a private plan. No change applied.")
	}
	p.impact(x.Request, x.Impact)
	if x.Request.Action == "prepare" {
		if o.host == "" {
			p.next("After apply, check any managed files", withRoots([]string{"sudo", installedCLI, "verify", x.Request.Target}, x.Request.Catalogs)...)
		} else if len(o.args) == 3 && len(o.roots) > 0 {
			p.next("After apply, check any managed files", withRoots(o.command("verify", o.args[2]), o.roots)...)
		}
	}
	p.raw("")
	if x.Request.Action == "uninstall" {
		p.offlineRemoval(x.Request.Target, x.ID)
	} else {
		p.title("Single-use plan ID")
		p.raw(x.ID)
	}
	if !x.Expires.IsZero() {
		p.field("Earlier review expires", x.Expires.UTC().Format("2 Jan 2006 at 15:04:05 UTC"))
	}
	if p.guided {
		return
	}
	if x.Matches(x.ID) && x.Current(time.Now()) {
		if x.Request.Action == "uninstall" && x.Request.Target == "purge" {
			p.erasureDecision(x, o)
			return
		}
		if o.host == "" && len(x.Request.Reconciled) == 0 && !(x.Request.Action == "maintenance" && strings.HasPrefix(x.Request.Target, "agent-v")) {
			p.next("To recheck this plan and decide later on this host", installedCLI, "resume")
		}
		p.next("Review the changes above. If you are authorized and ready, run this command to start the change on "+x.Host+". Stacksmith will not ask again.", o.command("apply", "--plan", x.ID)...)
	} else {
		p.warn("Plan invalid or expired. Review a fresh plan.")
	}
}

func (p printer) componentResults(items []maintenance.Result) {
	for _, item := range items {
		name := map[string]string{"portainer": "Portainer Server", "agent": "Portainer Agent", "traefik": "Traefik"}[item.Component]
		p.field(name, item.Summary())
	}
}

func (p printer) receipt(x control.Receipt, o options) {
	p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " " + x.Status)
	if x.Action == "backup" || x.Action == "recover" || x.Action == "restore" {
		p.text("Operation ID")
	}
	p.raw(x.ID)
	if x.Status != "applied" {
		p.componentResults(x.Components)
		p.warn("The change is unconfirmed. Check the host, saved work and operation journal before continuing. Do not replay it.")
		return
	}
	p.followReceipt(x, o)
}

// Only shorten a confirmed interactive result. Explicit apply, failure
// reports and --verbose keep the complete receipt and audit ID.
func (p printer) success(x control.Receipt, o options) {
	switch {
	case x.Action == "join" || x.Action == "init":
		p.bootstrapReceipt(x, o)
	case x.Action == "update" && x.Target == "cli":
		p.title(x.Host + p.sep() + "Installed Stacksmith " + x.Tag)
		if x.Previous != "" {
			p.text("Previous executable")
			p.raw(x.Previous)
		}
		p.text("Check which version your shell runs")
		p.raw("stacksmith --version")
		p.text("If the CLI cannot start")
		p.raw("sudo stacksmith-recover")
	case x.Action == "uninstall":
		p.removalReceipt(x)
	case x.Action == "upgrade" && maintenance.ValidResults(x.Components) &&
		!slices.ContainsFunc(x.Components, func(c maintenance.Result) bool { return c.Status != "current" }):
		p.title(x.Host + p.sep() + "Managed services are current")
		p.componentResults(x.Components)
	case x.Action == "upgrade":
		p.title(x.Host + p.sep() + "Service upgrade complete")
		p.componentResults(x.Components)
		if slices.ContainsFunc(x.Components, func(c maintenance.Result) bool { return c.Component == "agent" && c.Status != "current" }) {
			p.text("Confirm the Agent connection in Portainer.")
		}
	case x.Action == "maintenance" && x.Target == "disable":
		p.title(x.Host + p.sep() + "Scheduled maintenance is paused")
		p.text("No next run. The timer stays off at boot. Active work can still finish.")
		p.text("A missed run may start immediately when you resume.")
		p.next("Check jobs and recovery first", "sudo", installedCLI, "status")
	case x.Action == "maintenance" && x.Target == "install":
		p.title(x.Host + p.sep() + "Updater installed. Scheduling is off.")
		p.next("Review the schedule", "stacksmith", "maintenance")
	case x.Action == "maintenance" && x.Target == "enable":
		p.title(x.Host + p.sep() + "Scheduled maintenance enabled")
		p.next("Check active work and the next run", "stacksmith", "status")
	case (x.Action == "update" || x.Action == "maintenance") && (x.Target == "server" || x.Target == "update-server"):
		p.title(x.Host + p.sep() + "Portainer Server update check finished")
		p.componentResults(x.Components)
		p.next("Check management access", "stacksmith", "doctor")
	case x.Action == "maintenance" && x.Target == "update" || x.Action == "update" && x.Target == "":
		p.title(x.Host + p.sep() + "Routine maintenance finished")
		p.componentResults(x.Components)
		p.next("Check service health", "stacksmith", "doctor")
	case x.Action == "adopt":
		p.title(x.Host + p.sep() + "Saved and verified " + taskName(x.Action, x.Target))
		p.next("Check health and access", "sudo", installedCLI, "doctor")
	default:
		p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " " + x.Status)
		p.followReceipt(x, o)
	}
}

func (p printer) followReceipt(x control.Receipt, o options) {
	switch {
	case x.Action == "init" || x.Action == "join":
		p.bootstrapReceipt(x, o)
	case x.Action == "upgrade":
		p.componentResults(x.Components)
		p.text("Other hosts, apps and maintenance schedules are unchanged.")
		p.next("Check health and access", o.command("doctor")...)
	case x.Action == "backup" || x.Action == "restore" || x.Action == "recover" || x.Action == "egress":
		p.protectionReceipt(x)
	case x.Action == "uninstall":
		p.removalReceipt(x)
	case (x.Action == "maintenance" || x.Action == "update" && x.Target != "cli") && len(x.Components) > 0:
		p.componentResults(x.Components)
		p.next("Check health and access", o.command("doctor")...)
	case x.Action == "update" && x.Target == "cli":
		p.text("Previous executable")
		p.raw(x.Previous)
		p.text("Make new plans for any changes saved with the old version.")
		// The current process belongs to the replaced executable.
		p.title("Installed Stacksmith " + x.Tag)
		p.text("Check that your shell finds the new copy before using it.")
		if !p.guided {
			p.raw("stacksmith --version")
		}
		p.text("If the CLI cannot start")
		p.raw("sudo stacksmith-recover")
	case x.Action == "maintenance" && x.Target == "disable":
		p.text("Verified stacksmith-maintenance.timer is inactive, disabled at boot and has no next run.")
		p.text("A service already in progress can still finish. Review recovery before resuming. A missed run may start immediately.")
		if o.host == "" {
			p.next("Check the service and private journals", "sudo", installedCLI, "status")
		} else {
			p.next("Check the service and private journals", o.command("status")...)
		}
	case x.Action == "prepare":
		p.prepared(x, o)
	default:
		p.next("Check health and access", o.command("doctor")...)
	}
}

func (p printer) rollout(x rollout.Progress, o options) {
	action, advice := x.Guidance(time.Now())
	label := x.Status
	if x.Status == "approval-required" && action == "next" && !x.ReviewChanged {
		label = "batch expired"
	}
	if x.Scope == "" {
		p.title("Agent rollout" + p.sep() + label)
	} else {
		if x.Scope != "matched" {
			label = "scope " + x.Scope
		}
		p.title("Saved Agent rollout" + p.sep() + label)
		if safeInventoryPath(o.inventory) {
			p.text("Selected inventory")
			p.raw(o.inventory)
		}
		if x.Scope == "matched" {
			p.text("Inventory and protected settings match.")
		}
	}
	if x.Status == "idle" {
		p.text("No rollout saved. Confirm the server upgrade before choosing a canary.")
		return
	}
	if x.Pending != "" {
		p.warn("Unconfirmed apply on " + x.Pending + ". Check that host and its journal before verifying. Never replay.")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if action == "" {
		p.warn(advice)
	}
	p.text("Server " + x.Version + p.sep() + "first Agent " + x.Canary)
	p.text(fmt.Sprintf("%d verified, %d in batch", len(x.Verified), len(x.Batch)))
	p.text(x.Impact)
	for _, b := range x.Batch {
		p.title(fmt.Sprintf("%s, endpoint %d", b.Host, b.Endpoint))
		p.text(b.PreviousImage + " to " + x.Version)
		if !b.Expires.IsZero() {
			p.field("Earlier review expires", b.Expires.UTC().Format("2 Jan, 15:04:05 UTC"))
		}
		if o.verbose || action == "" || x.Pending != "" {
			p.text("Host plan ID for " + b.Host)
			p.raw(b.PlanID)
		}
	}
	if o.verbose {
		for _, v := range x.Verified {
			p.text("Verified " + v.Host + p.sep() + "container ID")
			p.raw(v.ContainerID)
			p.text("Host plan ID")
			p.raw(v.PlanID)
		}
	} else if len(x.Batch)+len(x.Verified) > 0 {
		p.text("Use --verbose for host IDs and verified Agents.")
	}
	if action == "status" {
		p.text(advice)
	} else if strings.HasPrefix(action, "approve:") {
		p.warn("This command starts Agent replacements immediately. Use only after reviewing the whole batch.")
		p.next("Approve with the batch ID", o.command("rollout", action)...)
		p.next("To withdraw this batch on the coordinator without replacing Agents", o.command("rollout", "discard:"+x.Approval)...)
	} else if action != "" {
		p.next(advice, o.command("rollout", action)...)
		if discard, ok := strings.CutPrefix(x.Discard, "rollout discard:"); ok && action == "next" && plan.ValidID.MatchString(discard) {
			message := "Or withdraw the unused batch without contacting any Agents"
			if x.Status == "verified" {
				message = "Or stop this rollout without contacting any Agents. Verified Agents stay in place"
			}
			p.next(message, o.command("rollout", "discard:"+discard)...)
		}
	}
}
