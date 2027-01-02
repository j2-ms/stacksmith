package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Remember only the position of a bad flag. Its spelling may be private.
type unknownOption int

func (unknownOption) Error() string { return "unknown option; see --help" }

func (p printer) parseFailure(o options, args []string, err error) {
	i, ok := errors.AsType[unknownOption](err)
	if !ok || len(o.args) == 0 || slices.Equal(o.args, []string{"help"}) {
		p.failure(o.correctionScope(args), err)
		return
	}
	// Parse only for offline help. Never dispatch this request or use
	// an incomplete selection in a copyable example.
	tail := args[i+1:]
	hint, issue := parse(slices.Concat(args[:i], tail, []string{"-h"}))
	if issue != nil || !o.matchesHelpSelection(hint, tail) {
		if o.args[0] == "help" || slices.Contains(tail, "--help") || slices.Contains(tail, "-h") {
			p.text("Unknown option. Remove it to check the full selection.")
		} else {
			p.text("Unknown option. Remove it and add --help to check the full selection.")
		}
		return
	}
	p.failure(hint, err)
}

func (o options) matchesHelpSelection(hint options, tail []string) bool {
	// A positional word following the bad flag could have been its
	// value. Only --component adds a validated word to the task.
	before := o.args
	if before[0] == "help" {
		before = before[1:]
	}
	task := hint.args[1:]
	words := task
	if len(words) > 0 && slices.Contains(tail, "--component") {
		words = words[:len(words)-1]
	}
	if len(task) == 0 || !slices.Equal(before, words) {
		return false
	}
	preview := hint.preview
	if task[0] == "plan" && len(task) > 1 {
		task, preview = task[1:], true
	}
	// Validate a spelling suggestion against the destination as well.
	// Leave the original task untouched for the actual correction.
	if fixed := correction(task); fixed != "" && len(task) == 1 {
		task = []string{fixed}
	}
	name := helpTopic(task)
	remote := hint.host != "" || hint.all || hint.customInventory() && task[0] != "inventory" && task[0] != "rollout"
	return hint.checkHelpSelection(task, name, preview || remote && remotePreview(name), remote) == nil
}

// Parsing can stop before a trailing --inventory. A syntax hint must
// not silently select the default file (or the local host) in its place.
// Read only explicit destination flags, never an approval or task input.
func (o options) correctionScope(args []string) options {
	value := func(flag, fallback string) string {
		i := slices.Index(args, flag)
		if i < 0 {
			return fallback
		}
		if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") || slices.Contains(args[i+1:], flag) {
			return ""
		}
		return args[i+1]
	}
	o.host = value("--host", o.host)
	o.all = slices.Contains(args, "--fleet")
	o.inventory = value("--inventory", o.inventory)
	o.inventorySet = slices.Contains(args, "--inventory")
	return o
}

