package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// Keep private history local even when the caller supplies fleet options.
func work(ctx context.Context, o options) (any, int, error) {
	discard := len(o.args) == 3 && o.args[1] == "discard"
	if len(o.args) > 2 && !discard || o.all || o.host != "" || o.config != "" || len(o.roots) != 0 || o.preview {
		return nil, 1, errors.New("use work [ID | removal | discard ID] on the local Linux host")
	}
	if runtime.GOOS != "linux" {
		return nil, 1, errors.New("Read the private history on the original Linux host with sudo stacksmith work.")
	}
	if discard {
		report, err := control.Discard(ctx, o.args[2])
		if err != nil {
			return nil, 1, err
		}
		if report.Incomplete() {
			return report, 2, nil
		}
		return report, 0, nil
	}
	selection := ""
	if len(o.args) == 2 {
		selection = o.args[1]
	}
	if selection == "removal" {
		checks, err := control.RemovalReadiness(ctx)
		if err != nil {
			return nil, 1, err
		}
		if !checks.LocalChecksPassed {
			return checks, 2, nil
		}
		return checks, 0, nil
	}
	// Scripts read the journal and saved plan. The v1 JSON report omits
	// local recovery evidence, so avoid reading a potentially large archive.
	report, err := control.Work(ctx, selection, o.verbose, !o.asJSON)
	if err != nil {
		return nil, 1, err
	}
	if report.Incomplete() {
		return report, 2, nil
	}
	return report, 0, nil
}

func reviewOpen(item control.WorkItem, now time.Time) bool {
	return !now.Before(item.Created) && (item.Expires.IsZero() || now.Before(item.Expires))
}

func savedTaskName(item control.WorkItem) string {
	if item.Action == "update" && item.Target == "cli" && item.Tag != "" {
		switch {
		case item.Candidate:
			return "CLI candidate " + item.Tag
		case item.PublishedStable:
			return "stable CLI update " + item.Tag
		default:
			return "pinned CLI update " + item.Tag
		}
	}
	name := taskName(item.Action, item.Target)
	if item.Action == "restore" || item.Action == "recover" {
		_, snapshot, specified := strings.Cut(item.Target, "@")
		if !specified {
			return name + " (latest local receipt at review)"
		}
		if plan.ValidID.MatchString(snapshot) {
			return name + " (snapshot starting " + snapshot[:12] + ")"
		}
	}
	return name
}

// Number a private copy. A record number never leaves this picker, even
// when another operator saves a task while the list is open.
func workChoices(x control.WorkReport) control.WorkReport {
	x.Items = slices.Clone(x.Items)
	blocked := x.Incomplete()
	slices.SortStableFunc(x.Items, func(a, b control.WorkItem) int {
		return workGroup(a, x.Host, blocked) - workGroup(b, x.Host, blocked)
	})
	return x
}

func workGroup(item control.WorkItem, host string, blocked bool) int {
	switch item.Status {
	case "unused":
		if !blocked && item.Host == host && !(item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v")) {
			return 0
		}
		return 1
	case "failed", "uncertain":
		return 1
	}
	return 2
}

func (p printer) workSources(item control.WorkItem) {
	config, roots := item.Source.Config, item.Source.Catalogs
	if config == "" {
		config = item.Config
	}
	if len(roots) == 0 {
		roots = item.Catalogs
	}
	p.planSources(config, roots)
	if item.Action == "update" && item.Target == "cli" && !item.PublishedStable && !item.Candidate && item.Source.Commit != "" {
		p.text("Pinned commit")
		p.raw(item.Source.Commit)
	}
}

