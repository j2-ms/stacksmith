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

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

var errLocalWork = errors.New("use work [ID | removal | discard ID] on the local Linux host")

// Keep private history local even when the caller supplies fleet options.
func work(ctx context.Context, o options) (any, int, error) {
	discard := len(o.args) == 3 && o.args[1] == "discard"
	if len(o.args) == 2 && o.args[1] == "discard" {
		return nil, 1, errors.New("Use work discard with the full ID from sudo stacksmith work --verbose.")
	}
	if len(o.args) > 2 && !discard || o.all || o.host != "" || o.config != "" || len(o.roots) != 0 || o.preview {
		return nil, 1, errLocalWork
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
		checks, err := control.RemovalReadiness(ctx, !o.asJSON)
		if err != nil {
			return nil, 1, err
		}
		if !checks.LocalChecksPassed {
			return checks, 2, nil
		}
		return checks, 0, nil
	}
	// Scripts read the journal and saved plan. The v1 JSON report omits
	// local catalogue checks and recovery evidence.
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
		if item.Checked(host) {
			return 2
		}
		if !blocked && item.Host == host && !(item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v")) {
			return 0
		}
		return 1
	case "failed", "uncertain":
		return 1
	}
	return 2
}

// Explain Docker access beside the numbered choices only when both
// roles are available. Different settings for one role use the file paths.
func compareSetupRoles(x control.WorkReport) bool {
	var server, combined bool
	for _, item := range x.Items {
		if item.Action == "init" && item.Status == "unused" && item.Host == x.Host {
			server = server || item.Target == "server"
			combined = combined || item.Target == "combined"
		}
	}
	return server && combined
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
	p.workPin(item)
}

func (p printer) workPin(item control.WorkItem) {
	if item.Action == "update" && item.Target == "cli" && !item.PublishedStable && !item.Candidate && item.Source.Commit != "" {
		p.text("Pinned commit")
		p.raw(item.Source.Commit)
	}
}

// Only the full view prints the original changes. A different or missing
// commit there cannot stand in for the operator's pin.
func includesCommit(changes []string, pin string) bool {
	for n, line := range changes {
		if (line == "Source commit" || line == "Approved commit") && n+1 < len(changes) && changes[n+1] == pin ||
			strings.HasPrefix(line, "Replace /usr/local/bin/stacksmith with ") && strings.HasSuffix(line, " at commit "+pin) {
			return true
		}
	}
	return false
}

// A script can save several reviews for the same task in one second.
// Expand ambiguous times without putting private approval IDs in the picker.
func workTimes(items []control.WorkItem, verbose bool) []string {
	type slot struct {
		host, action, target, status string
		minute                       time.Time
	}
	format := "15:04"
	if verbose {
		format = "15:04:05"
	}
	times := make([]string, len(items))
	first := make(map[slot]int)
	for i, item := range items {
		when := item.Created.UTC()
		key := slot{item.Host, item.Action, item.Target, item.Status, when.Truncate(time.Minute)}
		if j, repeated := first[key]; repeated {
			times[j] = items[j].Created.UTC().Format("15:04:05.999")
			times[i] = when.Format("15:04:05.999")
		} else {
			first[key] = i
			times[i] = when.Format(format)
		}
	}
	return times
}

// A set of previews from one checkout can fill a narrow terminal. Keep
// each task and number, but show the common paths once, with their scope.
// A new day, host or section always starts a new group of paths.
func (p printer) sharedCatalogs(x control.WorkReport, i int, blocked bool) int {
	first := x.Items[i]
	roots := first.Source.Catalogs
	if first.Action != "prepare" || len(roots) == 0 {
		return i
	}
	end := i + 1
	for end < len(x.Items) {
		next := x.Items[end]
		if next.Action != first.Action || next.Host != first.Host || !slices.Equal(next.Source.Catalogs, roots) ||
			workGroup(next, x.Host, blocked) != workGroup(first, x.Host, blocked) ||
			!next.Created.Truncate(24*time.Hour).Equal(first.Created.Truncate(24*time.Hour)) {
			break
		}
		end++
	}
	if end == i+1 {
		return i
	}
	label := "Catalogue"
	if len(roots) > 1 {
		label = "Catalogues"
	}
	if p.guided {
		p.text(fmt.Sprintf("%s for records %d to %d", label, i+1, end))
	} else {
		p.text(fmt.Sprintf("%s for the next %d records", label, end-i))
	}
	for _, root := range roots {
		p.raw(root)
	}
	return end
}