// Some selections are valid on their own but cannot be used for this
// task. Don't direct an operator to a different host or substitute a
// default catalogue. The diagnostics for scripts stay in the parser.
func (p printer) scopeFailure(o options, task []string, err error) bool {
	if len(task) == 0 {
		switch {
		case errors.Is(err, errInventorySelection):
			p.chooseInventoryHost(o, "status")
		case errors.Is(err, errPlanOnly):
			p.text("Name the change to preview. Add --plan after the task.")
		case errors.Is(err, errMissingTask):
			if o.config != "" {
				p.text("Use --config with init or join.")
			}
			if len(o.roots) != 0 {
				p.text("Use --catalog with catalog, secrets list, prepare or verify APP.")
			}
		default:
			return false
		}
		return true
	}
	cmd := task[0]
	remote := o.host != "" || o.all
	wrongScope := errors.Is(err, errInventorySelection) || errors.Is(err, errPlanOnly)
	switch {
	case cmd == "resume" && (errors.Is(err, errResumeTerminal) || wrongScope):
		p.text("Run this in a terminal on the original Linux host")
		p.raw("stacksmith resume")
		if len(task) > 1 {
			p.text("Enter a listed number or view NUMBER at the prompt.")
		} else if !remote && !o.inventorySet && !o.preview {
			p.text("For scripts, read the saved work there")
			p.raw(sudoCLI + "work --json")
		}
	case cmd == "work" && (errors.Is(err, errLocalWork) || wrongScope):
		p.text("Read saved work on the original Linux host")
		switch {
		case slices.Equal(task, []string{"work", "removal"}):
			p.raw(sudoCLI + "work removal")
		case len(task) > 1:
			p.raw(sudoCLI + "work --verbose")
		default:
			p.raw(sudoCLI + "work")
		}
	case cmd == "licenses" && (errors.Is(err, errLocalLicenses) || wrongScope):
		p.text("Read the license and notices for this copy")
		p.command(installedCLI, "licenses")
	case cmd == "version" && wrongScope:
		p.text("Check this copy of Stacksmith")
		p.command(installedCLI, "-v")
	case cmd == "rollout" && (errors.Is(err, errRolloutScope) || errors.Is(err, errPlanOnly)):
		p.text("Run rollout on the coordinator with its inventory. Choose hosts there.")
		if safeInventoryPath(o.inventory) {
			p.next("Check progress without starting a change", (options{inventory: o.inventory}).command("rollout", "status")...)
		}
	case errors.Is(err, errInventorySelection):
		switch {
		case cmd == "uninstall":
			p.text("Check removal on the installed Linux host")
			p.raw(sudoCLI + "work removal")
		case slices.Equal(task, []string{"update", "cli"}):
			p.text("Run update cli on the Linux host you want to update. Omit the inventory.")
		case cmd == "catalog" && len(task) == 1:
			p.text("Use catalog list --host NAME to read one host's catalogue.")
			if safeInventoryPath(o.inventory) {
				p.command(installedCLI, "inventory", "check", "--inventory", o.inventory)
			}
		default:
			p.chooseInventoryHost(o, helpTopic(task))
		}
	case errors.Is(err, errPlanOnly):
		p.text("This command has no change to preview. Omit --plan.")
	case errors.Is(err, errRemoteSearch) || errors.Is(err, errSearchHelp):
		if !remote && !o.customInventory() {
			p.text("Search by name, app ID or requirement. Omit URLs and control characters.")
			return true
		}
		p.text("For a remote search, use one word or an app ID.")
		if o.verbose {
			p.text("Use up to 1,000 characters from A-Z, a-z, 0-9 and @/._=- without spaces.")
		}
		if !o.all && o.validHelpSelection() && o.remotePaths() == nil {
			p.next("List apps on the selected host", withRoots(o.command("catalog", "list"), o.roots)...)
		}
	case errors.Is(err, errRemoteChange) || errors.Is(err, errRemotePrepare) || errors.Is(err, errFleetChange):
		if o.host != "" && o.all {
			p.text("Select one host or the whole fleet.")
			return true
		}
		if err := o.remotePaths(); err != nil {
			p.text(err.Error())
			return true
		}
		if cmd == "init" && len(task) == 1 {
			p.text("Choose server, combined or filter for the remote preview.")
			p.suggestHelp(o, "Compare installation options", "plan init")
			return true
		}
		p.text("Use plan before the command to preview changes over SSH.")
		if !o.validHelpSelection() {
			p.text("Check the inventory path.")
			return true
		}
		// The task was validated before this refusal. A snapshot is a
		// private record, so keep a placeholder even for a valid ID.
		if cmd == "restore" || cmd == "recover" {
			task = []string{cmd, snapshotExample(cmd, task[1])}
			if strings.HasSuffix(task[1], "@SNAPSHOT") {
				p.text("Replace SNAPSHOT with the ID on the backup receipt.")
			}
		}
		args := append([]string{"plan"}, task...)
		if o.config != "" {
			args = append(args, "--config", o.config)
		}
		p.command(o.command(withRoots(args, o.roots)...)...)
	case errors.Is(err, catalog.ErrInvalidID) && remote:
		p.text("Use the exact lowercase app ID from the host's catalogue.")
		if o.all {
			p.text("Look up IDs on one host at a time with catalog list --host NAME.")
		} else if o.validHelpSelection() && o.remotePaths() == nil {
			p.command(withRoots(o.command("catalog", "list"), o.roots)...)
		}
	case errors.Is(err, errSchedule):
		if slices.Equal(task, []string{"maintenance", "update", "server"}) {
			p.text("For Portainer Server, use update-server as one word.")
			if o.validHelpSelection() {
				p.command(o.command("plan", "maintenance", "update-server")...)
			} else if !remote && !o.inventorySet {
				p.raw("stacksmith maintenance update-server --plan")
			}
			return true
		}
		p.text("Choose install, enable, disable, update or update-server.")
		if o.args[0] == "help" {
			p.suggestHelp(o, "Compare maintenance actions", "maintenance")
		} else if o.validHelpSelection() {
			p.next("Check schedules and last runs", o.command("status")...)
		} else if !remote && !o.inventorySet {
			p.text("For the schedule and last run")
			p.raw("stacksmith maintenance")
		}
	default:
		return false
	}
	return true
}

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
		if action, host, ok := strings.Cut(target, ":"); ok && nearWord(action, "start") && fleet.ValidName(host) && !plan.ValidID.MatchString(host) {
			args[len(args)-1] = "start:" + host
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