func (p printer) workReport(x control.WorkReport, detail, verbose bool) {
	if detail {
		p.title(x.Host + p.sep() + "Saved record (read only)")
	} else if p.guided {
		p.title(x.Host + p.sep() + "Saved work")
	} else {
		p.title(x.Host + p.sep() + "Saved work (read only)")
	}
	if x.State == "absent" {
		p.missingState()
		return
	}
	for _, issue := range x.Unavailable {
		p.warn(issue)
	}
	if len(x.Items) == 0 && len(x.Unavailable) == 0 {
		p.text("No work records found here. If you expected a record, check for missing or moved state before acting.")
	}
	day := ""
	group := -1
	blocked := x.Incomplete()
	for i, item := range x.Items {
		label := item.Status
		if !detail && p.guided {
			if rank := workGroup(item, x.Host, blocked); rank != group {
				group, day = rank, ""
				p.title([]string{"Ready to review (nothing started)", "Check before continuing", "History"}[group])
			}
			if item.Status == "unused" && group == 0 {
				label = ""
			}
		}
		if verbose {
			p.raw("")
		} else {
			date := "Saved time unknown"
			if !item.Created.IsZero() {
				when := item.Created.UTC()
				date = "Saved " + when.Format("2 Jan 2006 UTC")
				label = strings.TrimSpace(when.Format("15:04") + " " + label)
			}
			if date != day {
				day = date
				p.title(day)
			}
		}
		if !detail && (p.guided || verbose) {
			label = fmt.Sprintf("%d. %s", i+1, label)
		}
		if item.Host != "" && (verbose || item.Host != x.Host) {
			label += p.sep() + item.Host
		}
		if item.Action != "" {
			label += p.sep() + savedTaskName(item)
		}
		if item.Status == "uncertain" || item.Status == "failed" {
			p.warn(label)
		} else {
			p.text(label)
		}
		if verbose || !p.guided && (item.Status == "failed" || item.Status == "uncertain" || item.Status == "unused") {
			p.raw(item.ID)
		}
		if !detail {
			p.workSources(item)
		}
		if (verbose || detail) && (item.Action == "restore" || item.Action == "recover") {
			if _, snapshot, _ := strings.Cut(item.Target, "@"); plan.ValidID.MatchString(snapshot) {
				p.text("Snapshot ID")
				p.raw(snapshot)
			}
		}
		if verbose && !item.Created.IsZero() {
			p.text("Saved " + item.Created.Format(time.RFC3339))
			if !item.Expires.IsZero() {
				p.text("Approval expiry " + item.Expires.Format(time.RFC3339))
			}
		} else if item.Status == "unused" && !item.Expires.IsZero() {
			p.text("Expires " + item.Expires.UTC().Format("2 Jan 15:04:05 UTC"))
		}
		if item.Explanation != "" && (verbose || item.Status != "unused") {
			if item.Status == "uncertain" || item.Status == "failed" {
				p.warn(item.Explanation)
			} else {
				p.text(item.Explanation)
			}
		}
		if detail {
			p.taskOutcome(item, x.Host, !blocked)
			p.recoveryEvidence(item)
		}
		if detail && verbose {
			p.text("Consumed marker " + item.Marker + p.sep() + "journal " + item.Journal)
			if !item.Started.IsZero() {
				p.text("Marker time " + item.Started.Format(time.RFC3339))
			}
			if !item.Finished.IsZero() {
				p.text("Final receipt " + item.Finished.Format(time.RFC3339))
			}
			if item.Impact != nil {
				p.raw("")
				p.title("Original plan")
				p.impact(plan.Request{Action: item.Action, Target: item.Target, Config: item.Config, Catalogs: item.Catalogs}, *item.Impact)
			}
			if item.Status == "unused" && !blocked {
				p.text("Review the task before deciding. Reading it starts nothing.")
				if item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v") {
					p.warn("Check the Agent rollout on its coordinator first. Finish or withdraw the batch there before discarding a host review.")
				}
				p.text("To discard only this unused review and keep its settings")
				p.command("sudo", installedCLI, "work", "discard", item.ID)
			}
		}
	}
	if x.Incomplete() {
		p.warn("Check the host and operation journal. Do not replay uncertain work.")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if x.Omitted > 0 {
		if x.Omitted == 1 {
			p.text("1 older record omitted.")
		} else {
			p.text(fmt.Sprintf("%d older records omitted.", x.Omitted))
		}
	}
	if x.Omitted > 0 || !detail && !verbose && !p.guided && len(x.Items) > 0 {
		p.text("Show all records with full IDs and times")
		if p.guided {
			p.shell("stacksmith resume --verbose")
		} else {
			p.raw(sudoCLI + "work --verbose")
		}
	}
	if !detail && !p.guided && len(x.Items) > 0 {
		p.text("Use work ID for a saved plan and receipt. The host may have changed.")
	}
}

func (p printer) missingState() {
	p.text("No private state at this path")
	p.raw("/var/lib/stacksmith")
	p.text("If you expected work here, stop and locate the original state before making changes.")
}

func (p printer) removal(x control.RemovalReport) {
	p.title(x.Host + p.sep() + "CLI removal checks")
	p.text("Removal stops calls to this CLI. Services keep running. Settings, credentials, volumes and journals stay here.")
	p.text("Read only. Nothing saved or removed.")
	if x.State == "absent" {
		p.missingState()
	}
	if x.LocalChecksPassed && x.Clear() {
		p.text("No local blockers found. Stacksmith will check again before removal.")
	} else {
		p.warn("Resolve blockers before removal.")
	}
	for _, section := range []struct {
		name  string
		items []string
	}{
		{"Confirmed blockers", x.Blockers},
		{"Unavailable evidence", x.Unavailable},
		{"Owner review", x.ExternalReview},
	} {
		if len(section.items) == 0 {
			continue
		}
		p.raw("")
		p.title(section.name)
		for _, reason := range section.items {
			p.detail(explanation(reason))
		}
	}
	if !x.LocalChecksPassed || !x.Clear() {
		p.text("Keep the CLI installed. After resolving these findings, check again")
		p.raw(sudoCLI + "work removal")
		p.text("To review retiring managed services and their dependencies first")
		p.raw("stacksmith uninstall services --plan")
	}
}

