package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func (p printer) render(result any, o options, code int) {
	switch x := result.(type) {
	case string:
		// Trusted embedded license texts must be byte-identical offline.
		fmt.Fprint(p.out, x)
	case map[string]any:
		p.text("Stacksmith " + version)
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
		p.findings(x, o.verbose)
		p.followUp(o)
	case brief:
		p.brief(x, o.verbose)
		p.followUp(o)
	case []catalog.Entry:
		p.catalogue(x, o)
	case catalog.Preparation:
		p.preparation(x)
		if o.args[0] == "verify" {
			p.text("Local preparation verified. Check runtime health separately.")
		}
	case plan.Plan:
		p.review(x, o)
	case control.Receipt:
		p.receipt(x, o)
	case rollout.Progress:
		p.rollout(x, o)
	}
}

func (p printer) failure(o options, err error) {
	p.warn("Stacksmith" + p.sep() + "Request failed")
	if errors.Is(err, context.Canceled) {
		p.text("Interrupted.")
	} else if helpTopic(o.args) == "uninstall" {
		p.detail(err.Error())
	} else {
		p.text(err.Error())
	}
	switch {
	case errors.Is(err, catalog.ErrAmbiguous):
		p.text("Compare the sources, then pass just one --catalog path.")
		p.next("Find the sources", withRoots(o.command("catalog", "search", o.args[len(o.args)-1]), o.roots)...)
	case len(o.args) > 0 && o.args[0] == "apply":
		p.text("If the receipt is missing, the outcome is uncertain. Do not replay. Check the host and its journal first.")
		p.raw("/var/lib/stacksmith/operations.jsonl")
	case len(o.args) > 0 && o.args[0] == "rollout":
		p.text("Check the pending host and its journal before continuing.")
		p.next("Review coordinator progress", o.command("rollout", "status")...)
	case helpTopic(o.args) == "update cli" || strings.Contains(err.Error(), "cannot verify"):
		p.text("Confirm the approved tag and commit, access to GitHub and trusted curl and Cosign. Stop on any verification mismatch.")
	case len(o.args) > 0 && o.args[0] == "inspect":
		p.text("Check Tailscale SSH access and /usr/bin/python3 on the destination. No adoption is required.")
	case len(o.args) > 0 && topics[helpTopic(o.args)].usage != "":
		p.next("Review usage", append([]string{"stacksmith"}, append(strings.Fields(helpTopic(o.args)), "--help")...)...)
	default:
		p.next("See available commands", "stacksmith", "--help")
	}
}

