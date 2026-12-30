package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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
			p.detail(reason)
		}
	}
}

// Use the full ID from the list that was actually displayed. Never resolve
// a row number against a fresh list, and never enter the approval flow.
func (g *guide) chooseWork(x control.WorkReport) error {
	g.p.raw("")
	g.p.title("Menu")
	if len(x.Items) > 0 {
		g.p.text("Enter a listed number to read the original plan.")
	}
	g.p.text("r  Check CLI removal blockers")
	for {
		s, err := g.read("Selection [Enter to go back]")
		if err != nil || s == "" {
			return err
		}
		if s == "r" {
			return g.task([]string{"work", "removal"})
		}
		index, err := strconv.Atoi(s)
		if err == nil && index > 0 && index <= len(x.Items) {
			return g.task([]string{"work", x.Items[index-1].ID})
		}
		g.diag.warn("Choose a listed option, b to go back or q to quit.")
	}
}
