package main

import (
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
)

// Lead with what happened. Show a new command only when both the evidence
// and the original selection allow it. A saved record never repeats a task.
func (p printer) taskOutcome(item control.WorkItem, host string, complete, full bool) {
	if item.Host != "" && item.Host != host {
		p.warn("This record belongs to another host. Check its history there.")
		return
	}
	if hasRecoveryOutcome(item) {
		return
	}
	// The reader already selected a record. Read-only checks still belong
	// here, even when the surrounding list suppresses action suggestions.
	p.guided = false
	p.componentResults(item.Components)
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
		if item.Action == "update" && item.Target == "cli" {
			p.text("Check the installed file offline before running Stacksmith again")
			p.raw("sudo stacksmith-recover")
			return
		}
		if item.Action != "" {
			p.next("Check the current host", installedCLI, "doctor")
		}
	case "applied":
		if !complete {
			return
		}
		switch item.Action {
		case "prepare":
			if item.MatchedCatalog == nil || len(item.Catalogs) == 0 {
				p.warn("Cannot match the original catalogue. Check the selected files and revision before verifying anything.")
				return
			}
			if item.MatchedCatalog.FileStatus == catalog.FilesNone {
				// The full view includes the original verification and
				// input names below the receipt. Don't print them twice.
				if full && item.Impact != nil && len(item.Impact.Verification) > 0 {
					p.text("Catalogue matched. No files to verify.")
				} else {
					p.text("No managed files declared.")
					p.operatorInputs(item.MatchedCatalog.Inputs)
				}
				p.text("Deployment and runtime health unchecked.")
				return
			}
			p.text("Check the prepared files. Deployment and runtime health are separate.")
			p.command(withRoots([]string{"sudo", installedCLI, "verify", item.Target}, item.Catalogs)...)
		case "init", "join":
			if setupChoice(item) {
				p.text("To find your sign-in and check the existing installation")
				p.shell("stacksmith setup")
			}
		case "update", "upgrade", "maintenance":
			if item.Action == "update" && item.Target == "cli" {
				p.next("Check which version is installed now", installedCLI, "-v")
			} else {
				p.next("Check the services now", installedCLI, "status")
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
			switch {
			case item.Action == "update" && item.Target == "":
				// An older bare update reviewed routine services. Never
				// direct that operator to today's CLI replacement.
				p.raw("stacksmith plan update --help")
			case item.Action == "uninstall" && item.Target == "purge":
				p.raw("stacksmith uninstall all --purge --help")
			case slices.Contains([]string{"maintenance", "egress", "update", "uninstall"}, item.Action):
				if _, known := topics[item.Action+" "+item.Target]; known {
					p.command(installedCLI, item.Action, item.Target, "--help")
				}
			case slices.Contains([]string{"adopt", "prepare", "backup", "restore", "recover", "upgrade"}, item.Action):
				p.command(installedCLI, item.Action, "--help")
			}
		}
	}
}

func setupChoice(item control.WorkItem) bool {
	return item.Action == "init" && (item.Target == "server" || item.Target == "combined") ||
		item.Action == "join" && base.ValidServer(item.Target)
}
