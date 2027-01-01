package main

import (
	"fmt"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func rolloutTitle(x rollout.Progress, action string) string {
	title := "Agent rollout"
	if x.Scope != "" {
		title = "Saved Agent rollout"
	}
	switch {
	case x.Scope == "unknown":
		return title + ": cannot check inventory and settings"
	case x.Scope == "mismatch":
		return title + ": inventory or settings changed"
	case x.Pending != "" || action == "":
		return title + ": check before continuing"
	case x.ReviewChanged:
		return title + ": coordinator changed"
	case x.Status == "approval-required" && action == "next":
		return title + ": batch expired"
	case x.Status == "approval-required":
		return title + ": review this batch"
	case x.Status == "verified":
		return title + ": ready for the next review"
	case x.Status == "discarded":
		return title + " stopped"
	default:
		return title + " complete"
	}
}

// Keep host plan IDs visible when progress is blocked or uncertain.
// The pending host's work command already includes its full ID.
func (p printer) rolloutHosts(x rollout.Progress, verbose, showPlanIDs bool) {
	for i, b := range x.Batch {
		label := b.Host
		if x.Status == "verified" {
			// A resumed verification can leave other host reviews from
			// the previous batch. They need a fresh batch to proceed.
			label = "Earlier review for " + label
		}
		if b.Host == x.Canary {
			label += " (first Agent)"
		}
		if b.Endpoint > 0 {
			label += fmt.Sprintf(", environment %d", b.Endpoint)
		}
		p.heading(label)
		if b.PreviousImage != "" {
			p.raw("Previous image: " + b.PreviousImage)
		}
		if !b.Expires.IsZero() {
			p.field("Review deadline", b.Expires.UTC().Format("2 Jan 2006, 15:04:05 UTC"))
		}
		if verbose && plan.ValidID.MatchString(b.PreviousID) {
			p.raw("Previous container ID: " + b.PreviousID)
		}
		if (verbose || showPlanIDs || x.Pending != "") && (i != 0 || b.Host != x.Pending) && plan.ValidID.MatchString(b.PlanID) {
			p.raw("Host plan ID: " + b.PlanID)
		}
	}
	if len(x.Verified) == 0 {
		return
	}
	if !verbose {
		var names []string
		for _, v := range x.Verified {
			names = append(names, v.Host)
		}
		p.field(fmt.Sprintf("%d verified", len(names)), strings.Join(names, ", "))
		return
	}
	for _, v := range x.Verified {
		p.heading("Verified " + v.Host)
		if !v.Checked.IsZero() {
			p.text(v.Checked.UTC().Format("2 Jan 2006, 15:04:05 UTC"))
		}
		if plan.ValidID.MatchString(v.ContainerID) {
			p.raw("Container ID: " + v.ContainerID)
		}
		if plan.ValidID.MatchString(v.PlanID) {
			p.raw("Host plan ID: " + v.PlanID)
		}
	}
}

func (p printer) rolloutAction(x rollout.Progress, o options, action string) {
	if action == "status" {
		if x.Status == "discarded" {
			if len(x.Verified) > 0 {
				p.text("Verified Agents stay in place.")
			}
			p.text("Check for unused reviews on each Agent host.")
			p.raw(sudoCLI + "work --verbose")
			p.text("Match the host and full plan ID to an earlier batch of this rollout in the coordinator journal.")
			p.raw("/var/lib/stacksmith/operations.jsonl")
			p.text("Leave unmatched reviews alone.")
		} else {
			p.text("Confirm the environments in Portainer.")
		}
		return
	}
	if !safeInventoryPath(o.inventory) {
		p.warn("Check the inventory path on the coordinator before continuing.")
		return
	}
	switch {
	case strings.HasPrefix(action, "approve:"):
		p.next("After independent approval, start replacements now without another prompt", o.command("rollout", action)...)
		p.next("Or stop this rollout without contacting Agents. Unused reviews stay on the Agent hosts", o.command("rollout", "discard:"+x.Approval)...)
	case action == "resume":
		p.next("On the coordinator, verify without repeating the change", o.command("rollout", action)...)
	case action == "next":
		if len(x.Batch) > 0 {
			p.text("Unused reviews stay on the Agent hosts.")
		}
		label := "Review a fresh batch"
		if x.Status == "verified" {
			label = "After checking Portainer, review the next batch"
		}
		p.next(label, o.command("rollout", action)...)
		if id, ok := strings.CutPrefix(x.Discard, "rollout discard:"); ok && plan.ValidID.MatchString(id) {
			stop := "Or stop this rollout without contacting Agents."
			if len(x.Verified) > 0 {
				stop += " Verified Agents stay in place."
			}
			p.next(stop, o.command("rollout", "discard:"+id)...)
		} else if x.Scope == "" {
			p.next("To stop here, check the saved rollout", o.command("rollout", "status")...)
		}
	}
}
