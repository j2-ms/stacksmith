package main

import "strings"

// Suggest one unambiguous known spelling. Never reflect a misspelling or
// reinterpret an application, login, host, path or release as a command.
func correction(args []string) string {
	if len(args) > 1 && args[0] == "plan" {
		args = args[1:]
	}
	if len(args) == 0 || topics[helpTopic(args)].usage != "" && len(args) == 1 {
		return ""
	}
	typed, prefix := args[0], ""
	if topics[typed].usage != "" {
		switch typed {
		case "secrets":
			if len(args) > 1 && args[1] != "list" && nearWord(strings.ToLower(args[1]), "list") {
				return "secrets list"
			}
			return ""
		case "catalog", "init", "inventory", "maintenance", "uninstall", "update", "egress", "rollout", "work":
			prefix, typed = typed+" ", args[1]
		default:
			return ""
		}
	}
	if len(typed) < 3 || len(typed) > 32 || topics[prefix+typed].usage != "" {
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
		action := match + " " + args[1]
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
	args := append(strings.Fields(usage), "--help")
	if o.host != "" || o.all {
		if !o.validHelpSelection() {
			return
		}
		if supportsRemoteHelp(task, o.all) {
			if usage == task && remotePreview(task) {
				args = append([]string{"plan"}, args...)
			}
			p.next(label, o.command(args...)...)
			return
		}
	}
	if (command == "rollout" || command == "inventory") && o.customInventory() && safeInventoryPath(o.inventory) {
		args = append(args, "--inventory", o.inventory)
	}
	p.next(label, append([]string{installedCLI}, args...)...)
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