// The picker still accepts every number in a range. Within one catalogue
// group, combine retired copies or matching checks. Never group decisions,
// attempts, different revisions or older CLI records.
func historyCopies(items []control.WorkItem) int {
	first := items[0]
	checked := first.Checked(first.Host)
	if first.Action != "prepare" || !first.Expires.IsZero() ||
		first.Status != "superseded" && !(checked && first.Source.CatalogDigest != "") {
		return 1
	}
	n := 1
	for _, next := range items[1:] {
		if next.Target != first.Target || next.Status != first.Status || !next.Expires.IsZero() ||
			next.Source.CatalogDigest != first.Source.CatalogDigest || next.Explanation != first.Explanation ||
			next.Checked(first.Host) != checked {
			break
		}
		n++
	}
	return n
}

// A missing start and journal are normal for a preview. Report real
// evidence gaps and attempts, and the exact proposal before any decision.
func (p printer) originalReview(x control.WorkReport, item control.WorkItem, blocked, checked bool) {
	if item.Marker != "absent" || item.Journal != "absent" {
		if item.Status != "applied" || item.Marker != "present" || item.Journal != "applied" {
			p.heading("Operation history")
			p.field("Attempt record", item.Marker)
			p.field("Journal", item.Journal)
		}
		if !item.Started.IsZero() {
			p.text("Attempt recorded " + item.Started.UTC().Format(time.RFC3339))
		}
		if !item.Finished.IsZero() {
			p.text("Final receipt " + item.Finished.UTC().Format(time.RFC3339))
		}
	}
	if item.Impact != nil {
		p.heading("Original plan")
		original := *item.Impact
		local := item.Host == x.Host
		if item.Action == "update" && item.Target == "cli" && (item.Status != "unused" || x.OtherWorkIncomplete || !local || blocked) {
			// A past prerequisite isn't permission to run an executable
			// that might have changed. Give the current check separately.
			if rest, ok := strings.CutPrefix(original.Recovery, incompleteUpdateWarning+"\n"); ok {
				original.Recovery = "Earlier work was unconfirmed at preview.\n" + rest
			}
		}
		if item.Action == "restore" || item.Action == "recover" {
			// The current view already shows the exact snapshot beside
			// the selected target or the matching local receipt.
			_, id, explicit := strings.Cut(item.Target, "@")
			if !explicit && local && item.Recovery != nil {
				id = item.Recovery.Snapshot
			}
			changes := original.Changes
			if plan.ValidID.MatchString(id) && len(changes) >= 2 && changes[1] == id &&
				(explicit && changes[0] == "Selected snapshot" || !explicit && changes[0] == "Using the latest local backup receipt") {
				original.Changes = changes[2:]
			}
		}
		offlineShown := local && (item.Status == "failed" || item.Status == "uncertain") && !hasRecoveryOutcome(item)
		p.impact(plan.Request{Action: item.Action, Target: item.Target, Config: item.Config, Catalogs: item.Catalogs}, original, offlineShown)
	}
	if !p.guided && item.Status == "unused" && !checked && !blocked && item.Host == x.Host &&
		item.Marker == "absent" && item.Journal == "absent" && item.Impact != nil && plan.ValidID.MatchString(item.ID) {
		if item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v") {
			// Only the coordinator can confirm this batch is no longer in use.
			return
		}
		if len(item.Source.Reconciled) > 0 {
			p.text("Review the interruptions with the owner. Never replay their IDs.")
		} else if !x.OtherWorkIncomplete {
			p.heading("To recheck this task")
			p.shell("stacksmith resume")
		}
		p.text("To discard just this review and keep its settings")
		p.command("sudo", installedCLI, "work", "discard", item.ID)
	}
}

func checkOfflineFirst(item control.WorkItem) bool {
	return (item.Status == "failed" || item.Status == "uncertain") &&
		(item.Action == "update" && item.Target == "cli" || item.Action == "uninstall" && item.Target != "services")
}