// Keep the original list even if another operator changes the order.
// A number only opens a record. All later steps use its full saved ID.
func (g *guide) chooseWork(x control.WorkReport) error {
	// Direct setup can return to several saved choices. A picker always
	// needs numbered rows, even when the calling command was not a menu.
	p := g.p
	p.guided = true
	x = workChoices(x)
	p.workReport(x, false, g.defaults.verbose)
	if len(x.Items) == 0 {
		return nil
	}
	for {
		s, err := g.readLine("Enter a record number, or type view NUMBER to read and return. Enter stops.")
		if err != nil || s == "" {
			return err
		}
		s, view := strings.CutPrefix(s, "view ")
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > len(x.Items) || strconv.Itoa(n) != s {
			g.diag.warn("Use a number from the list.")
			continue
		}
		if view {
			err = g.inspectChoice(x, x.Items[n-1], true)
		} else {
			err = g.openWork(x, x.Items[n-1])
		}
		if !errors.Is(err, back) && (!view || err != nil) {
			return err
		}
		p.workReport(x, false, g.defaults.verbose)
	}
}

func (g *guide) openWork(list control.WorkReport, item control.WorkItem) error {
	return g.inspectChoice(list, item, false)
}

func (g *guide) inspectChoice(list control.WorkReport, item control.WorkItem, readOnly bool) error {
	if !plan.ValidID.MatchString(item.ID) {
		g.diag.warn("Invalid record ID. Check the host and its journal.")
		return applyFailed
	}
	o := options{args: []string{"work", item.ID}, verbose: g.defaults.verbose}
	result, _, err := g.run(g.ctx, o)
	if err != nil {
		g.diag.failure(o, err)
		return applyFailed
	}
	detail, ok := result.(control.WorkReport)
	if !ok || detail.Host != list.Host || len(detail.Items) != 1 || detail.Items[0].ID != item.ID {
		g.diag.warn("Cannot confirm this record. Check the host and its journal before continuing.")
		return applyFailed
	}
	current := detail.Items[0]
	if readOnly {
		g.p.workReport(detail, true, true)
		return nil
	}
	var view bytes.Buffer
	p := g.p
	p.out = &view
	switch {
	case current.Action == "maintenance" && strings.HasPrefix(current.Target, "agent-v"):
		p.text("Resume an Agent rollout on its coordinator.")
	case current.Status == "expired" || current.Status == "unused" && !reviewOpen(current, time.Now()):
		if current.Status != "expired" {
			detail.Items[0].Status = "expired"
		}
	case current.Status == "discarded" || current.Status == "superseded" || current.Status == "applied" || current.Status == "failed" || current.Status == "uncertain":
		// The record itself explains what happened and what remains to check.
	case list.Incomplete() || detail.Incomplete() || item.Status != "unused" || current.Status != "unused" ||
		list.Host == "" || item.Host != list.Host || current.Host != list.Host || current.Impact == nil ||
		!current.Created.Equal(item.Created) || !current.Expires.Equal(item.Expires) ||
		current.Tag != item.Tag || current.Candidate != item.Candidate || current.PublishedStable != item.PublishedStable ||
		current.Action != item.Action || current.Target != item.Target || current.Marker != "absent" || current.Journal != "absent":
		p.warn("Check the host and its journal before continuing.")
	default:
		if g.defaults.verbose {
			p.workReport(detail, true, true)
		} else {
			p.title("Selected" + p.sep() + savedTaskName(current))
			p.workSources(current)
		}
		return g.offerRecheck(&view, current, len(list.Items) > 1)
	}
	g.p.workReport(detail, true, g.defaults.verbose)
	_, err = view.WriteTo(g.p.out)
	return err
}

func (g *guide) offerRecheck(view *bytes.Buffer, item control.WorkItem, canReturn bool) error {
	p := g.p
	p.out = view
	for {
		if now := time.Now(); !reviewOpen(item, now) {
			g.diag.warn("This plan is outside its approval window. No recheck or change started. Review a new plan.")
			return g.recheckProblem(item)
		}
		switch {
		case item.Action == "update" && item.Target == "cli":
			p.text("I'll check the release and signatures on GitHub.")
		case item.Action == "join":
			p.text("I'll check " + item.Target + " over HTTPS without credentials.")
		case item.Action == "uninstall":
			p.text("I'll check local dependencies and saved work again.")
		default:
			p.text("Rechecking can contact services.")
		}
		p.text("You decide separately about the change.")
		if item.Impact != nil {
			p.text("Type details for the saved review.")
		}
		if canReturn {
			p.text("Enter or n stops here. Type back for the list.")
		} else {
			p.text("Enter or n stops here.")
		}
		p.title("Recheck on " + item.Host + "? [y/N]")
		s, err := g.readDecision(view)
		if err != nil {
			return err
		}
		answer := strings.ToLower(s)
		if answer == "details" && item.Impact != nil {
			p.workReport(control.WorkReport{Host: item.Host, Items: []control.WorkItem{item}}, true, true)
			continue
		}
		if answer == "" || answer == "n" || answer == "no" {
			g.p.text("No recheck or change started.")
			return nil
		}
		if answer == "y" || answer == "yes" {
			break
		}
		g.diag.warn("Answer y for yes or n for no. Enter means no.")
	}
	return g.recheckPlan(item)
}

