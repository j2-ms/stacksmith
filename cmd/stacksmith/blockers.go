package main

import (
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

const (
	ironGuide        = "https://github.com/j2-ms/stacksmith/blob/main/docs/iron-proxy.md#prepare-once"
	coordinatorGuide = "https://github.com/j2-ms/stacksmith/blob/main/internal/rollout/README.md#prepare-one-trusted-coordinator"
)

// Give the same first step on a direct request and on return. Never
// replace a receipt, a lost reply or an uncertain dispatch with advice
// about a prerequisite. Scripts keep the original error and exit code.
func (p printer) localBlocker(o options, err error) bool {
	if _, attempted := errors.AsType[*control.ApplyError](err); attempted || o.host != "" || o.all {
		return false
	}
	if p.usedReview(err, control.Receipt{ID: o.id}) || p.rolloutBlocker(o, err) {
		return true
	}
	cmd, target := o.localCommand()
	explain := func(message string) {
		if cmd == "apply" {
			p.text("Change did not start.")
			message = strings.TrimPrefix(message, "Change did not start. ")
		}
		p.text(message)
	}
	switch {
	case errors.Is(err, control.ErrUnreadableReview):
		explain("Cannot read the saved review. Check the ID and the original host.")
		p.raw(sudoCLI + "work --verbose")
	case errors.Is(err, control.ErrDiscardReview):
		p.text("Only an unused review on this host can be discarded.")
		if len(o.args) == 3 && plan.ValidID.MatchString(o.args[2]) {
			p.checkOutcome(control.Receipt{}, o.args[2])
		} else {
			p.raw(sudoCLI + "work")
		}
	case errors.Is(err, recovery.ErrBackupRequired):
		explain(explanation(err.Error()))
		p.next("Preview a separate encrypted backup", "sudo", installedCLI, "backup", "portainer", "--plan")
	case errors.Is(err, adopt.ErrNoComponent):
		explain("No matching components found. Check what Stacksmith detected on this host")
		p.raw(sudoCLI + "discover")
	case errors.Is(err, maintenance.ErrNoManagedRole):
		explain("Could not identify a managed Portainer Server or Agent. Check Docker and the installed services")
		p.raw(sudoCLI + "status")
	case errors.Is(err, maintenance.ErrAgentOnlyServerUpdate):
		explain("This host runs a Portainer Agent. On the host running Portainer Server, review the update")
		p.raw(sudoCLI + "update server --plan")
	case errors.Is(err, maintenance.ErrPython):
		explain("Maintenance needs Python 3.10 or newer. Check the system copy")
		p.raw("/usr/bin/python3 --version")
	case errors.Is(err, maintenance.ErrNoTimer):
		explain("No maintenance timer identified. Check this host for missing or incomplete settings")
		p.raw(sudoCLI + "status")
	case errors.Is(err, maintenance.ErrUpdaterFiles):
		explain("Cannot verify the installed updater and its settings. Check the installation and file ownership.")
		if o.verbose {
			p.raw("/usr/local/libexec/stacksmith-maintenance.py")
			p.raw("/etc/stacksmith-maintenance.json")
		}
		p.raw(sudoCLI + "status")
	case errors.Is(err, base.ErrAgentSettings):
		explain("Check the Agent settings. Use server and optional forwardAgent. Remove Server access settings.")
		if safeAbsolutePath(o.config) {
			p.raw(o.config)
		} else if o.config == "" && cmd == "join" {
			p.raw(base.SetupFile)
		}
		p.text("For local routing, set routing to true and supply an ACME email.")
		if o.verbose {
			p.raw(bootstrapGuide + "join-an-agent")
		}
	case errors.Is(err, egress.ErrAccountMissing), errors.Is(err, egress.ErrAccountMismatch):
		explain("Iron Proxy needs the stacksmith-iron system user and a matching private group. Check both before creating either.")
		if o.verbose {
			p.raw("getent passwd stacksmith-iron")
			p.raw("getent group stacksmith-iron")
		}
		p.raw(ironGuide)
	case errors.Is(err, rollout.ErrSettings), errors.Is(err, rollout.ErrToken):
		if errors.Is(err, rollout.ErrSettings) {
			explain("Check the coordinator settings. The file must be private and owned by root.")
			p.raw("/etc/stacksmith/rollout.json")
		} else {
			explain("Check that this private, root-owned file contains one Portainer access token.")
			p.raw("/etc/stacksmith/rollout-key")
		}
		if o.verbose {
			p.text("Use mode 0600. Keep the token on the coordinator.")
		}
		p.raw(coordinatorGuide)
	case errors.Is(err, recovery.ErrNoReceipt) && (cmd == "restore" || cmd == "recover") &&
		recovery.ValidateTarget("recover", target, false) == nil && !strings.Contains(target, "@"):
		explain("No local backup receipt found for " + target + ". Check the app and host.")
		p.text("On a replacement host, replace SNAPSHOT with the full Snapshot ID from the independent receipt.")
		p.raw(sudoCLI + "recover " + target + "@SNAPSHOT --plan")
	default:
		return false
	}
	return true
}

// Another session can consume the selected ID after the picker opens.
// When the interrupted task is known, prefer its offline recovery check.
func (p printer) usedReview(err error, r control.Receipt) bool {
	switch {
	case errors.Is(err, control.ErrJournalReview):
		p.warn("The journal records an attempt but its start marker is missing. Do not replay.")
	case errors.Is(err, control.ErrUsedReview):
		p.warn("This review may already have been used. Do not replay.")
	default:
		return false
	}
	p.checkOutcome(r, r.ID)
	return true
}