func (p printer) workReport(x control.WorkReport, detail, verbose bool) {
	if detail {
		p.title(x.Host + p.sep() + "Saved record (read only)")
	} else if p.guided {
		p.title(x.Host + p.sep() + "Saved work")
	} else {
		p.title(x.Host + p.sep() + "Saved work (read only)")
		x = workChoices(x)
	}
	if x.State == "absent" {
		p.missingState()
		return
	}
	for _, issue := range x.Unavailable {
		p.warn(issue)
	}
	if len(x.Items) == 0 && len(x.Unavailable) == 0 {
		p.text("No saved work here. If you expected a record, locate it before making changes.")
		return
	}
	uncertaintyShown := false
	hiddenIDs := false
	day := ""
	group := -1
	sharedUntil := 0
	var times []string
	if !detail {
		times = workTimes(x.Items, verbose)
	}
	blocked := x.Incomplete()
	compareRoles := !detail && p.guided && !blocked && compareSetupRoles(x)
	if detail && !blocked && x.OtherWorkIncomplete {
		p.warn("Check unfinished work and the operation journal before continuing.")
		if !p.guided && !slices.ContainsFunc(x.Items, checkOfflineFirst) {
			p.raw(sudoCLI + "work")
		}
	}
	for i := 0; i < len(x.Items); i++ {
		item := x.Items[i]
		label := item.Status
		checked := item.Checked(x.Host)
		if checked && item.Status == "unused" {
			label = "no change needed at preview"
		}
		if detail && item.Status == "applied" {
			label = "applied (final receipt)"
		}
		if !detail && p.guided {
			if rank := workGroup(item, x.Host, blocked); rank != group {
				group, day = rank, ""
				p.heading([]string{"Ready to review", "Check before continuing", "History"}[group])
			}
			if item.Status == "unused" && group == 0 {
				label = ""
			}
		}
		if !detail {
			date := "Saved time unknown"
			if !item.Created.IsZero() {
				date = "Saved " + item.Created.UTC().Format("2 Jan 2006 UTC")
				label = strings.TrimSpace(times[i] + " " + label)
			}
			if date != day {
				if day != "" || !p.guided {
					p.raw("")
				}
				day = date
				p.text(day)
			}
			if i >= sharedUntil {
				sharedUntil = p.sharedCatalogs(x, i, blocked)
			}
			if p.guided && !verbose && i < sharedUntil && item.Host == x.Host {
				if n := historyCopies(x.Items[i:sharedUntil]); n > 1 {
					if checked && item.Status == "unused" {
						p.text(fmt.Sprintf("%d-%d. prepare %s%sno change needed at preview. Latest first.", i+1, i+n, item.Target, p.sep()))
					} else {
						p.text(fmt.Sprintf("%d-%d. superseded%sprepare %s", i+1, i+n, p.sep(), item.Target))
					}
					i += n - 1
					continue
				}
			}
		}
		if item.Host != "" && item.Host != x.Host {
			label = strings.TrimSpace(label + " " + item.Host)
		}
		if item.Action != "" {
			if label != "" {
				label += p.sep()
			}
			switch {
			case item.Action == "prepare":
				label += "prepare " + item.Target
			case group == 0 && item.Action == "init" && item.Target == "server":
				label += "Server setup"
				if compareRoles {
					label += " (Portainer gets direct Docker access)"
				}
			case group == 0 && item.Action == "init" && item.Target == "combined":
				label += "Combined setup"
				if compareRoles {
					label += " (a local Agent gets Docker access)"
				}
			case (detail || verbose) && (item.Action == "restore" || item.Action == "recover") && strings.Contains(item.Target, "@"):
				label += taskName(item.Action, item.Target)
			default:
				label += savedTaskName(item)
			}
		}
		if !detail && p.guided {
			label = fmt.Sprintf("%d. %s", i+1, label)
		}
		if item.Status == "uncertain" || item.Status == "failed" {
			p.warn(label)
		} else {
			p.text(label)
		}
		if detail && verbose || !p.guided && (verbose || item.Status == "failed" || item.Status == "uncertain" || item.Status == "unused" && !checked) {
			p.raw(item.ID)
		} else if !detail && !p.guided {
			hiddenIDs = true
		}
		if detail && verbose && item.Impact != nil && !checked {
			if item.Source.Commit != "" && !includesCommit(item.Impact.Changes, item.Source.Commit) {
				p.workPin(item)
			}
		} else if i >= sharedUntil {
			p.workSources(item)
		}
		if (verbose || detail) && (item.Action == "restore" || item.Action == "recover") {
			if _, snapshot, _ := strings.Cut(item.Target, "@"); plan.ValidID.MatchString(snapshot) {
				// Old reviews put the ID in the staging instruction itself.
				if !detail || !verbose || item.Impact == nil || len(item.Impact.Changes) == 0 ||
					!strings.HasPrefix(item.Impact.Changes[0], "Stage "+snapshot+" as a private archive ") {
					p.text("Snapshot ID")
					p.raw(snapshot)
				}
			}
		}
		if detail && !verbose && !item.Finished.IsZero() {
			p.text("Final receipt " + item.Finished.UTC().Format(time.RFC3339))
		} else if detail && !item.Created.IsZero() {
			p.text("Saved " + item.Created.UTC().Format("2006-01-02T15:04:05.999Z"))
		}
		if detail && checked {
			if item.Status == "superseded" {
				p.text("No change needed at preview.")
			}
			p.text("Host not rechecked.")
			if item.Impact != nil {
				p.earlierCheck(item, verbose)
			}
			continue
		}
		if verbose && !item.Expires.IsZero() && (item.Status == "unused" || item.Status == "expired") {
			p.text("Approval expiry " + item.Expires.Format(time.RFC3339))
		} else if item.Status == "unused" && !item.Expires.IsZero() {
			p.text("Expires " + item.Expires.UTC().Format("2 Jan 15:04:05 UTC"))
		}
		// The local evidence below already identifies the files to preserve
		// and what to check. Keep specific failures and every list warning.
		explained := detail && item.Host == x.Host && item.Recovery != nil && item.Explanation == control.FailedOperation
		if !checked && !explained && item.Explanation != "" && (detail || item.Status == "uncertain" || item.Status == "failed") {
			if item.Status == "uncertain" || item.Status == "failed" {
				reason := item.Explanation
				if detail && item.Host == x.Host {
					reason = strings.TrimSuffix(reason, " Plan consumed. Do not replay.")
				}
				p.warn(workReason(reason))
			} else {
				p.text(workReason(item.Explanation))
			}
		}
		if detail {
			// A matching preparation can still be checked read-only. Setup
			// and new reviews must wait for the rest of the host history.
			verify := item.Status == "applied" && item.Action == "prepare"
			p.taskOutcome(item, x.Host, !blocked && (!x.OtherWorkIncomplete || verify), verbose)
			if item.Host == x.Host {
				p.recoveryEvidence(item)
				uncertaintyShown = item.Status == "uncertain"
			}
			if !verbose && !p.guided && item.Impact != nil && !checkOfflineFirst(item) {
				p.text("Add --verbose for the original review.")
			}
		}
		if detail && verbose {
			p.originalReview(x, item, blocked, checked)
		}
		if detail && !checked && item.Host != "" && item.Host == x.Host &&
			item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v") {
			p.rolloutStatus()
			if item.Status == "unused" && reviewOpen(item, time.Now()) {
				p.warn("Keep this review until the coordinator finishes or withdraws the batch.")
				p.checkAgentReviews()
			}
		}
	}
	if x.Incomplete() {
		if !uncertaintyShown {
			p.warn("Check the host and operation journal. Do not replay uncertain work.")
		}
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if x.Omitted > 0 {
		if x.Omitted == 1 {
			p.text("1 older record omitted.")
		} else {
			p.text(fmt.Sprintf("%d older records omitted.", x.Omitted))
		}
	}
	if p.guided && x.Omitted > 0 {
		p.shell("stacksmith resume --verbose")
	}
	if !detail && !p.guided && len(x.Items) > 0 {
		p.raw("")
		if hiddenIDs || x.Omitted > 0 {
			p.text("Show all records with full IDs and times")
			p.raw(sudoCLI + "work --verbose")
		}
		p.text("Check one review and its outcome")
		p.raw(sudoCLI + "work ID")
	}
}

