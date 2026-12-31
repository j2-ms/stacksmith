package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	case fleet.Inventory:
		// Preserve a reusable inventory even without --json.
		enc := json.NewEncoder(p.out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(x)
	case []fleet.Result:
		p.fleet(x, o)
	case discovery.Snapshot:
		p.snapshot(x, o, code)
		if x.OS != "" && x.OS != "linux" {
			p.next("See how to inspect a host", "stacksmith", "inspect", "--help")
			return
		}
		p.followUp(o)
	case report:
		p.health(x, o)
	case base.Readiness:
		p.readiness(x, o.verbose)
	case brief:
		p.brief(x, o.verbose)
		p.followUp(o)
	case []catalog.Entry:
		p.catalogue(x, o, "")
	case catalog.Preparation:
		p.preparation(x)
	case plan.Plan:
		p.review(x, o)
	case control.Receipt:
		p.receipt(x, o)
	case control.WorkReport:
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
	p.failure(o, err)
	// Only a local CLI receipt establishes that the helper was prepared.
	// The new CLI might not start, even when the final journal write fails.
	if r.Action == "update" && r.Target == "cli" {
		p.text("Check this host offline before running Stacksmith again")
		p.raw("sudo stacksmith-recover")
	}
}

func (p printer) failure(o options, err error) {
	topic := helpTopic(o.args)
	title := "Stacksmith"
	if topics[topic].usage != "" {
		title += " " + topic
	}
	p.warn(title + p.sep() + "Request failed")
	switch {
	case errors.Is(err, cliupdate.ErrReleaseSyntax):
		p.text("Supply a stable tag and its independently approved 40-character commit SHA together. Replace vX.Y.Z and SHA in this preview.")
		p.next("Preview the specific CLI release", "stacksmith", "update", "cli", "--tag", "vX.Y.Z", "--commit", "SHA", "--plan")
		return
	case errors.Is(err, errAmbiguousUpdate):
		if o.all {
			p.text("No fleet-wide update started. Choose one inventory host for a routine service preview. Update the CLI locally on each host.")
			return
		}
		if o.host != "" {
			p.text("No remote update started. Update Stacksmith locally on the intended host. For routine maintenance, request a named service preview.")
			if safeInventoryPath(o.inventory) && validArgument(o.host) {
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
		return
	}
	if failure, ok := errors.AsType[*discovery.InspectionError](err); ok {
		p.text(failure.Error())
		return
	}
	if failure, ok := errors.AsType[inventoryError](err); ok {
		if safeInventoryPath(failure.path) {
			p.text(failure.problem + ". Check this inventory file")
			p.raw(failure.path)
		} else {
			p.text(failure.Error())
		}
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
		p.text("Interrupted.")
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
	case errors.Is(err, catalog.ErrAmbiguous) && len(o.args) > 1:
		p.text("Compare the sources, then pass just one --catalog path.")
		p.next("Find the sources", withRoots(o.command("catalog", "search", o.args[len(o.args)-1]), o.roots)...)
	case len(o.args) > 0 && topics[helpTopic(o.args)].usage != "":
		p.next("Review usage", append([]string{"stacksmith"}, append(strings.Fields(helpTopic(o.args)), "--help")...)...)
	default:
		p.next("See available commands", "stacksmith", "--help")
	}
}

func (p printer) catalogue(entries []catalog.Entry, o options, query string) {
	title := fmt.Sprintf("%d apps", len(entries))
	if len(entries) == 1 {
		title = "1 app"
	}
	if query != "" {
		title += p.sep() + query
	}
	p.title(title)
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.ID]++
	}
	for i, e := range entries {
		line := e.ID + p.sep() + e.Name + p.sep() + e.Access
		if p.guided {
			line = fmt.Sprintf("%d  %s", i+1, line)
		}
		p.text(line)
		if counts[e.ID] > 1 || o.verbose || len(o.roots) > 1 {
			p.raw(e.Root)
		}
		if !p.guided && counts[e.ID] > 1 && o.host == "" {
			p.command("stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
		}
	}
	if p.guided {
		if len(entries) == 0 {
			p.text("No matching apps. Check the source or search again.")
		}
		if query != "" {
			p.text("Type * for all apps.")
		}
		return
	}
	if len(entries) == 0 {
		p.text("Check the catalogue directory and search term.")
	} else if slices.ContainsFunc(entries, func(e catalog.Entry) bool { return counts[e.ID] > 1 }) {
		p.text("Duplicate app IDs. Select one reviewed source with --catalog.")
	} else if o.host == "" {
		p.next("Choose an app ID to see its inputs", "stacksmith", "secrets", "list", "--help")
	}
}

func (p printer) preparation(x catalog.Preparation) {
	p.title(x.Entry.Name + p.sep() + x.Entry.Access)
	switch x.FileStatus {
	case catalog.FilesNone:
		p.text("No managed files declared.")
	case catalog.FilesProposed:
		p.text("Catalogue only. Host files unchecked.")
	case catalog.FilesVerified:
		p.text("Managed files verified.")
	default:
		p.warn("File checks unconfirmed.")
	}
	p.text("Source and Compose file")
	p.raw(x.Entry.Root)
	p.raw(x.Entry.ComposePath)
	if len(x.Entry.Requires) > 0 {
		p.text("Needs " + strings.Join(x.Entry.Requires, ", "))
	}
	if len(x.Inputs) > 0 {
		p.text("Operator inputs (values unchecked)")
		p.text(strings.Join(x.Inputs, ", "))
	}
	if len(x.Secrets) > 0 {
		p.text("Generated secret names")
		p.text(strings.Join(x.Secrets, ", "))
	}
	if len(x.DirectoryVariables) > 0 {
		p.text("Directory variables")
		for _, d := range x.DirectoryVariables {
			p.text(fmt.Sprintf("%s%sowner %d:%d (0700)", d.Variable, p.sep(), d.UID, d.GID))
			p.raw(d.Path)
		}
	} else if len(x.Directories) > 0 {
		p.text("Directory paths. This CLI did not report variable names or owners.")
		for _, target := range x.Directories {
			p.raw(target)
		}
	}
	if x.Handoff != "" {
		if x.FileStatus == catalog.FilesVerified {
			p.text("Verified private handoff (0600)")
		} else {
			p.text("Proposed private handoff (0600)")
		}
		p.raw(x.Handoff)
	}
	if len(x.Secrets)+len(x.Inputs)+len(x.Directories) == 0 {
		p.text("No variables declared. Check the application guide.")
	}
	p.text("Deployment and runtime health unchecked.")
	p.text("Recovery" + p.sep() + x.Entry.Backup)
}

// Impact descriptions can contain absolute paths or long digests. Keep
// these on their own logical lines even in a narrow terminal.
func (p printer) detail(s string) {
	if strings.Contains(s, "\n") {
		for _, line := range strings.Split(s, "\n") {
			if line == "sudo stacksmith-recover" {
				p.raw(line)
			} else {
				p.detail(line)
			}
		}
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
		if !strings.HasPrefix(word, "/") && !plan.ValidID.MatchString(word) {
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
	} else {
		p.text("No backup required by this plan")
	}
	section("Recovery", []string{i.Recovery})
	if r.Action == "update" && r.Target == "cli" && strings.Contains(i.Recovery, "\nsudo stacksmith-recover\n") {
		p.text("Save the review privately off this host before approval")
		p.raw("sudo stacksmith-recover export")
	}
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
			return "Docker socket filter installation"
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
		if target == "cli" {
			return "Stacksmith removal"
		}
	case "backup":
		return "backup of " + target
	case "restore", "recover":
		return "recovery staging for " + target
	}
	return strings.TrimSpace(action + " " + target)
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
	if x.Impact.BackupRequired {
		p.warn("Verified backup required")
	}
	for _, line := range lines {
		p.detail(line)
	}
	if r.ChangesCLI() && r.Action == "update" {
		p.title("Single-use plan ID")
		p.raw(x.ID)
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
	p.title("Single-use plan ID")
	p.raw(x.ID)
	remaining := p.expiry(x.Expires)
	if p.guided {
		return
	}
	if plan.ValidID.MatchString(x.ID) && remaining > 0 {
		if o.host == "" && !(x.Request.Action == "maintenance" && strings.HasPrefix(x.Request.Target, "agent-v")) {
			p.next("To recheck this plan and decide later on this host", installedCLI, "resume")
		}
		p.next("Review the changes above. If you are authorized and ready, run this command to start the change on "+x.Host+". Stacksmith will not ask again.", o.command("apply", "--plan", x.ID)...)
	} else {
		p.warn("Plan invalid or expired. Review a fresh plan.")
	}
}

func timeLeft(expires time.Time) string {
	left := time.Until(expires)
	switch {
	case left <= 0:
		return "Expired"
	case left < time.Second:
		return "Less than 1 sec left"
	case left < time.Minute:
		return fmt.Sprintf("%d sec left", left/time.Second)
	default:
		return fmt.Sprintf("%d min %d sec left", left/time.Minute, left/time.Second%60)
	}
}

func (p printer) expiry(expires time.Time) time.Duration {
	remaining := time.Until(expires)
	p.text("Expires " + expires.UTC().Format("2 Jan 2006 at 15:04:05 UTC"))
	if remaining > 0 {
		p.text(fmt.Sprintf("Time left to decide%s%d min %d sec", p.sep(), int(remaining/time.Minute), int(remaining/time.Second)%60))
	} else {
		p.warn("This plan expired. Review a new plan before continuing.")
	}
	return remaining
}

func (p printer) componentResults(items []maintenance.Result) {
	for _, item := range items {
		name := map[string]string{"portainer": "Portainer Server", "agent": "Portainer Agent", "traefik": "Traefik"}[item.Component]
		p.text(name + p.sep() + item.Status)
	}
}

func (p printer) receipt(x control.Receipt, o options) {
	p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " " + x.Status)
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
	case x.Action == "join" || x.Action == "init" && (x.Target == "server" || x.Target == "combined"):
		p.bootstrapReceipt(x, o)
	case x.Action == "update" && x.Target == "cli":
		p.title(x.Host + p.sep() + "Installed Stacksmith " + x.Tag)
		p.text("Services and timers were left alone. Other saved changes need new plans.")
		p.text("Check which version your shell runs")
		p.raw("stacksmith --version")
	case x.Action == "uninstall" && x.Target == "cli":
		p.title(x.Host + p.sep() + "Removed the CLI only.")
		p.text("Services, settings and backups remain.")
		p.next("Check for other copies", "type", "-a", "stacksmith")
	case x.Action == "upgrade" && maintenance.ValidResults(x.Components) &&
		!slices.ContainsFunc(x.Components, func(c maintenance.Result) bool { return c.Status != "current" }):
		p.title(x.Host + p.sep() + "Managed services are current")
		p.followReceipt(x, o)
	case x.Action == "maintenance" && x.Target == "disable":
		p.title(x.Host + p.sep() + "Scheduled maintenance is paused")
		p.text("No next run. The timer stays off at boot. Active work can still finish.")
		p.text("A missed run may start immediately when you resume.")
		p.next("Check jobs and recovery first", "sudo", installedCLI, "status")
	case x.Action == "adopt":
		p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " verified")
		p.next("Check health and access", o.command("doctor")...)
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
	case x.Action == "backup":
		p.text("Backup verified. Keep the recovery credentials and receipt safe.")
	case x.Action == "uninstall":
		p.text("Removed the CLI only. No services stopped. Retained state and backups are still on this host.")
		if p.guided {
			p.text("Check whether your shell still finds another copy of Stacksmith.")
		} else {
			p.next("Check for other copies", "type", "-a", "stacksmith")
		}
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
		p.text("Preparation complete. Deployment and runtime health are still unchecked.")
		if len(x.Catalogs) == 0 {
			p.text("Use the reviewed catalogue to check any managed files on that host.")
		} else {
			p.next("Check any managed files", withRoots([]string{"sudo", installedCLI, "verify", x.Target}, x.Catalogs)...)
		}
	default:
		p.next("Check health and access", o.command("doctor")...)
	}
}

func (p printer) rollout(x rollout.Progress, o options) {
	action, advice := x.Guidance(time.Now())
	label := x.Status
	if x.Status == "approval-required" && action == "next" {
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
	p.text("Server " + x.Version + p.sep() + "canary " + x.Canary)
	p.text(fmt.Sprintf("%d verified, %d in batch", len(x.Verified), len(x.Batch)))
	p.text(x.Impact)
	for _, b := range x.Batch {
		p.title(fmt.Sprintf("%s, endpoint %d", b.Host, b.Endpoint))
		p.text(b.PreviousImage + " to " + x.Version)
		p.text("Plan expires " + b.Expires.Format(time.RFC3339))
		p.raw(b.PlanID)
	}
	for _, v := range x.Verified {
		p.text("Verified " + v.Host)
		if o.verbose {
			p.raw(v.ContainerID)
			p.raw(v.PlanID)
		}
	}
	if action == "status" {
		p.text(advice)
	} else if action != "" {
		p.next(advice, o.command("rollout", action)...)
	}
}
