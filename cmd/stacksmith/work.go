package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Keep private history local even when the caller supplies fleet options.
func work(ctx context.Context, o options) (any, int, error) {
	if len(o.args) > 2 || o.all || o.host != "" || o.config != "" || len(o.roots) != 0 || o.preview {
		return nil, 1, errors.New("use work [ID | removal] on the local Linux host")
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
	report, err := control.Work(ctx, selection, o.verbose)
	if err != nil {
		return nil, 1, err
	}
	if report.Incomplete() {
		return report, 2, nil
	}
	return report, 0, nil
}

func (p printer) work(x control.WorkReport, detail bool) {
	p.title(x.Host + p.sep() + "Saved work (read only)")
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
	for i, item := range x.Items {
		p.raw("")
		label := item.Status
		if !detail {
			label = fmt.Sprintf("%d  %s", i+1, label)
		}
		if item.Host != "" {
			label += p.sep() + item.Host + p.sep() + item.Action + " " + item.Target
		}
		p.title(label)
		p.raw(item.ID)
		if !item.Created.IsZero() {
			p.text("Saved " + item.Created.Format(time.RFC3339))
			p.text("Approval expiry " + item.Expires.Format(time.RFC3339))
		}
		if item.Explanation != "" && (detail || item.Status != "unused") {
			p.warn(item.Explanation)
		}
		if detail {
			p.text("Consumed marker " + item.Marker + p.sep() + "journal " + item.Journal)
			if !item.Started.IsZero() {
				p.text("Marker time " + item.Started.Format(time.RFC3339))
			}
			if !item.Finished.IsZero() {
				p.text("Final receipt " + item.Finished.Format(time.RFC3339))
			}
			p.componentResults(item.Components)
			if item.Impact != nil {
				p.raw("")
				p.title("Original plan")
				p.impact(plan.Request{Action: item.Action, Target: item.Target, Config: item.Config, Catalogs: item.Catalogs}, *item.Impact)
			}
			if item.Status == "unused" && !x.Incomplete() {
				p.text("Reading this plan does not start the change or extend the time left. Review it before you decide.")
			}
		}
	}
	if x.Incomplete() {
		p.warn("Check the host and operation journal. Do not replay uncertain work.")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	}
	if x.Omitted > 0 {
		p.text(fmt.Sprintf("%d older records omitted. Use work --verbose to include them.", x.Omitted))
	}
	if !detail && len(x.Items) > 0 {
		if !p.guided {
			p.text("Use work with the full ID to see the original impact and receipt evidence.")
		}
		p.text("Saved records do not recheck today's host, executable or inputs.")
	}
}

func (p printer) missingState() {
	p.text("No private state at this path")
	p.raw("/var/lib/stacksmith")
	p.text("If you expected work here, stop and locate the original state before making changes.")
}

func (p printer) removal(x control.RemovalReport) {
	p.title(x.Host + p.sep() + "CLI removal checks")
	p.text("Read only. No plan saved.")
	if x.State == "absent" {
		p.missingState()
	}
	if x.LocalChecksPassed {
		p.text("No local blockers found. Preview and apply check again.")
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
}

// Keep the original list, even when a second operator changes the order.
// Entry numbers never reach control. Opening a record reads evidence only.
func (g *guide) chooseWork(x control.WorkReport) error {
	view := *g
	view.readOnly = true
	previous := 0
	var rows []string
	for _, item := range x.Items {
		label := strings.TrimSpace(item.Action + " " + item.Target)
		if item.Action == "update" && item.Target == "" {
			label = "routine service update"
		}
		row := item.Status + g.p.sep() + label
		if item.Host != "" && item.Host != x.Host {
			row += g.p.sep() + item.Host
		}
		rows = append(rows, clean(row)+"\n"+clean(item.ID))
	}
	header := func(p printer) {
		p.title(x.Host + p.sep() + "Saved work")
		if x.Incomplete() {
			p.warn("Incomplete history. Do not replay. e shows evidence.")
		}
		if x.Omitted > 0 {
			p.text(fmt.Sprintf("%d older records omitted. Start the menu with --verbose to include them.", x.Omitted))
		}
	}
	if len(rows) == 0 {
		s, err := g.pageAction(func(p printer) { p.work(x, false) },
			func(p printer) { p.text("r checks removal.") }, func(s string) bool { return s == "r" })
		if err != nil || s == "" {
			return err
		}
		return view.task([]string{"work", "removal"})
	}
	for {
		i, key, err := g.chooseList(header, rows, "Number to read. r checks removal.", func(s string) bool {
			return s == "r" || s == "e" && x.Incomplete()
		}, previous)
		if err != nil {
			return err
		}
		if key == "r" {
			return view.task([]string{"work", "removal"})
		}
		if key == "e" {
			if err := g.display(func(p printer) { p.work(x, false) }, true); err != nil {
				return err
			}
			continue
		}
		previous = i
		item := x.Items[i]
		o := options{args: []string{"work", item.ID}}
		result, _, err := g.run(g.ctx, o)
		if err != nil {
			return g.taskError(o, err)
		}
		detail, ok := result.(control.WorkReport)
		if !ok || detail.Host != x.Host || len(detail.Items) != 1 || detail.Items[0].ID != item.ID {
			g.diag.warn("Cannot confirm this record. Check the host and its journal before continuing.")
			return g.done()
		}
		current := detail.Items[0]
		resumable := !x.Incomplete() && !detail.Incomplete() && item.Status == "unused" &&
			current.Status == "unused" && item.Host == x.Host && current.Host == x.Host && current.Impact != nil &&
			time.Now().Before(current.Expires) && current.Action == item.Action && current.Target == item.Target
		rollout := current.Action == "maintenance" && strings.HasPrefix(current.Target, "agent-v")
		resumable = resumable && !rollout
		action, err := g.pageAction(func(p printer) {
			p.work(detail, true)
		}, func(p printer) {
			switch {
			case rollout:
				p.text("Check the rollout on its coordinator. This menu cannot resume a batch.")
			case current.Status == "expired" || current.Status == "unused" && !time.Now().Before(current.Expires):
				p.text("This plan has expired. Start the original task for a new review.")
			case current.Status == "applied":
				p.text("The final receipt confirms this change. Check its result on the host.")
			case current.Status == "failed" || current.Status == "uncertain":
				p.warn("Preserve the receipt and journal. Check the host with its owner.")
			case resumable:
				p.text("c rechecks this plan for review. It can contact services.")
			default:
				p.warn("Check the host and its journal before continuing.")
			}
		}, func(s string) bool { return resumable && s == "c" })
		if errors.Is(err, back) || err == nil && action == "" {
			continue
		}
		if err != nil {
			return err
		}
		if g.recheck == nil {
			return errors.New("Cannot recheck the saved plan here.")
		}
		plan, err := g.recheck(g.ctx, item.ID, version)
		if err != nil {
			g.diag.warn("Cannot resume this plan. No change started.")
			g.diag.detail(err.Error())
			return g.done()
		}
		if !plan.Matches(item.ID) || plan.ID != item.ID || plan.Host != x.Host || plan.Request.Action != item.Action || plan.Request.Target != item.Target {
			g.diag.warn("The selected plan no longer matches. Check the host and saved work.")
			return g.done()
		}
		g.p.text("The host, executable and inputs still match the saved plan. They will be checked again before starting.")
		return g.review(plan)
	}
}

// Opening a dependency report from saved work never offers to uninstall.
// The dedicated removal task requires an additional, explicit preview step.
func (g *guide) checkRemoval(x control.RemovalReport, allowPlan bool) error {
	draw := func(p printer) { p.removal(x) }
	if !allowPlan || !x.LocalChecksPassed || !x.Clear() {
		return g.display(draw, true)
	}
	s, err := g.pageAction(draw, func(p printer) {
		p.text("Hand off external jobs first. An unused plan can block removal for 15 minutes.")
		p.text("Type plan to save a removal for review.")
	}, func(s string) bool { return s == "plan" })
	if err != nil || s == "" {
		return err
	}
	return g.task([]string{"uninstall", "cli"})
}