func (p printer) missingState() {
	p.text("No private state at this path")
	p.raw("/var/lib/stacksmith")
	p.text("If you expected work here, stop and locate the original state before making changes.")
}

func (p printer) removal(x control.RemovalReport) {
	p.title(x.Host + p.sep() + "CLI removal checks")
	p.text("Read only. Nothing saved or removed.")
	if x.State == "absent" {
		p.missingState()
	}
	if x.LocalChecksPassed && x.Clear() {
		p.text("No local blockers. Removal will check again.")
	} else {
		p.warn("Keep the CLI until these checks pass.")
	}
	statusShown := false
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
		p.heading(section.name)
		statusShown = p.removalReasons(section.items, statusShown)
	}
	if !x.ServicesBlocked && (!x.LocalChecksPassed || !x.Clear()) {
		p.next("To review service removal first", "stacksmith", "uninstall", "services", "--plan")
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
	prompt := "Enter a record number to continue, or view NUMBER for details. Enter stops."
	if workGroup(x.Items[0], x.Host, x.Incomplete()) != 0 {
		prompt = "Enter a number for the result or view NUMBER for details. Enter stops."
	}
	for {
		s, err := g.read(prompt)
		if err != nil || s == "" {
			return err
		}
		if s == "list" {
			p.workReport(x, false, g.defaults.verbose)
			continue
		}
		s, view := strings.CutPrefix(s, "view ")
		s = strings.TrimSpace(s)
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > len(x.Items) || strconv.Itoa(n) != s {
			g.diag.warn("Use a number from the list.")
			continue
		}
		err = g.inspectChoice(x, x.Items[n-1], view)
		if errors.Is(err, back) {
			p.workReport(x, false, g.defaults.verbose)
			continue
		}
		if !view || err != nil {
			return err
		}
		prompt = "Enter a record number, view NUMBER or list. Enter stops."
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
	// A scoped lookup cannot validate the other plans in the original
	// list. Keep any earlier uncertainty through both ways of opening it.
	detail.OtherWorkIncomplete = detail.OtherWorkIncomplete || list.Incomplete()
	p := g.p
	p.guided = true
	if readOnly {
		p.workReport(detail, true, true)
		return nil
	}
	var view bytes.Buffer
	p.out = &view
	now := time.Now()
	switch {
	case current.Host != "" && current.Host != list.Host:
		// The outcome already identifies the other host.
	case current.Checked(list.Host):
		// No open decision. Read the observation without executing a
		// new check, reopening files or contacting another service.
	case current.Status == "unused" && !reviewOpen(current, now):
		// The clock can change after reading the record. Never present
		// a future date as an expired review eligible for a new attempt.
		current.Status, current.Explanation = "expired", ""
		if now.Before(current.Created) {
			current.Status = "uncertain"
			current.Explanation = "Plan creation is in the future. Check the host clock."
		}
		detail.Items = []control.WorkItem{current}
	case current.Action == "maintenance" && strings.HasPrefix(current.Target, "agent-v"):
		// The record points to the coordinator. Never resume a host review here.
	case current.Status == "expired" || current.Status == "discarded" || current.Status == "superseded" || current.Status == "applied" || current.Status == "failed" || current.Status == "uncertain":
		// The record itself explains what happened and what remains to check.
	case detail.OtherWorkIncomplete || detail.Incomplete():
		// The report explains why this task cannot be resumed.
	case item.Status != "unused" || current.Status != "unused" || item.Checked(list.Host) ||
		list.Host == "" || item.Host != list.Host || current.Host != list.Host || current.Impact == nil ||
		!current.Created.Equal(item.Created) || !current.Expires.Equal(item.Expires) ||
		current.Tag != item.Tag || current.Candidate != item.Candidate || current.PublishedStable != item.PublishedStable ||
		current.Action != item.Action || current.Target != item.Target || current.Marker != "absent" || current.Journal != "absent":
		p.warn("Check the host and its journal before continuing.")
	default:
		if recheckNotice(current) == "" {
			return g.recheckPlan(current)
		}
		p.title("Selected" + p.sep() + savedTaskName(current))
		p.workSources(current)
		return g.offerRecheck(&view, current, len(list.Items) > 1)
	}
	p.out = g.p.out
	// Selecting an old setup is a request for the command to renew it.
	// Only an explicit "view" or "work ID --verbose" needs the obsolete plan.
	renew := setupChoice(current) && (current.Status == "expired" || current.Status == "superseded")
	p.workReport(detail, true, g.defaults.verbose && !renew)
	_, err = view.WriteTo(g.p.out)
	return err
}

// Selecting a record requests a fresh local check. Ask separately before
// contacting other systems or reopening an operator-selected file.
func recheckNotice(item control.WorkItem) string {
	switch item.Action {
	case "update":
		switch item.Target {
		case "cli":
			return "I'll download the release and signatures from GitHub for verification."
		case "server":
			return "I'll check Portainer over HTTPS and verify its backup."
		case "":
			return ""
		}
	case "upgrade":
		return "I'll check Portainer over HTTPS and the image registry. If the Server needs replacing, I'll also verify its backup."
	case "join":
		return "I'll check " + item.Target + " over HTTPS without credentials."
	case "init":
		if item.Target == "filter" {
			return ""
		}
		return "I'll check the saved Server settings and look up its DNS address."
	case "prepare":
		return "I'll read the selected catalogue and check its files."
	case "maintenance":
		if item.Target == "update-server" {
			return "I'll check Portainer over HTTPS and verify its backup."
		}
		return ""
	case "backup":
		if item.Target == "portainer" {
			return "I'll check Portainer over HTTPS and read the local backup settings."
		}
		return ""
	case "adopt", "uninstall", "restore", "recover", "egress":
		return ""
	}
	return "Rechecking this task can contact services."
}

func (g *guide) offerRecheck(view *bytes.Buffer, item control.WorkItem, canReturn bool) error {
	p := g.p
	p.out, p.guided = view, true
	p.text(recheckNotice(item))
	p.text("The change needs separate approval.")
	if item.Impact != nil {
		p.text("Type details for the saved review.")
	}
	for {
		if now := time.Now(); !reviewOpen(item, now) {
			g.diag.warn("This plan is outside its approval window. No recheck or change started. Review a new plan.")
			return g.recheckProblem(item)
		}
		if view.Len() > 0 {
			if canReturn {
				p.text("Enter or n stops here. Type back for the list.")
			} else {
				p.text("Enter or n stops here.")
			}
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
	matches := x.Matches(item.ID) && x.Host == item.Host && x.Request.Action == item.Action && x.Request.Target == item.Target
	if canReselect(x.Request) && matches && item.Config == "" {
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
		diag := g.diag
		diag.guided = false
		if diag.usedReview(err, control.Receipt{ID: item.ID, Action: item.Action, Target: item.Target}) || diag.filterProblem(err) {
			return applyFailed
		}
		diag.warn("Cannot resume this plan. No change started.")
		o := options{args: []string{item.Action, item.Target}, config: item.Config, verbose: g.defaults.verbose}
		if diag.localBlocker(o, err) || diag.prerequisites(err, g.defaults.verbose) {
			return applyFailed
		}
		g.diag.detail(err.Error())
		if matches && errors.Is(err, plan.ErrChanged) && item.Action == "join" && setupChoice(item) && x.Request.Config == item.Config {
			// Setup would select the same unused plan again. A named
			// preview also supports explicit forwarding. Never retry
			// contact or carry over approval from the stale review.
			args := []string{"sudo", installedCLI, "join", item.Target}
			if item.Config != "" {
				args = append(args, "--config", item.Config)
			}
			g.diag.text("To check " + item.Target + " over HTTPS and save a new Agent review")
			g.diag.command(append(args, "--plan")...)
			return applyFailed
		}
		return g.recheckProblem(item)
	}
	if !matches {
		g.diag.warn("The selected plan no longer matches. Check the host and saved work.")
		return g.recheckProblem(item)
	}
	if item.Action == "init" && (item.Target == "server" || item.Target == "combined") {
		g.p.text("Installation hasn't started.")
	} else if g.defaults.verbose {
		g.p.text("Host, CLI and inputs match the saved plan.")
	}
	return g.review(x)
}

func (g *guide) recheckProblem(item control.WorkItem) error {
	setup := setupChoice(item)
	if setup {
		g.diag.text("Keep the settings. Check the saved review before trying again.")
	} else {
		g.diag.text("Check this review on " + item.Host + " before trying again.")
	}
	if plan.ValidID.MatchString(item.ID) {
		g.diag.command("sudo", installedCLI, "work", item.ID)
	} else {
		g.diag.raw(sudoCLI + "work")
	}
	if setup && item.Action != "join" {
		if item.Config != "" {
			g.diag.text("Check the original settings before reviewing again")
			if validArgument(item.Config) && validArgument(item.Target) {
				g.diag.command("sudo", installedCLI, item.Action, item.Target, "--config", item.Config, "--plan")
			}
		} else {
			g.diag.text("To return to setup")
			g.diag.shell("stacksmith setup")
		}
	}
	return applyFailed
}
