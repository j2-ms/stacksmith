package main

import (
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

// Translate only known history diagnostics. A failed operation can carry
// more specific recovery evidence, which must survive intact.
func workReason(reason string) string {
	switch reason {
	case "Journal entry without a consumed marker.":
		return "The journal shows activity but the record of this attempt is missing."
	case "Consumed marker unreadable or inconsistent with the saved plan.":
		return "Cannot confirm whether this review was used."
	case "Consumed marker and journal start disagree.":
		return "The recorded attempt and journal disagree about which operation started."
	case "Consumed marker without a final receipt.":
		return "This review was used. No final receipt."
	case "Review discarded. No action started from it. Settings were kept.":
		return "Nothing started from this review. Settings were kept."
	default:
		return reason
	}
}

// A locally verified no-change preview records a past comparison. Show its
// evidence without turning the original checks into instructions to apply.
func (p printer) earlierCheck(item control.WorkItem, verbose bool) {
	i := item.Impact
	switch {
	case item.Action == "prepare":
		verified := false
		for _, check := range i.Verification {
			p.detail(check)
			verified = verified || strings.HasPrefix(check, "Verified existing private handoff /")
		}
		if verified && appID.MatchString(item.Target) && len(item.Catalogs) > 0 {
			p.text("To check the files against the current catalogue")
			p.command(withRoots([]string{"sudo", installedCLI, "verify", item.Target}, item.Catalogs)...)
		}
	case item.Action == "adopt":
		var matched []string
		for _, line := range i.Preserves {
			if name, ok := strings.CutSuffix(line, " baseline"); ok {
				matched = append(matched, name)
			}
		}
		if len(matched) > 0 {
			p.field("Matched baselines", strings.Join(matched, ", "))
		}
	case item.Action == "maintenance" && item.Target == "disable":
		const timer = discovery.TimerName + " is already disabled. Apply only verifies it"
		// Preserve warnings even when the timer was already off. Its
		// service could still be running or have left recovery pending.
		for _, line := range i.Preserves {
			switch line {
			case "Core " + timer:
				p.text("The timer was inactive and disabled at boot, with no next run.")
			case "legacy " + timer:
				p.text("The legacy timer was inactive and disabled at boot, with no next run. Only its owner should resume it.")
			case "the service, its result, updater files and journals", "workloads, images, volumes and other schedulers":
			case "Maintenance journal unreadable. Recovery status remains unknown":
				p.warn("Could not read the journal. Recovery status was unknown.")
			default:
				if state, running := strings.CutPrefix(line, "The service is "); running {
					if state, known := strings.CutSuffix(state, ". An in-flight update can still change workloads"); known {
						p.warn("The service was " + state + ". An update could still change workloads.")
						continue
					}
				}
				if services, pending := strings.CutPrefix(line, "Pending recovery remains for "); pending {
					p.warn("Recovery was pending for " + services + ".")
					continue
				}
				p.warn(explanation(line))
			}
		}
		if verbose {
			p.text("Before resuming, check for outstanding recovery. A missed run can start immediately.")
		}
	case item.Action == "upgrade":
		for _, line := range i.Preserves {
			if service, ok := strings.CutSuffix(line, " is current."); ok {
				p.text(service + " was current.")
			} else if service, ok := strings.CutSuffix(line, " are current."); ok {
				p.text(service + " were current.")
			}
		}
		if verbose {
			for _, line := range i.Verification {
				if strings.Contains(line, "Confirm authenticated connectivity separately in Portainer.") {
					p.text("Confirm Agent access separately in Portainer.")
				}
			}
		}
	case item.Action == "egress" && item.Target == "init":
		p.text("Checked the Iron Proxy certificate, signing key, policy and file permissions.")
		if verbose {
			for _, line := range i.Preserves {
				if strings.Contains(line, "IRON_PROXY_CONFIG_DIR=") {
					p.detail(line)
				}
			}
		}
	case item.Action == "uninstall" && item.Target == "services":
		p.text("No managed services needed removal. The CLI and data stayed in place.")
		if verbose {
			heading := false
			for _, line := range i.Preserves {
				if line != "The installed Stacksmith CLI" {
					if !heading {
						p.heading("Retained at preview")
						heading = true
					}
					p.detail(line)
				}
			}
		}
	default:
		if verbose {
			for _, line := range i.Verification {
				p.detail(line)
			}
		}
	}
}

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
	if item.Host == host && host != "" && item.Action == "uninstall" && item.Target == "purge" &&
		item.Marker == "absent" && item.Journal == "absent" &&
		slices.Contains([]string{"unused", "discarded", "superseded", "expired"}, item.Status) {
		// A historical client may not have saved the separate inventory.
		// Listing a record does not read that file or establish its presence.
		p.retainedInventory(item.ID)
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
