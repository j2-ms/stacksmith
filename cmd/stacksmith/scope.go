package main

import (
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
)

var (
	errSchedule           = errors.New("For the schedule and last run, use stacksmith maintenance on the host or stacksmith status for a report. Actions are install, enable, disable and update.")
	errResumeTerminal     = errors.New("Use stacksmith resume in a terminal on the original Linux host. For scripts, read saved work there with sudo stacksmith work --json.")
	errDiscardID          = errors.New("Use work discard with the full 64-character ID from work --verbose.")
	errApplyID            = errors.New("apply requires the full 64-character plan ID")
	errApplyUsage         = errors.New("expected apply --plan <id> on one host")
	errMissingTask        = errors.New("Name the task. Use init with --config or catalog with --catalog.")
	errComponentOrder     = errors.New("--component follows adopt")
	errReconciledID       = errors.New("supply each reconciled full plan ID exactly once")
	errLocalLicenses      = errors.New("licenses accepts only --json")
	errInventorySelection = errors.New("select --host or --fleet with --inventory")
	errPlanOnly           = errors.New("--plan requires a host change")
	errRemotePrepare      = errors.New("Preview remote file preparation with prepare APP --host NAME --catalog PATH --plan. Use the catalogue path on that Linux host.")
	errRemoteChange       = errors.New("unsupported remote operation")
	errRemoteSearch       = errors.New("unsupported remote argument")
	errSearchHelp         = errors.New("Choose a search term that works on the selected host.")
	errFleetChange        = errors.New("use an explicit host for changes")
	errRolloutScope       = errors.New("use rollout start:<canary>, status, next, approve:<id>, discard:<id> or resume with --inventory")
)

func terminalRequired(command string) error {
	if command == "resume" {
		return errResumeTerminal
	}
	return errors.New("Use catalog in a terminal. For scripts, use catalog list or catalog search TERM.")
}