func (g *guide) recheckPlan(item control.WorkItem) error {
	if g.recheck == nil {
		return errors.New("Cannot recheck the saved plan here.")
	}
	if now := time.Now(); !reviewOpen(item, now) {
		g.diag.warn("This plan is outside its approval window. Review a new plan.")
		return g.recheckProblem(item)
	}
	if !g.defaults.verbose {
		progress.Step(g.ctx, "Rechecking "+savedTaskName(item))
	}
	x, err := g.recheck(g.ctx, item.ID, version)
	if canReselect(x.Request) && x.Matches(item.ID) && x.Host == item.Host &&
		x.Request.Action == item.Action && x.Request.Target == item.Target && item.Config == "" {
		switch {
		case errors.Is(err, base.ErrDevicesChanged):
			return g.task([]string{"init", item.Target, "--setup"})
		case errors.Is(err, plan.ErrChanged):
			// A disconnect can leave corrected settings beside an older
			// plan. Never apply it or carry approval across that boundary.
			yes, askErr := g.confirmReturn([]string{
				"The saved plan no longer matches this host or its inputs.",
				"Nothing started. A new review checks the current settings and saves a new plan.",
			}, "Review a new installation on "+item.Host+"?")
			if askErr != nil || !yes {
				return askErr
			}
			return g.task([]string{"init", item.Target, "--setup"})
		}
	}
	if err != nil {
		if g.diag.filterProblem(err) {
			return applyFailed
		}
		g.diag.warn("Cannot resume this plan. No change started.")
		g.diag.detail(err.Error())
		return g.recheckProblem(item)
	}
	if !x.Matches(item.ID) || x.Host != item.Host || x.Request.Action != item.Action || x.Request.Target != item.Target {
		g.diag.warn("The selected plan no longer matches. Check the host and saved work.")
		return g.recheckProblem(item)
	}
	if item.Action == "init" && (item.Target == "server" || item.Target == "combined") {
		g.p.text("Settings saved. Installation hasn't started.")
	} else if g.defaults.verbose {
		g.p.text("Host, CLI and inputs match the saved plan.")
	}
	if err := g.review(x); err != nil {
		return err
	}
	if len(x.Impact.Result()) != 0 {
		g.p.text("Nothing needed approval. The review is still available.")
	}
	return nil
}

func (g *guide) recheckProblem(item control.WorkItem) error {
	if item.Action == "join" || item.Action == "init" && (item.Target == "server" || item.Target == "combined") {
		g.diag.text("Keep the settings. Check the saved work before trying again.")
		g.diag.raw(sudoCLI + "work")
		if item.Config != "" {
			g.diag.text("Check the original settings before reviewing again")
			if validArgument(item.Config) && validArgument(item.Target) {
				g.diag.command("sudo", installedCLI, item.Action, item.Target, "--config", item.Config, "--plan")
			}
		} else {
			g.diag.text("To return to setup")
			g.diag.shell("stacksmith setup")
		}
	} else {
		g.diag.text("Check saved work on " + item.Host + " before trying again.")
		g.diag.raw(sudoCLI + "work")
	}
	return applyFailed
}

// Only an interactive uninstall can offer to stage removal. The read-only
// work removal command renders the same evidence without this decision.
func (g *guide) checkRemoval(x control.RemovalReport) error {
	if slices.Equal(g.defaults.args, []string{"uninstall"}) {
		return g.chooseRemoval(x)
	}
	if !x.LocalChecksPassed || !x.Clear() {
		g.p.removal(x)
		return nil
	}
	var view bytes.Buffer
	p := g.p
	p.out = &view
	p.removal(x)
	if _, err := view.WriteTo(g.p.out); err != nil {
		return err
	}
	yes, err := g.confirm(cli.Question{
		Review:  cli.Section{Text: []string{"Yes saves a review for removing the CLI on " + x.Host + ". No files will be removed yet."}},
		Prompt:  "Are external callers ready for removal?",
		OnEnter: "cancel without saving a review",
	})
	if err != nil || !yes {
		return err
	}
	return g.task([]string{"uninstall", "cli"})
}
