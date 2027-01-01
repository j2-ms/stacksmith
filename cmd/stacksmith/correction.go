package main

import (
	"strings"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// Suggest one unambiguous known spelling. Never reflect a misspelling or
// reinterpret an application, login, host, path or release as a command.
func correction(args []string) string {
	if len(args) > 1 && args[0] == "plan" {
		args = args[1:]
	}
	if len(args) == 0 || topics[helpTopic(args)].title != "" && len(args) == 1 {
		return ""
	}
	typed, prefix := args[0], ""
	if topics[typed].title != "" {
		switch typed {
		case "secrets":
			if len(args) > 1 && args[1] != "list" && nearWord(strings.ToLower(args[1]), "list") {
				return "secrets list"
			}
			return ""
		case "catalog", "init", "inventory", "maintenance", "uninstall", "update", "egress", "rollout", "work":
			prefix, typed = typed+" ", args[1]
			if prefix == "rollout " {
				typed, _, _ = strings.Cut(typed, ":")
			}
		default:
			return ""
		}
	}
	if len(typed) < 3 || len(typed) > 32 || topics[prefix+typed].title != "" {
		return ""
	}
	match := ""
	for topic := range topics {
		name, ok := strings.CutPrefix(topic, prefix)
		if !ok || strings.Contains(name, " ") || topic == "inspect" || topic == "socket-filter" {
			continue
		}
		if nearWord(strings.ToLower(typed), name) {
			if match != "" {
				return ""
			}
			match = topic
		}
	}
	// Preserve an exact subcommand when only its parent was misspelled.
	// Look it up in the index so a target, ID or path cannot be echoed.
	if match != "" && prefix == "" && len(args) > 1 {
		target := args[1]
		if match == "rollout" {
			target, _, _ = strings.Cut(target, ":")
		}
		action := match + " " + target
		if _, known := topics[action]; known {
			return action
		}
	}
	return match
}

// A help request is always local and needs no privilege. Keep only options
// that make sense for this topic, so following a correction cannot repeat a
// scope error, switch inventories or turn an example into an operation.
func (p printer) suggestHelp(o options, label, usage string) {
	task := strings.TrimPrefix(usage, "plan ")
	command, _, _ := strings.Cut(task, " ")
	if task == "brief" {
		p.briefNext(label, installedCLI, "brief", "--help")
		return
	}
	remote := o.host != "" || o.all
	if remote && !o.validHelpSelection() {
		return
	}
	selected := remote && supportsRemoteHelp(task, o.all)
	args := o.helpTarget(strings.Fields(usage), task)
	args = append(args, "--help")
	if usage == task && command != "plan" && (o.preview && isChange(command) || selected && remotePreview(task)) {
		if task == "update" && !selected {
			// Local update --plan asks which kind of update to preview.
			args = append(args, "--plan")
		} else {
			args = append([]string{"plan"}, args...)
		}
	}
	args = o.helpSelections(args, task, remote || o.customInventory() && supportsRemoteHelp(task, false))
	if selected {
		p.next(label, o.command(args...)...)
		return
	}
	if (command == "rollout" || command == "inventory" || supportsRemoteHelp(task, false)) && o.customInventory() && safeInventoryPath(o.inventory) {
		args = append(args, "--inventory", o.inventory)
	}
	p.next(label, append([]string{installedCLI}, args...)...)
}

// Keep only concrete selections that pass the same offline checks as help.
// Never copy a free-form query, private ID or approval from the failed request.
func (o options) helpTarget(args []string, task string) []string {
	raw := o.args
	for _, prefix := range []string{"help", "plan"} {
		if len(raw) > 0 && raw[0] == prefix {
			raw = raw[1:]
		}
	}
	if len(raw) == 3 && (task == "secrets list" || task == "secrets" && raw[1] == "list") && appID.MatchString(raw[2]) {
		return []string{"secrets", "list", raw[2]}
	}
	if len(raw) != 2 || raw[1] == "" {
		return args
	}
	target := raw[1]
	switch task {
	case "rollout start":
		if host, ok := strings.CutPrefix(target, "start:"); ok && fleet.ValidName(host) {
			args[len(args)-1] = target
		}
	case "prepare", "verify", "join", "adopt", "backup", "restore", "recover":
		if (options{}).checkHelpSelection([]string{task, target}, task, false, false) != nil {
			return args
		}
		if task == "adopt" {
			return append(args, "--component", target)
		}
		if task == "restore" || task == "recover" {
			target = snapshotExample(task, target)
		}
		return append(args, target)
	}
	return args
}

// Carry only valid, explicit options into the corrected help request.
// A typo must never produce an apply command, approval ID or erasure target.
func (o options) helpSelections(args []string, task string, remote bool) []string {
	command, _, _ := strings.Cut(task, " ")
	if remote && o.remotePaths() != nil {
		return args
	}
	switch command {
	case "prepare", "catalog", "secrets", "verify":
		if o.helpRootsValid(command, remote) {
			return withRoots(args, o.roots)
		}
	case "init", "join":
		if task != "init filter" && linuxHelpPath(o.config) {
			return append(args, "--config", o.config)
		}
		if !remote && args[0] != "plan" && o.config == "" && o.check != o.setup {
			if task == "init server" && o.check {
				return append(args, "--check")
			}
			if (task == "init server" || task == "init combined") && o.setup {
				return append(args, "--setup")
			}
		}
	case "update":
		if task == "update cli" {
			if o.candidate && o.commit == "" && cliupdate.ValidateCandidate(o.tag) == nil {
				return append(args, "--candidate", o.tag)
			}
			if !o.candidate && cliupdate.Validate(o.tag, o.commit) == nil {
				return append(args, "--tag", o.tag, "--commit", o.commit)
			}
		}
	case "export":
		if o.coverage {
			return append(args, "--coverage")
		}
	case "uninstall":
		if task == "uninstall all" && o.purge && !remote && !o.customInventory() {
			return append(args, "--purge")
		}
	}
	return args
}

// Commands use ASCII. Match a single insertion, deletion, substitution
// or transposition, without accepting a prefix as an instruction.
func nearWord(a, b string) bool {
	for len(a) != 0 && len(b) != 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	if len(a) != len(b) {
		return a[1:] == b
	}
	return len(a) == 0 || a[1:] == b[1:] ||
		len(a) > 1 && a[0] == b[1] && a[1] == b[0] && a[2:] == b[2:]
}