// Reject mistakes here, before selecting an inventory, connecting to a
// host or requesting private access. In particular, an extra destination
// must never silently broaden a request to the whole fleet.
func (o *options) validateScope(args []string) error {
	if len(args) == 0 {
		if len(o.args) != 0 && o.args[0] == "plan" {
			return errors.New("Name the change to preview. For example, use plan adopt to check a baseline.")
		}
		return nil
	}
	cmd, target := o.localCommand()
	if cmd == "help" {
		return nil
	}
	if o.args[0] == "plan" && (!isChange(cmd) || cmd == "plan") {
		return errors.New("Only host changes can be previewed. See stacksmith plan --help.")
	}
	if err := validateProtectionTarget(cmd, target, false); err != nil {
		return err
	}
	if cmd == "work" && target == "discard" && (len(args) != 3 || !plan.ValidID.MatchString(args[2])) {
		return errDiscardID
	}
	if slices.Equal(args, []string{"maintenance", "update", "server"}) {
		return errSchedule
	}
	if len(args) > 2 && !(cmd == "work" && target == "discard") && cmd != "catalog" && cmd != "secrets" && cmd != "update" {
		return errors.New("Unexpected extra arguments. Check the command and target.")
	}
	if len(o.roots) != 0 {
		switch cmd {
		case "verify":
			if target == "" {
				return errors.New("Name the app to check with verify APP --catalog PATH. Omit --catalog for a host health check.")
			}
		case "prepare", "catalog", "secrets":
		default:
			return errors.New("Use --catalog only with catalog, secrets list, prepare or verify APP.")
		}
	}
	if o.config != "" && cmd != "init" && cmd != "join" {
		return errors.New("Use --config only with init or join.")
	}
	switch cmd {
	case "inventory":
		if target != "check" || o.host != "" || o.all {
			return errors.New("Use inventory check --inventory FILE to validate one file locally. This check never connects to a host.")
		}
	case "status", "discover", "export", "brief", "doctor":
		if target != "" {
			return errors.New("Choose a destination with --host NAME or omit it to check this host.")
		}
	case "version":
		if target != "" || o.host != "" || o.all {
			return errors.New("Version shows this copy of Stacksmith. Use stacksmith -v without a target.")
		}
	case "rollout":
		if err := rolloutAction(target); err != nil {
			return err
		}
	case "init":
		if target == "" && (o.preview || o.args[0] == "plan") ||
			target != "" && target != "server" && target != "combined" && target != "filter" {
			return errors.New("Choose server, combined or filter. For help choosing, use stacksmith setup on the Linux host.")
		}
		if target == "filter" && o.config != "" {
			return errors.New("The Docker socket filter takes no bootstrap settings. Omit --config.")
		}
	case "adopt":
		if !adopt.ValidComponent(target) {
			return errors.New("Choose portainer, agent, traefik, maintenance, applications or all.")
		}
	case "maintenance":
		if target == "" && !o.preview && o.args[0] != "plan" && !o.all && o.host == "" {
			break // choose a local schedule action interactively
		}
		if !maintenance.ValidTarget(target) {
			return errSchedule
		}
	case "join":
		if target == "" && (o.preview || o.args[0] == "plan" || o.host != "" || o.all) || target != "" && !base.ValidServer(target) {
			return errors.New("Use the configured Server's lowercase hostname without a scheme or port. Use join in a local Linux terminal for help.")
		}
	case "prepare", "verify":
		if (target != "" || cmd == "prepare") && !appID.MatchString(target) {
			return catalog.ErrInvalidID
		}
	case "catalog", "secrets":
		if o.all {
			return errors.New("Read one catalogue at a time. Choose --host NAME or use a local checkout.")
		}
		if cmd == "secrets" {
			if len(args) != 3 || target != "list" {
				return errors.New("Use secrets list APP to see the required inputs.")
			}
			if !appID.MatchString(args[2]) {
				return catalog.ErrInvalidID
			}
		} else if !(len(args) == 1 && o.host == "" || slices.Equal(args, []string{"catalog", "list"}) ||
			len(args) == 3 && target == "search" && strings.TrimSpace(args[2]) != "") {
			return errors.New("Use catalog list or catalog search TERM.")
		}
	}
	if o.host == "" && !o.all {
		return nil
	}
	if cmd == "prepare" && !o.preview && o.args[0] != "plan" {
		return errRemotePrepare
	}
	if err := o.remotePaths(); err != nil {
		return err
	}
	if cmd == "catalog" && target == "search" && !fleet.ValidArgument(args[2]) {
		return errRemoteSearch
	}
	// The SSH transport recognizes the command by its first word. Keep
	// option/value pairs and the relative order of catalogue roots intact.
	i := 0
	for i < len(o.remote) && strings.HasPrefix(o.remote[i], "--") {
		if o.remote[i] == "--plan" {
			i++
		} else {
			i += 2
		}
	}
	if i > 0 && i < len(o.remote) {
		end := i + 1
		for end < len(o.remote) && !strings.HasPrefix(o.remote[end], "--") {
			end++
		}
		o.remote = slices.Concat(o.remote[i:end], o.remote[:i], o.remote[end:])
	}
	return nil
}

func safeRemotePath(value string) bool {
	return path.IsAbs(value) && path.Clean(value) == value && fleet.ValidArgument(value)
}

func (o options) remotePaths() error {
	if o.config != "" && !safeRemotePath(o.config) {
		return errors.New("Use a clean absolute Linux path without spaces for --config on the remote host.")
	}
	for _, root := range o.roots {
		if !safeRemotePath(root) {
			return errors.New("Use a clean absolute Linux path without spaces for --catalog on the remote host.")
		}
	}
	return nil
}

func rolloutAction(target string) error {
	switch target {
	case "status", "resume", "next":
		return nil
	}
	op, arg, ok := strings.Cut(target, ":")
	switch op {
	case "discard":
		if ok && plan.ValidID.MatchString(arg) {
			return nil
		}
		return errors.New("Use discard:ID with the full ID shown for this action by rollout status.")
	case "approve":
		if ok && plan.ValidID.MatchString(arg) {
			return nil
		}
		return errors.New("Use approve:ID with the full 64-character batch approval ID from rollout status. Approval starts Agent replacements.")
	case "start":
		if ok && fleet.ValidName(arg) {
			return nil
		}
		return errors.New("Use start:HOST with the inventory name of the first Agent to upgrade.")
	}
	return errors.New("Choose rollout status, start:HOST, next, approve:ID, discard:ID or resume on the coordinator.")
}
