package main

import (
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Lead with what happened. Show a new command only when both the evidence
// and the original selection allow it. A saved record never repeats a task.
func (p printer) taskOutcome(item control.WorkItem, host string, complete bool) {
	if item.Recovery != nil {
		return
	}
	p.componentResults(item.Components)
	if item.Host != "" && item.Host != host {
		p.warn("This record belongs to another host. Check its history there.")
		return
	}
	switch item.Status {
	case "failed", "uncertain":
		if item.StoppedBefore == "" {
			switch {
			case item.Journal == "started":
				p.text("The journal confirms a start. The last completed step is unknown.")
			case item.Marker == "present" && item.Journal == "absent":
				p.text("The decision was recorded. The journal cannot confirm whether the task started.")
			}
		}
		p.warn("Preserve the receipt and journal. Check the host with its owner. Do not replay this change.")
		if item.Action == "uninstall" {
			p.offlineRemoval(item.Target, item.ID)
			if complete && item.Status == "failed" && item.StoppedBefore == "unlink" {
				p.text("Compare the protected executable with the SHA-256 from your saved review.")
				p.raw("sha256sum /usr/local/bin/stacksmith")
				p.text("If it matches, check remaining CLI dependencies and hand off the callers.")
				p.raw(sudoCLI + "work removal")
			}
			return
		}
		p.raw(sudoCLI + "doctor")
		if plan.ValidID.MatchString(item.ID) {
			p.command("sudo", installedCLI, "work", item.ID)
		}
	case "applied":
		p.text("The final receipt confirms this change. Check the result on the host.")
		if !complete {
			return
		}
		switch item.Action {
		case "prepare":
			if !item.CatalogMatches || len(item.Catalogs) == 0 {
				p.warn("Cannot match the original catalogue. Check the selected files and revision before verifying anything.")
				p.planSources("", item.Catalogs)
				return
			}
			p.text("Check the prepared files using the original catalogue. Deployment and runtime health are separate.")
			p.command(withRoots([]string{"sudo", installedCLI, "verify", item.Target}, item.Catalogs)...)
		case "init", "join":
			if setupChoice(item) {
				p.text("To find your sign-in and check the existing installation")
				p.shell("stacksmith setup")
			}
		}
	case "expired", "superseded":
		if !complete || item.Host == "" || item.Marker != "absent" || item.Journal != "absent" {
			return
		}
		if setupChoice(item) {
			p.text("No services started from this review. Check the original settings before continuing.")
			if item.Config != "" {
				p.command("sudo", installedCLI, item.Action, item.Target, "--config", item.Config, "--plan")
			} else {
				p.shell("stacksmith setup")
			}
		} else if item.Status == "expired" && !(item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v")) {
			p.text("For a fresh review, check the original choices for " + savedTaskName(item) + ".")
			if slices.Contains([]string{"maintenance", "adopt", "prepare", "backup", "restore", "recover", "upgrade", "egress", "update", "uninstall"}, item.Action) {
				p.command("stacksmith", item.Action, "--help")
			}
		}
	}
}

func setupChoice(item control.WorkItem) bool {
	return item.Action == "init" && (item.Target == "server" || item.Target == "combined") ||
		item.Action == "join" && base.ValidServer(item.Target)
}