func (p printer) catalogue(entries []catalog.Entry, o options) {
	p.title(fmt.Sprintf("%d apps", len(entries)))
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.ID]++
	}
	for _, e := range entries {
		p.text(e.ID + p.sep() + e.Name + p.sep() + e.Access)
		if counts[e.ID] > 1 || o.verbose || len(o.roots) > 1 {
			p.raw(e.Root)
		}
		if counts[e.ID] > 1 && o.host == "" {
			p.command("stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
		}
	}
	if len(entries) == 0 {
		p.text("Check the catalogue directory and search term.")
	} else if slices.ContainsFunc(entries, func(e catalog.Entry) bool { return counts[e.ID] > 1 }) {
		p.text("Duplicate app IDs. Select one reviewed source with --catalog.")
	} else if o.host == "" {
		e := entries[0]
		p.next("See deployment inputs", "stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
	}
}

func (p printer) preparation(x catalog.Preparation) {
	p.title(x.Entry.Name + p.sep() + x.Entry.Access)
	p.text("Source and Compose file")
	p.raw(x.Entry.Root)
	p.raw(x.Entry.ComposePath)
	if len(x.Entry.Requires) > 0 {
		p.text("Needs " + strings.Join(x.Entry.Requires, ", "))
	}
	if len(x.Secrets) > 0 {
		p.text("Generated names " + strings.Join(x.Secrets, ", "))
	}
	if len(x.Inputs) > 0 {
		p.text("Supply privately " + strings.Join(x.Inputs, ", "))
	}
	if x.Handoff != "" {
		p.text("Private handoff path")
		p.raw(x.Handoff)
	}
	if len(x.Secrets)+len(x.Inputs) == 0 {
		p.text("No variables declared. Check the application guide.")
	}
	p.text("Recovery" + p.sep() + x.Entry.Backup)
}

// Impact descriptions can contain absolute paths or long digests. Keep
// these on their own logical lines even in a narrow terminal.
func (p printer) detail(s string) {
	words := strings.Fields(s)
	start := 0
	for i, word := range words {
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

func (p printer) review(x plan.Plan, o options) {
	p.title(x.Host + p.sep() + "Review " + x.Request.Action + " " + x.Request.Target)
	if x.Request.ChangesCLI() && o.host == "" {
		p.text("Current CLI " + version)
		if x.Request.Action == "update" {
			p.text("Resolve pending operations before approval. Other plans bound to this executable need fresh review after replacement.")
		}
	}
	p.text("Saved a private plan. No change applied.")
	if x.Request.Config != "" {
		p.text("Private bootstrap settings")
		p.raw(x.Request.Config)
	}
	for _, root := range x.Request.Catalogs {
		p.text("Catalogue")
		p.raw(root)
	}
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
	i := x.Impact
	section("Changes", i.Changes)
	section("Preserved", i.Preserves)
	section("Restarts", i.Restarts)
	p.text("Downtime" + p.sep() + i.Downtime)
	if i.BackupRequired {
		p.warn("Verified backup required")
	} else if x.Request.ChangesCLI() && x.Request.Action == "update" {
		p.text("The current executable is saved before replacement.")
	} else {
		p.text("No backup required by this plan")
	}
	section("Recovery", []string{i.Recovery})
	section("Verification", i.Verification)
	if x.Request.Action == "prepare" {
		if o.host == "" {
			p.command(withRoots([]string{"sudo", "stacksmith", "verify", x.Request.Target}, x.Request.Catalogs)...)
		} else if len(o.args) == 3 && len(o.roots) > 0 {
			p.command(withRoots(o.command("verify", o.args[2]), o.roots)...)
		}
	}
	p.raw("")
	p.title("Single-use plan ID")
	p.raw(x.ID)
	p.text("Expires " + x.Expires.Format(time.RFC3339))
	if plan.ValidID.MatchString(x.ID) && time.Now().Before(x.Expires) {
		args := o.command("apply", "--plan", x.ID)
		if o.host == "" {
			if x.Request.ChangesCLI() {
				args[0] = "/usr/local/bin/stacksmith"
			}
			args = append([]string{"sudo"}, args...)
		}
		p.next("Only after separate approval on "+x.Host, args...)
	} else {
		p.warn("Plan invalid or expired. Review a fresh plan.")
	}
}

func (p printer) receipt(x control.Receipt, o options) {
	p.title(x.Host + p.sep() + x.Action + " " + x.Target + " " + x.Status)
	p.raw(x.ID)
	switch {
	case x.Action == "uninstall":
		p.text("Removed the CLI only. No services stopped. Retained state and backups are still on this host.")
		p.next("Check for other copies", "type", "-a", "stacksmith")
	case x.Action == "update" && x.Target == "cli":
		p.text("Previous executable")
		p.raw(x.Previous)
		p.text("Review fresh plans for outstanding work.")
		p.next("Confirm "+x.Tag, "/usr/local/bin/stacksmith", "--version")
	case x.Action == "prepare":
		if len(x.Catalogs) == 0 {
			p.text("Verify the app on the host using the catalogue in the reviewed plan.")
		} else {
			p.next("Check local files", withRoots([]string{"sudo", "stacksmith", "verify", x.Target}, x.Catalogs)...)
		}
	default:
		p.next("Check health and access", o.command("doctor")...)
	}
}

func (p printer) rollout(x rollout.Progress, o options) {
	p.title("Agent rollout" + p.sep() + x.Status)
	if x.Status == "idle" {
		p.text("No rollout saved. Confirm the server upgrade before choosing a canary.")
		return
	}
	if x.Pending != "" {
		p.warn("Unconfirmed apply on " + x.Pending + ". Check that host and its journal before verifying. Never replay.")
		p.raw("/var/lib/stacksmith/operations.jsonl")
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
	switch x.Status {
	case "approval-required":
		if !plan.ValidID.MatchString(x.Approval) {
			p.warn("Invalid approval ID. Stop and check the saved rollout.")
			return
		}
		action := "approve:" + x.Approval
		label := "Only after batch approval"
		for _, b := range x.Batch {
			if !time.Now().Before(b.Expires) {
				action = "next"
				label = "Expired. Stage for fresh review"
				break
			}
		}
		p.next(label, o.command("rollout", action)...)
	case "verification-required":
		p.next("Verify without replay", o.command("rollout", "resume")...)
	case "verified":
		p.next("Stage the next batch for review", o.command("rollout", "next")...)
	case "complete":
		p.text("Confirm the environments in Portainer.")
	}
}
