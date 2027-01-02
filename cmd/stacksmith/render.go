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
	"github.com/j2-ms/stacksmith/internal/filter"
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
			p.workstationAdvice(o)
			return
		}
		p.snapshotAdvice(x, o, code)
	case report:
		p.health(x, o)
	case base.Readiness:
		p.readiness(x, o.verbose)
	case brief:
		p.brief(x, o.verbose)
		if x.Checks["unverified"]["host.unsupported"] != 0 {
			p.workstationAdvice(o)
		} else {
			p.briefAdvice(x, o)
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
			item := x.Items[0]
			p.title(x.Host + p.sep() + "Review discarded")
			if item.Action == "uninstall" && item.Target == "purge" {
				p.text("No data erased.")
				p.retainedInventory(item.ID)
			} else {
				p.text("Kept your settings for " + savedTaskName(item) + ". Nothing started.")
			}
			return
		}
		detail := len(o.args) > 1
		// An explicit ID can be the operator's only review before approval.
		// Keep all effects for a live decision. For history, lead with the
		// actual outcome and leave the original proposal to --verbose.
		review := detail && len(x.Items) == 1 && x.Items[0].Status == "unused" && !x.Items[0].Checked(x.Host)
		p.workReport(x, detail, review || o.verbose)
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
	failure, attempted := errors.AsType[*control.ApplyError](err)
	if !attempted {
		p.failure(o, err)
		return
	}
	task := taskName(r.Action, r.Target)
	if task == "" {
		task = "change"
	}
	p.title(failure.Host + p.sep() + task + " stopped")
	p.componentResults(r.Components)
	detail := explanation(failure.Detail())
	p.detail(detail)
	if !strings.Contains(detail, "Do not replay") {
		p.text("Do not replay this change.")
	}
	p.checkOutcome(r, o.id)
}

// If the CLI itself might be gone or unstartable, leave a way to check
// without it. Never suggest resubmitting the interrupted request.
func (p printer) checkOutcome(r control.Receipt, id string) {
	if id == "" {
		id = r.ID
	}
	switch {
	case r.Action == "update" && r.Target == "cli":
		p.raw("sudo stacksmith-recover")
	case r.Action == "uninstall":
		p.offlineRemoval(r.Target, id)
	case plan.ValidID.MatchString(id):
		p.raw(sudoCLI + "work " + id)
	default:
		p.text("Check the host and operation journal before continuing.")
	}
}

// Used for a direct request, a guided task and rechecking saved work.
// After dispatch the operation result and recovery instructions take priority.
func (p printer) prerequisites(err error, verbose bool) bool {
	if _, attempted := errors.AsType[*control.ApplyError](err); attempted {
		return false
	}
	if blocked, ok := errors.AsType[*base.ReadinessError](err); ok {
		p.title("Installation blocked")
		p.readinessChecks(blocked.Report, verbose)
		return true
	}
	gap, ok := errors.AsType[*control.InventoryError](err)
	if !ok {
		return false
	}
	if gap.OS != "linux" {
		p.text("Run this task on the Linux host you want to manage.")
		return true
	}
	p.title(gap.Host + p.sep() + "Docker check incomplete")
	var causes []string
	for _, issue := range gap.Issues {
		if strings.HasPrefix(issue, "docker.") {
			if message := coverageGap(issue); message != "" && !slices.Contains(causes, message) {
				p.text(message)
				causes = append(causes, message)
			}
		}
	}
	if len(causes) == 0 {
		p.text("Cannot confirm which containers are present.")
	}
	if len(causes) == 1 && slices.Contains(gap.Issues, "docker.inventory-changed") {
		p.text("Wait for container changes to finish.")
	} else {
		p.text(dockerAccessAdvice)
		if verbose {
			p.raw("/var/run/docker.sock")
		}
	}
	if verbose && gap.Seen > 0 {
		p.text(containersSeen(gap.Seen))
	}
	if gap.RecoveryPending {
		p.warn("Maintenance recovery is unresolved. " + pendingMaintenanceAdvice)
	}
	p.next("Recheck the host", "sudo", installedCLI, "status")
	return true
}

