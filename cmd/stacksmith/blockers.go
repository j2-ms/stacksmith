package main

import (
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

// Match only causes relevant to the original selection. Unknown or older
// diagnostics stay private on the peer. Never import remote prose.
func (o options) previewDiagnostics() []error {
	if o.asJSON || len(o.args) == 0 || o.args[0] != "plan" {
		return nil
	}
	cmd, target := o.localCommand()
	known := []error{control.ErrAdministrator, &control.InventoryError{OS: "linux"}}
	switch cmd {
	case "adopt":
		return append(known, adopt.ErrNoComponent)
	case "join":
		return append(known, base.ErrAgentSettings)
	case "maintenance", "update":
		return append(known, maintenance.ErrNoManagedRole, maintenance.ErrPython, maintenance.ErrNoTimer, maintenance.ErrUpdaterFiles)
	case "backup", "restore", "recover":
		return append(known, recovery.MissingSettingsFor(target))
	case "egress":
		return append(known, egress.ErrAccountMissing, egress.ErrAccountMismatch)
	}
	return known
}

func (p printer) previewProblem(o options, r fleet.Result) {
	p.warn("Preview blocked on " + r.Name)
	// The SSH account may be unprivileged. Never propose a change or send
	// another request. Make clear where the operator can check locally.
	switch {
	case errors.Is(r.PreviewFailure, control.ErrAdministrator):
		p.text("Check that the inventory selects an authorized administrator. SSH requests do not add sudo.")
	case errors.Is(r.PreviewFailure, fleet.ErrPreview):
		cmd, target := o.localCommand()
		switch {
		case cmd == "init" && (target == "server" || target == "combined"):
			p.text("Check Server requirements on that host")
			p.raw(sudoCLI + "init server --check")
		case cmd == "prepare":
			p.text("Check the catalogue and existing files on that host")
			p.command(withRoots([]string{"sudo", installedCLI, "verify", target}, o.roots)...)
		case cmd == "join":
			p.text("Check the Agent settings and access to Portainer Server from that host.")
			p.raw(bootstrapGuide + "join-an-agent")
		case cmd == "egress":
			p.text("Check the Iron Proxy installation on that host")
			p.raw(ironGuide)
		default:
			p.text("Check the services and outstanding issues on that host")
			p.raw(sudoCLI + "status")
		}
	default:
		selection := options{args: o.args, config: o.config, roots: o.roots, verbose: o.verbose}
		if _, ok := errors.AsType[*control.InventoryError](r.PreviewFailure); ok {
			p.text("Docker inventory incomplete. Check Docker and access to its local socket.")
			p.raw(sudoCLI + "status")
		} else {
			p.failure(selection, r.PreviewFailure)
		}
	}
}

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
	if p.usedReview(err, control.Receipt{ID: o.id}) || p.removalBlocker(o, err) {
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
	if path, ok := errors.AsType[recovery.MissingSettings](err); ok {
		explain("No recovery settings found. Check the app ID.")
		p.text("Expected file")
		p.raw(string(path))
		p.text("If backups should exist, check the mount and restore the original settings and password. Do not initialize a repository there.")
		p.text("For a new repository only")
		p.raw(recovery.ProvisionGuide)
		return true
	}
	if path, ok := errors.AsType[recovery.PasswordFileError](err); ok {
		explain("Check the private restic password file")
		p.raw(string(path))
		p.text("Keep the original password on one line. It must be at least 16 bytes.")
		return true
	}
	switch {
	case errors.Is(err, control.ErrReconciliation):
		explain("Cannot match this ID to an interrupted operation on this host. Check saved work and the journal on the original host.")
		p.raw(sudoCLI + "work --verbose")
		if o.verbose {
			p.raw("/var/lib/stacksmith/operations.jsonl")
		}
	case errors.Is(err, control.ErrUnreadableReview):
		explain("Cannot read the saved review. Check the ID and the original host.")
		p.raw(sudoCLI + "work --verbose")
	case errors.Is(err, control.ErrWorkNotFound):
		p.text("No record for that ID here. Check saved work on the original host")
		p.raw(sudoCLI + "work --verbose")
	case errors.Is(err, control.ErrWorkID), errors.Is(err, errDiscardID):
		p.text("Use the full 64-character ID from the original host")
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
	case errors.Is(err, maintenance.ErrStatusFile):
		explain("Cannot read the Portainer status URL saved during setup.")
		p.text("Check this private file")
		p.raw("/etc/stacksmith/status-url")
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
		explain("Cannot verify the updater or its settings. Check for missing files, incorrect ownership or unsafe permissions.")
		if o.verbose {
			p.raw("/usr/local/libexec/stacksmith-maintenance.py")
			p.raw("/etc/stacksmith-maintenance.json")
		}
		p.next("Check maintenance in a terminal on the affected host", "sudo", installedCLI, "maintenance")
	case errors.Is(err, base.ErrAgentSettings):
		explain("Check the Agent settings. Use server and optional forwardAgent. Keep Server access settings in a separate file.")
		if safeAbsolutePath(o.config) || safeRemotePath(o.config) {
			p.raw(o.config)
		} else if o.config == "" && cmd == "join" {
			p.raw(base.SetupFile)
		}
		p.text("Include an ACME email only with routing set to true.")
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