func (p printer) failure(o options, err error) {
	// A terminal failure ends the guide. The next command belongs in
	// the shell even if the task started in a menu.
	p.guided = false
	if p.filterProblem(err) || p.localBlocker(o, err) || p.prerequisites(err, o.verbose) {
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
	task := args
	if len(args) > 1 && args[0] == "plan" {
		task = args[1:]
		if args[1] != "plan" && isChange(args[1]) {
			usage = "plan " + topic
		} else {
			usage = "plan"
		}
	}
	_, known := topics[topic]
	if flag, ok := errors.AsType[duplicateOption](err); ok {
		// Neither of two conflicting selections can stand in for both.
		p.text("Use " + string(flag) + " only once.")
		return
	}
	if topic == "socket-filter" && (errors.Is(err, filter.ErrActivation) || errors.Is(err, errInventorySelection) || errors.Is(err, errPlanOnly)) {
		p.text("Only systemd starts the Docker socket filter. To review installation on the Linux host")
		p.raw(sudoCLI + "init filter --plan")
		return
	}
	if suggested := correction(args); suggested != "" {
		p.text("Check the spelling. No command was run.")
		if len(args) > 1 && args[0] == "plan" && suggested != "plan" && isChange(strings.Fields(suggested)[0]) {
			suggested = "plan " + suggested
		}
		p.suggestHelp(o, "Did you mean this task?", suggested)
		return
	}
	releaseOption := errors.Is(err, cliupdate.ErrReleaseSyntax) || errors.Is(err, cliupdate.ErrCandidateSyntax)
	switch {
	case topic == "update" && len(task) > 1 && (releaseOption || o.args[0] == "help") && cliupdate.ValidateTag(task[1]) != nil:
		p.text("Choose update cli for Stacksmith or update server for Portainer Server.")
		if task[1] == "services" && o.host == "" && !o.all && !o.customInventory() {
			p.text("To preview upgrades for all managed services on the Linux host")
			p.raw("stacksmith upgrade --plan")
		}
		return
	case (topic == "update server" || topic == "maintenance update-server") && releaseOption:
		p.text("Portainer Server uses the installed service updater. It accepts no CLI release options.")
		command, target, _ := strings.Cut(topic, " ")
		if o.validHelpSelection() {
			p.next("Preview Portainer Server maintenance on the selection", o.command("plan", command, target)...)
		} else if o.host == "" && !o.all && o.customInventory() {
			p.chooseInventoryHost(o, topic)
		} else if o.host == "" && !o.all {
			p.title("Preview Portainer Server maintenance on the Linux host")
			p.linuxExample(false, command, target, "--plan")
		}
		return
	case p.scopeFailure(o, task, err):
		return
	case errors.Is(err, errComponentOrder):
		p.text("Use --component after adopt.")
		return
	case errors.Is(err, errReconciledID):
		p.text("Use --reconciled once per full plan ID.")
		return
	case errors.Is(err, errApplyID), errors.Is(err, errApplyUsage):
		if errors.Is(err, errApplyID) {
			p.text("Copy the full 64-character plan ID from the original review.")
		} else {
			p.text("Use apply --plan ID on one host.")
		}
		p.text("Applying starts the change immediately.")
		p.suggestHelp(o, "Usage", "apply")
		return
	case releaseOption && topic != "update cli" && topic != "update":
		p.text("Only update cli accepts --tag, --commit or --candidate.")
		return
	case errors.Is(err, cliupdate.ErrCandidateSyntax):
		p.text("Name one published prerelease without --tag or --commit.")
		p.raw("stacksmith update cli --candidate vX.Y.Z --plan")
		return
	case errors.Is(err, cliupdate.ErrReleaseSyntax):
		tag := "vX.Y.Z"
		if !o.candidate && o.host == "" && !o.all && !o.customInventory() && len(o.tag) <= 64 && cliupdate.ValidateTag(o.tag) == nil {
			tag = o.tag
			p.text("Replace SHA with the independently approved 40-character commit for this tag.")
		} else {
			p.text("Supply a stable tag and its independently approved 40-character commit SHA together.")
		}
		p.raw("stacksmith update cli --tag " + tag + " --commit SHA --plan")
		return
	case errors.Is(err, errAmbiguousUpdate):
		if o.all || o.host != "" {
			p.text("No remote update started. Update the CLI locally on each intended host.")
			if o.validHelpSelection() {
				p.next("Preview routine service maintenance", o.command("plan", "update")...)
			}
			return
		}
		p.text("Choose what to update. Bare update is for the installed CLI in a local terminal. For scripts, use one of these explicit previews as an administrator.")
		p.next("Preview the Stacksmith update", "sudo", installedCLI, "update", "cli", "--plan")
		p.next("Preview routine service maintenance", "sudo", installedCLI, "plan", "update")
		return
	}
	if _, ok := errors.AsType[*control.ApplyError](err); ok {
		p.applyFailure(o, control.Receipt{}, err)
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
	if errors.Is(err, cliupdate.ErrRecoverySetup) || errors.Is(err, plan.ErrChanged) {
		p.detail(err.Error())
		return
	}
	if errors.Is(err, cliupdate.ErrInstallation) {
		p.text(explanation(strings.Replace(err.Error(), " Check which copy runs.", "", 1)))
		p.heading("Check which copy runs on this Linux host")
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
	if _, review := errors.AsType[rollout.ReviewError](err); review || errors.Is(err, errRolloutPending) {
		p.text(explanation(err.Error()))
		if safeInventoryPath(o.inventory) {
			p.next("Review coordinator progress", o.command("rollout", "status")...)
		}
		return
	}
	if errors.Is(err, context.Canceled) {
		if o.requestedUpdate {
			p.text("Update interrupted before replacement. Check the original host offline.")
			p.raw("sudo stacksmith-recover")
		} else if o.localPreview() {
			p.interruptedSession("", o)
		} else if topic == "export" {
			p.text("Interrupted. No inventory proposal was created. Keep the existing file.")
		} else {
			p.text("Interrupted.")
		}
		return
	}
	if message, ok := strings.CutSuffix(err.Error(), " "+recovery.ProvisionGuide); ok {
		p.detail(message)
		p.raw(recovery.ProvisionGuide)
		return
	}
	if p.applicationError(o, err) {
		return
	}
	// Machine errors include inline help for scripts. In a terminal the
	// copyable command below can keep the selected executable and scope.
	message := strings.TrimSuffix(err.Error(), "; see --help")
	message = strings.TrimSuffix(message, " See stacksmith plan --help.")
	removing := topic == "uninstall" || strings.HasPrefix(topic, "uninstall ")
	if removing || clean(message) == message && (strings.Contains(message, "/etc/stacksmith") ||
		strings.Contains(message, "/usr/local/bin") || strings.Contains(message, "/usr/bin/python3") ||
		strings.Contains(message, "/var/lib/stacksmith") || strings.Contains(message, "/srv/iron-proxy")) {
		p.detail(explanation(message))
	} else {
		p.text(explanation(message))
	}
	if removing {
		if _, blocked := errors.AsType[progress.Failure](err); blocked {
			p.next("Check removal without saving a plan", "sudo", installedCLI, "work", "removal")
			return
		}
	}
	noTask := len(o.args) == 0 || slices.Equal(o.args, []string{"help"})
	switch {
	case noTask && message != "unknown option":
		// A known flag with a missing value or specific correction
		// doesn't need a trip through the entire command index.
		return
	case !known || noTask:
		p.next("See all commands", "stacksmith", "--help", "--verbose")
	case o.args[0] == "help" || usageHint(message):
		p.suggestHelp(o, "Usage", usage)
	}
}

// An operational failure already names the blocker. Offer syntax help for
// incomplete requests without adding a generic footer to every diagnosis.
func usageHint(message string) bool {
	switch message {
	case "unknown option", "unexpected target", "unexpected additional arguments", "Only host changes can be previewed.":
		return true
	}
	for _, prefix := range []string{
		"expected catalog ", "expected the full ",
		"use a stable ", "use work ", "use work,", "use rollout ", "use secrets ",
	} {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}
	return false
}

var evidenceID = regexp.MustCompile(`^([a-f0-9]{40}|(sha256:)?[a-f0-9]{64})$`)
var inputName = regexp.MustCompile(`^[A-Z_][A-Z_0-9]*$`)

// Only strip sentence punctuation from known values embedded in prose.
// A selected path or URL can legitimately end with a period.
func reviewLiteral(word string) (string, bool) {
	value := strings.TrimRight(word, ".,")
	if evidenceID.MatchString(value) {
		return value, true
	}
	if strings.HasPrefix(word, "/") {
		switch value {
		case "/var/lib/stacksmith-maintenance", "/etc/stacksmith-maintenance.json", "/srv/iron-proxy",
			"/usr/local/bin", "/usr/local/bin/stacksmith", "/usr/local/bin/stacksmith-recover", "/usr/bin/python3",
			"/root", "/var/lib/stacksmith/plans", "/etc/stacksmith", "/etc/stacksmith/bootstrap.yml", "/etc/stacksmith/agent-secret", "/etc/stacksmith/cloudflare-token",
			"/etc/stacksmith/status-url", "/etc/stacksmith/core", "/etc/stacksmith/rollout.json", "/etc/stacksmith/rollout-key":
			return value, true
		}
		if strings.HasPrefix(value, "/etc/stacksmith/recovery/") &&
			(strings.HasSuffix(value, ".json") || strings.HasSuffix(value, ".api-key") || strings.HasSuffix(value, ".password")) {
			return value, true
		}
		return word, true
	}
	return word, strings.HasPrefix(word, "https://") || strings.HasPrefix(word, "IRON_PROXY_") && strings.Contains(word, "=")
}

const incompleteUpdateWarning = "Earlier work may be incomplete. Check stacksmith work before updating."

// Impact descriptions can contain absolute paths or long digests. Keep
// these on their own logical lines even in a narrow terminal.
func (p printer) detail(s string) {
	if s == incompleteUpdateWarning {
		p.text("Earlier work may be incomplete. Check before updating")
		p.raw(sudoCLI + "work")
		return
	}
	if strings.Contains(s, "\n") {
		for _, line := range strings.Split(s, "\n") {
			p.detail(line)
		}
		return
	}
	// Old plans and the public JSON contract use the original wording.
	if path, ok := strings.CutPrefix(s, "Verified existing private handoff /"); ok {
		p.text("Existing private settings file verified")
		p.raw("/" + path)
		return
	}
	if names, ok := strings.CutPrefix(s, "Supply privately in Portainer "); ok {
		p.operatorInputs(strings.Split(names, ", "))
		return
	}
	// Keep copyable, locally supplied commands on one logical line.
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "IRON_PROXY_") || s == sudoCLI+"work" || s == "sudo stacksmith-recover" || s == "sudo stacksmith-recover export" || s == "sudo stacksmith egress verify --plan" {
		p.raw(s)
		return
	}
	words := strings.Fields(s)
	start := 0
	for i, word := range words {
		if word == "/api/status" && i > start && words[i-1] == "GET" {
			// The endpoint is part of the sentence, not a file to copy.
			continue
		}
		value, literal := reviewLiteral(word)
		if name := strings.TrimSuffix(word, ","); len(name) > p.width && inputName.MatchString(name) {
			value, literal = name, true
		}
		if !literal {
			continue
		}
		if i > start {
			p.text(strings.Join(words[start:i], " "))
		}
		p.raw(value)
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
	if len(roots) == 1 {
		p.text("Catalogue")
	} else if len(roots) > 1 {
		p.text("Catalogues checked")
	}
	for _, root := range roots {
		p.raw(root)
	}
}

// Older and current CLI reviews can include the same offline command in
// both Changes and Recovery. Keep one check, with both reasons for using
// it. Never edit the recorded proposal or guess at unfamiliar wording.
func cliRecoveryAdvice(i plan.Impact, shown bool) plan.Impact {
	const callers = "The Docker filter, observer and other jobs use the candidate on their next CLI call."
	if slices.Contains(i.Verification, callers+" Check those callers again after rollback.") {
		if n := slices.Index(i.Changes, callers); n >= 0 {
			i.Changes = slices.Concat(i.Changes[:n], i.Changes[n+1:])
		}
	}
	const check = "\nsudo stacksmith-recover\n"
	before, restore, ok := strings.Cut(i.Recovery, check)
	start := strings.LastIndexByte(before, '\n') + 1
	prefix, label := before[:start], before[start:]
	if !ok || label != "Check offline after a disconnect" && label != "Check even if the candidate cannot start" {
		return i
	}
	for n, line := range i.Changes {
		if line == "After a disconnect, check this host offline" && n+1 < len(i.Changes) && i.Changes[n+1] == "sudo stacksmith-recover" {
			i.Changes = slices.Concat(i.Changes[:n], i.Changes[n+2:])
			if label == "Check even if the candidate cannot start" {
				i.Recovery = prefix + "Check after a disconnect or if the candidate cannot start" + check + restore
			}
			break
		}
	}
	if shown {
		i.Recovery = prefix + restore
	}
	return i
}

func (p printer) impact(r plan.Request, i plan.Impact, offlineShown bool) {
	if r.Action == "update" && r.Target == "cli" {
		i = cliRecoveryAdvice(i, offlineShown)
	}
	// A saved or remote plan names the same file in two sections. Only
	// combine the known pair. Leave other paths and the record intact.
	if r.Action == "prepare" && appID.MatchString(r.Target) {
		path := catalog.ServiceBase + "/" + r.Target + "/secrets.env"
		save := slices.Index(i.Changes, "Save private Portainer handoff "+path+" (0600)")
		check := slices.Index(i.Verification, "After apply, verify the private handoff "+path)
		if save >= 0 && check >= 0 {
			i.Changes = slices.Clone(i.Changes)
			i.Changes[save] = "Save private settings (0600)\n" + path
			i.Verification = slices.Clone(i.Verification)
			i.Verification[check] = "Check the private settings file after applying."
		}
	}
	p.planSources(r.Config, r.Catalogs)
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		p.heading(title)
		for _, item := range items {
			p.detail(item)
		}
	}
	section("Changes", i.Changes)
	section("Preserved", i.Preserves)
	section("Restarts", i.Restarts)
	if i.Downtime != "" {
		p.field("Downtime", i.Downtime)
	}
	if i.BackupRequired {
		p.warn("Verified backup required")
	}
	if i.Recovery != "" {
		section("Recovery", []string{i.Recovery})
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
		if v, ok := strings.CutPrefix(target, "agent-v"); ok {
			return "Portainer Agent update to " + v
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
	case "egress":
		if len(lines) > 0 {
			task, lines = lines[0], lines[1:]
		}
	case "uninstall":
		task = "Service removal"
	}
	p.title(x.Host + p.sep() + task)
	p.planSources(x.Request.Config, x.Request.Catalogs)
	for _, line := range lines {
		p.detail(line)
	}
	if verbose {
		p.reviewChecks(x)
	}
}

// Extras should answer a diagnostic question. The exact record is available
// through details or work, even for an uninstalled or older recovery tool.
func (p printer) reviewChecks(x plan.Plan) {
	r := x.Request
	switch {
	case r.Action == "update" && r.Target == "cli":
		p.text("Signed release verified for the installed platform.")
		p.raw(cliupdate.InstalledPath)
		if r.PublishedStable {
			p.text("Published commit")
			p.raw(r.Commit)
		}
	case r.Action == "prepare":
		p.text("Checked the app descriptor, Compose file and input template.")
	case r.Action == "uninstall":
		p.text("Checked local dependencies and saved work.")
		if r.Target == "all" || r.Target == "purge" {
			p.text("CLI to remove")
			p.raw(cliupdate.InstalledPath)
		}
	default:
		if checks := x.Impact.ReviewChecks(); len(checks) > 0 {
			p.heading("Checks")
			for _, item := range checks {
				p.detail(item)
			}
		}
	}
}

func (p printer) shortReview(x plan.Plan, lines []string) {
	r := x.Request
	if r.Action == "uninstall" {
		p.removalReview(x, lines)
		return
	}
	title := "Review " + taskName(r.Action, r.Target)
	if r.Action == "update" && r.Target == "cli" {
		title = "Stacksmith " + version + " to " + r.Tag
	}
	p.title(x.Host + p.sep() + title)
	p.planSources(r.Config, r.Catalogs)
	for _, line := range lines {
		p.detail(line)
	}
}

// Only details asks for the complete evidence. Keep it available even if
// --verbose was requested. Never turn a detail view into an apply command.
func (p printer) evidence(x plan.Plan) {
	p.title(x.Host + p.sep() + "Review " + taskName(x.Request.Action, x.Request.Target))
	if x.Request.Action == "init" && (x.Request.Target == "server" || x.Request.Target == "combined") {
		p.text("Services have not started.")
	}
	p.impact(x.Request, x.Impact, false)
	// For a reconciled removal the earlier IDs belong to interruptions.
	// Keep the new one only in the action command, if the user defers.
	if p.guided && len(x.Request.Reconciled) == 0 {
		p.heading("Single-use plan ID")
		p.raw(x.ID)
	}
	if !x.Expires.IsZero() {
		p.field("Earlier review expires", x.Expires.UTC().Format("2 Jan 2006 at 15:04:05 UTC"))
	}
}

// A preview and a question describe the same consequences. Only a fresh
// local planner supplies a compact account. Read remote and unrecognized
// proposals in full, without trusting them to summarize their own scope.
func (p printer) proposal(x plan.Plan, o options) (full bool) {
	r := x.Request
	switch {
	case o.host == "" && (r.Action == "init" && (r.Target == "server" || r.Target == "combined") || r.Action == "join"):
		p.installReview(x)
	case o.host == "" && len(x.Impact.Review()) != 0:
		p.shortReview(x, x.Impact.Review())
	default:
		p.evidence(x)
		return true
	}
	if o.verbose {
		p.reviewChecks(x)
	}
	return false
}

func (p printer) review(x plan.Plan, o options) {
	if lines := x.Impact.Result(); len(lines) != 0 && o.host == "" && !o.all && x.Matches(x.ID) && x.Current(time.Now()) {
		p.unchanged(x, lines, o.verbose)
		return
	}
	// The erasure preview identifies itself beside the permanent warning.
	erasure := x.Request.Action == "uninstall" && x.Request.Target == "purge"
	if !p.guided && o.host == "" && !(erasure && len(x.Impact.Review()) != 0) {
		p.text("Preview only. Nothing started.")
		if x.Request.Action != "join" && x.Request.Action != "init" {
			p.raw("")
		}
	}
	p.proposal(x, o)
	if p.guided {
		return
	}
	if !x.Matches(x.ID) || !x.Current(time.Now()) {
		p.warn("This review is invalid or expired. Run the original command again.")
		return
	}
	if erasure {
		p.erasureDecision(x, o)
		return
	}
	if o.host != "" && len(x.Impact.Changes) == 0 && len(x.Impact.Restarts) == 0 && !x.Impact.BackupRequired {
		if x.Request.Action == "init" && x.Request.Target == "filter" {
			p.next("Test the socket on "+x.Host+" without another question. Its service may start", o.command("apply", "--plan", x.ID)...)
			return
		}
		// A remote plan does not carry local evidence of completion.
		// Neither assume success nor suggest starting unspecified work.
		p.text("No changes listed. Check the saved review on " + o.host + " before deciding")
		p.raw(sudoCLI + "work " + x.ID)
		return
	}
	if o.host == "" && len(x.Request.Reconciled) == 0 && !(x.Request.Action == "maintenance" && strings.HasPrefix(x.Request.Target, "agent-v")) {
		p.next("Review again or decide later", installedCLI, "resume")
	}
	p.next("Start now on "+x.Host+" without another question", o.command("apply", "--plan", x.ID)...)
}

func (p printer) componentResults(items []maintenance.Result) {
	for _, item := range items {
		name := map[string]string{"portainer": "Portainer Server", "agent": "Portainer Agent", "traefik": "Traefik"}[item.Component]
		p.field(name, item.Summary())
	}
}

func (p printer) receipt(x control.Receipt, o options) {
	if x.Status == "applied" {
		p.success(x, o)
		return
	}
	p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " unconfirmed")
	p.componentResults(x.Components)
	p.warn("Check the host and operation journal. Do not replay this change.")
	if plan.ValidID.MatchString(x.ID) {
		p.raw(x.ID)
	}
}

// A successful apply has one outcome, whether started by command, menu or
// saved review. Only suggest a follow-up if something remains to be done.
func (p printer) success(x control.Receipt, o options) {
	switch {
	case x.Action == "join" || x.Action == "init":
		p.bootstrapReceipt(x, o)
	case x.Action == "update" && x.Target == "cli":
		result := "Stacksmith " + x.Tag + " installed."
		if x.RecoveryToolChanged {
			result += " Offline recovery ready."
		}
		p.title(result)
		if o.verbose {
			p.text("Version and file verified on " + x.Host)
			p.raw(cliupdate.InstalledPath)
			p.text("Offline recovery")
			p.raw("sudo stacksmith-recover")
		}
	case x.Action == "uninstall":
		p.removalReceipt(x, o.verbose)
	case x.Action == "upgrade" || x.Action == "update" || x.Action == "maintenance" && (x.Target == "update" || x.Target == "update-server" || strings.HasPrefix(x.Target, "agent-v")):
		title := "Service upgrade complete"
		switch {
		case x.Action == "upgrade" && maintenance.ValidResults(x.Components) && !slices.ContainsFunc(x.Components, func(c maintenance.Result) bool { return c.Status != "current" }):
			title = "Managed services are current"
		case x.Target == "server" || x.Target == "update-server":
			title = "Portainer Server update check finished"
		case x.Action != "upgrade":
			title = "Routine maintenance finished"
		}
		p.title(x.Host + p.sep() + title)
		p.componentResults(x.Components)
		if slices.ContainsFunc(x.Components, func(c maintenance.Result) bool { return c.Component == "agent" && c.Status != "current" }) {
			p.text("Confirm the Agent connection in Portainer.")
		}
	case x.Action == "maintenance" && x.Target == "disable":
		p.title(x.Host + p.sep() + "Scheduled maintenance is paused")
		p.text("Disabled at boot with no next run. Active work can still finish.")
		p.text("A missed run may start immediately when you resume.")
	case x.Action == "maintenance" && x.Target == "install":
		p.title(x.Host + p.sep() + "Updater installed. Scheduling is off.")
		if o.host != "" {
			p.next("Check the schedule on "+o.host, o.command("status")...)
		} else {
			p.next("Review the schedule", "stacksmith", "maintenance")
		}
	case x.Action == "maintenance" && x.Target == "enable":
		p.title(x.Host + p.sep() + "Scheduled maintenance enabled")
		p.next("Check active work and the next run", o.command("status")...)
	case x.Action == "adopt":
		if o.host != "" || x.NoChangesNeeded {
			// The remote receipt does not say which baselines already matched.
			p.title(x.Host + p.sep() + "Verified " + taskName(x.Action, x.Target))
		} else {
			p.title(x.Host + p.sep() + "Saved and verified " + taskName(x.Action, x.Target))
		}
	case x.Action == "prepare":
		if x.Application == nil {
			p.title(x.Host + p.sep() + "Preparation complete for " + x.Target)
		} else {
			p.title(x.Host + p.sep() + x.Target)
		}
		p.prepared(x, o)
	case x.Action == "backup" || x.Action == "recover" || x.Action == "restore" || x.Action == "egress":
		p.protectionReceipt(x, o.verbose)
		if o.host != "" && x.Host == o.host && plan.ValidID.MatchString(o.id) && x.ID == o.id && x.Action != "egress" {
			p.text("Find the private record on " + o.host)
			p.raw(sudoCLI + "work " + o.id)
		}
	default:
		p.title(x.Host + p.sep() + taskName(x.Action, x.Target) + " complete")
	}
}

func (p printer) rollout(x rollout.Progress, o options) {
	if x.Status == "idle" {
		p.title("No Agent rollout saved")
		p.text("Confirm the Portainer Server upgrade before choosing the first Agent.")
		return
	}
	// Recompute the decision from the checked record. A saved Next value
	// may predate an interruption, a different selection or an expiry.
	action, advice := x.Guidance(time.Now())
	p.title(rolloutTitle(x, action))
	if x.Pending != "" {
		p.warn("Change unconfirmed on " + x.Pending + ". Do not repeat it.")
		p.text("Check saved work and the journal on the original Agent host first.")
		if len(x.Batch) > 0 && x.Batch[0].Host == x.Pending && plan.ValidID.MatchString(x.Batch[0].PlanID) {
			p.raw(sudoCLI + "work " + x.Batch[0].PlanID)
		}
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if x.Scope != "" && safeInventoryPath(o.inventory) {
		p.text("Selected inventory")
		p.raw(o.inventory)
	}
	switch x.Scope {
	case "matched":
		p.text("Inventory and settings match. No hosts contacted.")
	case "unknown":
		p.warn("Check the selected inventory and these protected settings before acting.")
		p.raw("/etc/stacksmith/rollout.json")
	case "mismatch":
		p.warn("Select the original inventory and check the Portainer environment settings before acting.")
		p.raw("/etc/stacksmith/rollout.json")
	}
	if action == "" && (x.Scope == "" || x.Scope == "matched") {
		p.warn(advice)
	}
	if x.Version != "" {
		if strings.HasPrefix(action, "approve:") {
			p.field("Match Agents to Server version", x.Version)
		} else {
			p.field("Portainer Server version", x.Version)
		}
	}
	if strings.HasPrefix(action, "approve:") {
		p.text(x.Impact)
	}
	p.rolloutHosts(x, o.verbose, action == "")
	if action != "" {
		p.rolloutAction(x, o, action)
	}
}
