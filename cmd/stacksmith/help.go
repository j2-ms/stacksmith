package main

import (
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

// Examples are arguments, never shell snippets. Keep the task's effect
// separate from the command so an explicit preview can lead with its limit.
type topic struct {
	title, effect, example string
}

// Keep the legacy spelling in examples for operators returning to it.
func serverUpdateTopic(command string) topic {
	return topic{
		"Update Portainer Server only",
		"The installed updater may restart Portainer and migrate its database. Test your restore procedure first.",
		command + " --plan",
	}
}

var topics = map[string]topic{
	"inspect": {
		"Check an installed host",
		"Remote inspection has retired. Sign in to the Linux host as usual.",
		"inventory --help"},
	"status": {
		"See what's running",
		"Check Docker, Tailscale and scheduled maintenance. Exit 2 means some checks were incomplete.",
		"status"},
	"discover": {
		"Find services and their owners",
		"Check which containers Stacksmith recognizes before recording a baseline. Use --json for the full inventory.",
		"discover --verbose"},
	"doctor": {
		"Check health and access",
		"Exit 2 means a check failed or couldn't finish. Use --verbose for evidence. For counts without resource names, use brief.",
		"doctor"},
	"brief": {
		"Count health checks",
		"The summary omits resource names, addresses and messages. Results with --host or --fleet still identify inventory hosts. Keep the whole result private. Share only reviewed counts. Use doctor privately for names.",
		"brief"},
	"export": {
		"Propose a private inventory",
		"Save the output separately. Never redirect into the file you are reading. The --coverage report includes the selection and incomplete checks.",
		"export"},
	"inventory": {
		"Set up a private inventory",
		"Save fleet.yml in this directory or use --inventory FILE. Check the file offline before connecting.",
		"inventory check"},
	"inventory check": {
		"Check an inventory offline",
		"Validate the file without contacting hosts. Use --verbose for addresses and projects or --json for a private copy to compare.",
		"inventory check"},
	"verify": {
		"Check a host or prepared app",
		"With no app, check host health. Name an app to check its existing files and permissions. Deployment and runtime health need separate checks.",
		"verify"},
	"catalog": {
		"Choose an app for Portainer",
		"Browse a reviewed catalogue and see which inputs the app needs. No app code runs.",
		"catalog"},
	"catalog list": {
		"List apps in a reviewed catalogue",
		"Use a reviewed checkout. No app code runs.",
		"catalog list"},
	"catalog search": {
		"Find an app",
		"Search names, IDs and requirements in a reviewed catalogue. No app code runs.",
		"catalog search paper"},
	"secrets": {
		"See which inputs an app needs",
		"List secret names and the files Stacksmith can prepare. No secrets are generated or shown.",
		"secrets list paperless"},
	"plan": {
		"Preview a change",
		"Save a private review on the original host. The change needs separate approval. Return with resume or discard the unused review with work discard.",
		"plan adopt --component maintenance"},
	"adopt": {
		"Record a baseline",
		"Save the current setup for comparison. Existing owners keep control and services stay running.",
		"adopt"},
	"setup": {
		"Set up Portainer",
		"Use Tailscale on the host and browser device. Use a private terminal with sudo. After a disconnect or reinstall, return to check services and saved settings.",
		"setup"},
	"init": {
		"Choose what to install",
		"Use server for Portainer and Traefik, combined to include a local Agent, or filter for the Docker socket filter alone. For a first host, start with setup.",
		"init"},
	"init server": {
		"Run Portainer Server and Traefik",
		"Check Docker names and Traefik ports before entering credentials. Exit 2 means a resource was blocked or unchecked.",
		"init server --check"},
	"init combined": {
		"Run Portainer Server with a local Agent",
		"Traefik serves HTTPS. Only the local Agent gets the Docker socket. Register portainer_agent:9001 once in Portainer. No forwarding is needed.",
		"init combined --setup"},
	"init filter": {
		"Limit what Traefik can read from Docker",
		"Installation enables the socket now and at boot. Testing an existing socket may start the filter. Existing mounts stay in place. Connect Traefik separately.",
		"init filter --plan"},
	"join": {
		"Connect this host to a Portainer Server",
		"The Server will control Docker through the Agent. Check its hostname before allowing contact. Have the Server's shared secret and a private route ready.",
		"join"},
	"prepare": {
		"Prepare app files for Portainer",
		"Create only the declared directories and private files for a new deployment. Portainer deploys the app. Preserve existing credentials and volumes when migrating.",
		"prepare paperless --plan"},
	"maintenance": {
		"Check, pause or resume the schedule",
		"Check the timer and last result. Enter keeps the schedule.",
		"maintenance"},
	"maintenance install": {
		"Install the service updater",
		"The new timer starts disabled. Use maintenance enable separately to schedule updates.",
		"maintenance install --plan"},
	"maintenance disable": {
		"Pause scheduled maintenance",
		"Stop and disable the recognized timer. A running update continues. A missed run may start immediately when you resume.",
		"maintenance disable --plan"},
	"maintenance enable": {
		"Resume scheduled maintenance",
		"A missed run can start immediately. Check for a competing scheduler before enabling the installed timer.",
		"maintenance enable --plan"},
	"maintenance update": {
		"Run routine service maintenance",
		"The installed updater may restart Traefik or the Agent. Portainer Server and the CLI stay in place.",
		"maintenance update --plan"},
	"upgrade": {
		"Review service upgrades",
		"Check which managed services would restart and how long they may be down. Apps, the CLI and the schedule stay in place.",
		"upgrade --plan"},
	"update": {
		"Update Stacksmith",
		"Install the latest signed stable CLI. Services keep running.",
		"update"},
	"update cli": {
		"Update the installed CLI",
		"Stacksmith saves the previous executable. Services keep running.",
		"update cli --plan"},
	"update server":             serverUpdateTopic("update server"),
	"maintenance update-server": serverUpdateTopic("maintenance update-server"),
	"uninstall": {
		"Choose what to remove",
		"Check dependencies before removing the CLI, managed services or both. Settings, credentials, volumes and backups stay in place by default.",
		"uninstall"},
	"uninstall cli": {
		"Remove the CLI only",
		"Services, settings and data stay in place. Check the filter, observer, other hosts and external jobs first.",
		"uninstall cli --plan"},
	"uninstall services": {
		"Remove managed services and schedules",
		"Keep the CLI, settings, data and backups. Resolve shared dependencies before stopping services.",
		"uninstall services --plan"},
	"uninstall all": {
		"Remove managed services and the CLI",
		"Stop managed services and schedules before removing the CLI. Keep data by default. Only --purge requests a separate, irreversible erasure review.",
		"uninstall all --plan"},
	"backup": {
		"Back up an app",
		"Create and verify an encrypted snapshot. Portainer's archive excludes deployed workloads. Other apps need a fresh export. Keep the repository password separately.",
		"backup portainer --plan"},
	"restore": {
		"Rehearse a restore",
		"Stage a private plaintext copy without replacing live data. Use the latest local receipt or append @SNAPSHOT with the full snapshot ID.",
		"restore portainer --plan"},
	"recover": {
		"Recover an app on a replacement host",
		"Stage a private plaintext archive without replacing live data. Use the full 64-character snapshot ID from the backup receipt. The plan ID identifies a different record.",
		"recover portainer@SNAPSHOT --plan"},
	"egress": {
		"Set up or test Iron Proxy",
		"Use init to prepare a private certificate authority and policy. After deployment, use verify to test real connections. Configure client trust separately.",
		"egress init --plan"},
	"egress init": {
		"Prepare Iron Proxy",
		"Create a private certificate authority and policy. Review deployment and client trust separately.",
		"egress init --plan"},
	"egress verify": {
		"Test Iron Proxy",
		"Check destinations and policy first. Approval starts real connections through the deployed proxy. System trust stays unchanged.",
		"egress verify --plan"},
	"apply": {
		"Start an approved change",
		"There is no further prompt. Use the full single-use ID from the review on the same host. Stacksmith rechecks the host, executable, inputs and effects before starting.",
		"apply --plan ID"},
	"rollout": {
		"Upgrade Portainer Agents in batches",
		"On the trusted coordinator, start:HOST selects the first Agent. Review each batch before approve:ID replaces Agents. Check status after a disconnect.",
		"rollout status"},
	"rollout start": {
		"Preview the first Agent upgrade",
		"On the trusted coordinator, check Portainer and save a review for one inventory host. Replacement needs separate approval.",
		"rollout start:spark"},
	"rollout status": {
		"Check an Agent rollout",
		"Compare saved progress with the inventory and protected settings. This reads no API key and contacts no hosts. Check any pending host and its journal before acting.",
		"rollout status"},
	"rollout next": {
		"Review the next Agent batch",
		"Recheck the first host and verified Agents. Saving this batch invalidates the earlier batch approval.",
		"rollout next"},
	"rollout approve": {
		"Start Agent replacements",
		"This replaces Agents one at a time without another prompt. Management may be interrupted. Use the batch approval ID from rollout status. After a disconnect, check status before acting.",
		"rollout approve:ID"},
	"rollout discard": {
		"Stop an Agent rollout",
		"Use the discard ID from rollout status to stop between batches or withdraw an unused batch. Verified Agents stay in place. Unused reviews stay on the Agent hosts.",
		"rollout discard:ID"},
	"rollout resume": {
		"Verify an interrupted rollout",
		"Check the pending host's journal first. The coordinator saves confirmed progress without repeating the change.",
		"rollout resume"},
	"resume": {
		"Return to a saved change",
		"Choose a number to recheck a task on the original host. Type view NUMBER to inspect it first. A change needs fresh approval. Enter stops.",
		"resume"},
	"work": {
		"Check saved work",
		"Read private reviews and results on the original host. Use --verbose for all IDs and times, or supply a full ID to check one task.",
		"work"},
	"work removal": {
		"Check what depends on the CLI",
		"This saves no plan and removes nothing. Exit 2 means a dependency or missing evidence. Check external jobs separately.",
		"work removal"},
	"work discard": {
		"Discard an unused review",
		"Use the full ID from sudo stacksmith work --verbose. This discards the unused review immediately. Settings and history stay on the host.",
		"work discard ID"},
	"licenses": {
		"Read the license and third-party notices",
		"The texts are included in the CLI. Use --json for the license and notices as separate fields.",
		"licenses"},
	"version": {
		"Check this copy of Stacksmith",
		"Use -v or --version offline. A local development build reports dev.",
		"-v"},
	"socket-filter": {
		"Check the Docker socket filter",
		"Only systemd starts the filter. To review installation on the Linux host",
		"init filter --plan"},
}

func helpTopic(args []string) string {
	if len(args) > 1 && args[0] == "plan" {
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	if len(args) > 1 {
		action := args[1]
		if args[0] == "rollout" {
			action, _, _ = strings.Cut(action, ":")
		}
		if name := args[0] + " " + action; topics[name].title != "" {
			return name
		}
	}
	return args[0]
}

func (p printer) commandHelp(o options) error {
	args := o.args[1:]
	if len(args) == 0 {
		switch {
		case o.preview:
			args = []string{"plan"}
		case o.host != "" || o.all || o.customInventory():
			args = []string{"status"}
		default:
			p.commandIndex(o.verbose)
			return nil
		}
	}
	return p.topicHelp(args, o)
}

func (p printer) help(args []string, verbose bool) error {
	return p.topicHelp(args, options{verbose: verbose, inventory: defaultInventory})
}

func (p printer) topicHelp(args []string, o options) error {
	if len(args) == 0 || args[0] == "help" {
		p.commandIndex(o.verbose)
		return nil
	}
	if retired(args) {
		p.retiredHelp(o, args)
		return nil
	}
	task := args
	explicit := len(args) > 1 && args[0] == "plan"
	if explicit {
		task = args[1:]
		if !isChange(task[0]) || task[0] == "plan" {
			return errors.New("Only host changes can be previewed. See stacksmith plan --help.")
		}
	}
	command := task[0]
	name := helpTopic(task)
	t, ok := topics[name]
	if !ok {
		return errors.New("unknown command")
	}
	// A topic key like "rollout start" names two arguments. A quoted key
	// must not skip the action or its validation.
	if strings.Contains(command, " ") {
		return errors.New("Enter the command and action as separate words.")
	}
	if slices.Contains(task, "") {
		return errors.New("Supply a value for each argument.")
	}
	remote := o.host != "" || o.all || o.customInventory() && command != "inventory" && command != "rollout"
	preview := explicit || o.preview && command != "plan" || remote && remotePreview(name)
	if err := o.checkHelpSelection(task, name, preview, remote); err != nil {
		return err
	}
	if remote && o.host == "" && !o.all {
		p.chooseInventoryHost(o, name)
		return nil
	}
	// Bare update --plan is ambiguous. Never turn it into a maintenance
	// request or an interactive installation.
	if o.preview && !explicit && name == "update" && !remote {
		p.title("Choose what to preview on the Linux host")
		p.versionAdvice()
		p.heading("Stacksmith itself")
		p.raw("stacksmith update cli --plan")
		p.heading("Routine service maintenance")
		p.raw(sudoCLI + "plan update")
		return nil
	}
	if preview {
		t = previewTopic(name, t)
	} else if name == "init server" && (o.setup || o.config != "") {
		t.effect = "Portainer Server gets Docker access and Traefik serves HTTPS. Check which devices can reach sign-in before installing."
	} else if name == "init server" && o.check {
		t.title = "Check readiness for Portainer Server"
		t.effect += " No settings or plan are saved."
	} else if name == "verify" && (len(task) == 2 || len(o.roots) > 0) {
		t.title = "Check an app's existing files"
		t.effect = "Compare the files and permissions with the original catalogue. Deployment and runtime health need separate checks."
	}
	if o.purge {
		t = topic{"Permanent data loss", "Remove managed services, the CLI and reviewed data, including the journal. Test recovery before previewing. Secure the backup and private removal record off-host.", "uninstall all --purge --plan"}
	}
	if o.erase != "" {
		t = topic{"Permanent data loss", "Adding --erase HOST to apply authorizes permanent erasure without another prompt. Use only the full erasure review ID and exact hostname on the original host. Keep an independent backup and review first.", "apply --plan ID --erase HOST"}
	}
	example := o.helpExample(task, name, t.example, preview, remote)
	if remote {
		p.selectedHelp(o, name, t, example, preview)
		return nil
	}
	if name == "update cli" || name == "update" && !preview {
		p.updateHelp(o, name, t, example, preview)
		return nil
	}
	if name == "resume" || name == "work" {
		p.recoveryCheck()
		p.heading(t.title)
	} else {
		p.title(t.title)
	}
	p.text(t.effect)
	p.localExample(o, name, example, preview)
	p.taskAdvice(o, name, task, preview)
	return nil
}

func (p printer) chooseInventoryHost(o options, name string) {
	if !safeInventoryPath(o.inventory) {
		p.text("Check the selected inventory path.")
		return
	}
	if supportsRemoteHelp(name, true) {
		p.text("Use --host NAME for one Linux hostname under hosts or --fleet for every entry.")
	} else {
		p.text("Use --host NAME with one Linux hostname under hosts.")
	}
	p.text("Check this file offline")
	p.command("stacksmith", "inventory", "check", "--inventory", o.inventory)
}

// Topics also accept incomplete examples, e.g. "help work discard".
// Refuse conflicting choices rather than guessing a different task or scope.
func (o options) checkHelpSelection(task []string, name string, preview, remote bool) error {
	command := task[0]
	if remote {
		if !supportsRemoteHelp(name, false) {
			switch command {
			case "inventory":
				return errors.New("Check the file offline on this computer. Omit --host and --fleet.")
			case "licenses", "version":
				return errors.New("This command runs offline on this computer. Omit host and inventory options.")
			}
			return errors.New("This task needs a local Linux session. No connection was requested.")
		}
		if !supportsRemoteHelp(name, o.all) {
			return errors.New("Choose one installed host with --host NAME.")
		}
		if (o.host != "" || o.all) && !o.validHelpSelection() {
			return errors.New("Choose one inventory name with --host or use --fleet. Check the inventory path.")
		}
		if err := o.remotePaths(); err != nil {
			return err
		}
	}
	if o.customInventory() && !safeInventoryPath(o.inventory) {
		return errors.New("Check the selected inventory path.")
	}
	if o.coverage && command != "export" {
		return errors.New("Use --coverage only with export.")
	}
	if preview && !isChange(command) {
		return errors.New("Only host changes can be previewed.")
	}
	if o.check && command != "upgrade" && (name != "init server" || o.setup || preview || remote || o.config != "") {
		return errors.New("Use init server --check locally without settings or a plan.")
	}
	if o.setup && (name != "init server" && name != "init combined" || preview || remote || o.config != "") {
		return errors.New("Use --setup only for a local Server or combined installation in a private terminal.")
	}
	if o.config != "" && (command != "join" && command != "init" || name == "init filter" || !linuxHelpPath(o.config)) {
		return errors.New("Use --config with init server, init combined or join and a clean absolute Linux path.")
	}
	if len(o.roots) != 0 && !slices.Contains([]string{"catalog", "secrets", "prepare", "verify"}, command) {
		return errors.New("Use --catalog only with catalog, secrets list, prepare or verify APP.")
	}
	if !o.helpRootsValid(command, remote) {
		return errors.New("Choose a clean absolute path to a reviewed catalogue.")
	}
	if o.purge || len(o.reconciled) > 0 {
		if err := o.validateUninstall(task); err != nil {
			return err
		}
	}
	if o.erase != "" && (name != "apply" || remote || !eraseHost.MatchString(o.erase)) {
		return errors.New("Use --erase HOST only with apply on the host named in the erasure review.")
	}
	if o.candidate {
		if name != "update cli" || o.commit != "" || cliupdate.ValidateCandidate(o.tag) != nil {
			return cliupdate.ErrCandidateSyntax
		}
	} else if o.tag != "" || o.commit != "" {
		if name != "update cli" || cliupdate.Validate(o.tag, o.commit) != nil {
			return cliupdate.ErrReleaseSyntax
		}
	}
	if len(task) == 1 {
		return nil
	}
	if len(task) > 2 && command == "update" {
		return errors.New("Choose one update target, cli or server.")
	}
	// Allow incomplete command names and the placeholders printed by help.
	// Use the normal, offline scope checks for concrete selections.
	if len(task) == 2 {
		switch name {
		case "catalog search", "work discard":
			return nil
		case "rollout start", "rollout approve", "rollout discard":
			if !strings.Contains(task[1], ":") || task[1] == "approve:ID" || task[1] == "discard:ID" {
				return nil
			}
		case "secrets":
			if task[1] == "list" {
				return nil
			}
		case "join":
			if task[1] == "SERVER" {
				return nil
			}
		case "prepare", "verify":
			if task[1] == "APP" {
				return nil
			}
		case "restore", "recover":
			if app, ok := strings.CutSuffix(task[1], "@SNAPSHOT"); ok {
				return recovery.ValidateTarget(name, app, false)
			}
		}
	}
	if len(task) == 3 && (name == "work discard" && task[2] == "ID" ||
		name == "secrets" && task[1] == "list" && task[2] == "APP") {
		return nil
	}
	switch name {
	case "work":
		if !plan.ValidID.MatchString(task[1]) && task[1] != "ID" {
			return errors.New("Use work removal, work discard ID or work ID.")
		}
	case "catalog search":
		if len(task) == 3 && (!validArgument(task[2]) || strings.Contains(task[2], "://") || remote && !fleet.ValidArgument(task[2])) {
			return errors.New("Choose a search term that works on the selected host.")
		}
	case "maintenance":
		return errSchedule
	case "setup", "upgrade", "update", "uninstall", "resume", "apply", "licenses", "socket-filter":
		return errors.New("Check the action and omit extra arguments.")
	}
	o.args, o.preview = task, preview
	return o.validateScope(task)
}

func linuxHelpPath(value string) bool {
	return validArgument(value) && path.IsAbs(value) && path.Clean(value) == value
}

func (o options) helpRootsValid(command string, remote bool) bool {
	local := !remote && (command == "catalog" || command == "secrets")
	for _, root := range o.roots {
		if !linuxHelpPath(root) && !(local && safeAbsolutePath(root)) {
			return false
		}
	}
	return true
}

func previewTopic(name string, t topic) topic {
	switch name {
	case "init":
		return topic{"Choose a role to preview", "Choose server, combined or filter. Both Server roles need private settings in advance. The filter takes no settings file.", "init server"}
	case "init server":
		return topic{t.title, "Portainer Server would get direct Docker access. Check the existing private settings. This preview never collects or writes setup answers.", name}
	case "init combined":
		return topic{t.title, "Only the local Agent would get the Docker socket. No forwarding is needed. This preview never collects or writes setup answers.", name}
	case "join":
		return topic{t.title, "Check the Server from the private settings. Use its lowercase hostname without a scheme or port. Installation would give it control of Docker through the Agent.", "join SERVER"}
	case "maintenance":
		return topic{"Choose a maintenance action", "Install, enable or disable the schedule. Use maintenance update for a one-time Traefik or Agent check.", "maintenance update"}
	case "update":
		return topic{"Preview routine service maintenance", "This checks Traefik or the Agent. Portainer Server and the CLI stay in place. A CLI update needs a local terminal on the host.", "update"}
	case "uninstall":
		return topic{t.title, "Choose cli, services or all. The default keeps settings, credentials, volumes and backups.", "uninstall services"}
	}
	return t
}

func snapshotExample(name, target string) string {
	app, _, snapshot := strings.Cut(target, "@")
	if name == "recover" || snapshot {
		app += "@SNAPSHOT"
	}
	return app
}

// Carry forward the operator's selections, never a live approval. Keep
// placeholders for private IDs, even when the request supplied a valid ID.
func (o options) helpExample(task []string, name, example string, preview, remote bool) []string {
	args := strings.Fields(strings.TrimSuffix(example, " --plan"))
	switch name {
	case "adopt":
		if len(task) == 2 {
			args = append(args, "--component", task[1])
		}
	case "init", "init server", "init combined":
		if o.setup || o.config != "" {
			args = strings.Fields(name)
			if name == "init" {
				args = append(args, "server")
			}
			if o.setup {
				args = append(args, "--setup")
			}
		}
	case "join":
		if len(task) == 2 {
			args = task
		} else if o.config != "" {
			args = []string{"join", "SERVER"}
		}
	case "catalog":
		if remote {
			args = append(args, "list")
		}
	case "catalog search", "secrets":
		if len(task) == 3 {
			args = task
		}
	case "prepare", "verify":
		if len(task) == 2 {
			args = task
		} else if name == "verify" && len(o.roots) != 0 {
			args = append(args, "APP")
		}
		if name == "prepare" && len(o.roots) == 0 && len(task) == 1 {
			args = append(args, "--catalog", "/srv/catalogue")
		}
	case "backup", "recover", "restore":
		if len(task) == 2 {
			args = []string{name, snapshotExample(name, task[1])}
		}
	case "update cli":
		if o.candidate {
			args = append(args, "--candidate", o.tag)
		} else if o.tag != "" {
			args = append(args, "--tag", o.tag, "--commit", o.commit)
		}
	case "uninstall cli":
		if len(o.reconciled) > 0 {
			args = append(args, "--reconciled", "ID")
		}
	case "export":
		if o.coverage {
			args = []string{"export", "--coverage"}
		}
	case "work":
		if len(task) == 2 {
			args = append(args, "ID")
		}
	case "rollout start":
		if strings.Contains(task[1], ":") {
			args = task
		}
	}
	if o.config != "" {
		args = append(args, "--config", o.config)
	}
	args = withRoots(args, o.roots)
	if task[0] == "rollout" || task[0] == "inventory" {
		args = append(args, "--inventory", o.inventory)
	}
	if preview {
		return append([]string{"plan"}, args...)
	}
	if strings.HasSuffix(example, " --plan") || o.config != "" || name == "join" && len(task) == 2 {
		args = append(args, "--plan")
	}
	return args
}

// Linux examples are for the installed CLI, even on a workstation with
// its own build and shell. Quote the operator's paths for the destination.
func (p printer) linuxExample(admin bool, args ...string) {
	prefix := "stacksmith "
	if admin {
		prefix = sudoCLI
	}
	parts := make([]string, len(args))
	for i, arg := range args {
		if !validArgument(arg) {
			p.warn("Check the selected path or target before continuing.")
			return
		}
		parts[i] = quoteArg(arg, false)
	}
	p.raw(prefix + strings.Join(parts, " "))
}

func (p printer) localExample(o options, name string, args []string, preview bool) {
	command, _, _ := strings.Cut(name, " ")
	if preview {
		p.heading("Preview on the Linux host")
		if !o.purge {
			p.text("This saves a private review and stops.")
		}
		p.linuxExample(true, args...)
		return
	}
	switch command {
	case "catalog", "secrets", "inventory", "licenses", "version":
		p.command(append([]string{installedCLI}, args...)...)
	case "status", "doctor", "discover", "brief", "export", "verify":
		p.heading("On the Linux host")
		p.linuxExample(name == "verify" && len(args) > 1, args...)
		if name == "doctor" {
			p.text("Before installing Portainer Server")
			p.raw("stacksmith init server --check")
		}
		if name == "verify" {
			if len(args) > 1 {
				p.text(missingAppFiles)
				if o.verbose {
					p.appReturnHelp()
				}
				return
			}
			p.text("From the original catalogue, replace APP with the app ID")
			p.raw(sudoCLI + "verify APP")
			p.text(missingAppFiles)
			if o.verbose {
				p.appHelp(name)
			}
		}
		p.heading("From this computer over SSH")
		if name == "verify" {
			args = []string{"verify", "paperless", "--host", "compute", "--inventory", defaultInventory, "--catalog", "/srv/catalogue"}
		} else {
			args = append(args, "--host", "compute", "--inventory", defaultInventory)
		}
		p.command(append([]string{installedCLI}, args...)...)
		p.text("Use the Linux hostname under hosts. Put the SSH login in address. Use --fleet to check every entry.")
		p.shell("stacksmith inventory --help")
	case "socket-filter":
		p.linuxExample(true, args...)
	default:
		admin := command == "apply" || command == "work" || command == "rollout" || command == "plan" || command == "prepare"
		switch {
		case command == "rollout":
			p.heading("On the Linux coordinator")
		case slices.Contains(args, "--plan") && command != "apply":
			p.heading("Preview only on the Linux host")
		default:
			p.heading("Run on the Linux host")
		}
		p.linuxExample(admin, args...)
	}
}

const releaseGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/release.md#"

func (p printer) versionAdvice() {
	p.raw("")
	p.recoveryCheck()
	p.heading("Check the version on the Linux host")
	p.raw("stacksmith -v")
	p.text("Use --version if -v is unavailable. On v0.4.0 or earlier, update meant service maintenance. On v0.5.0 or v0.6.0, prepare recovery before the first update.")
	p.raw(releaseGuide + "prepare-the-first-update")
}

func (p printer) recoveryCheck() {
	p.title("Disconnected during a CLI update?")
	p.text("Check the original host offline before running Stacksmith again")
	p.raw("sudo stacksmith-recover")
}

func (p printer) updateHelp(o options, name string, t topic, example []string, preview bool) {
	p.title(t.title)
	p.versionAdvice()
	p.heading("On v0.7.0 or later")
	if preview {
		p.text("This saves a private review and stops. Services keep running.")
		p.linuxExample(true, example...)
	} else {
		p.text(t.effect)
		if o.tag == "" {
			p.text("In this build a routine terminal update installs without another prompt. Pending work or a recovery tool change needs review. Older updaters still ask.")
		}
		p.text("To preview without installing")
		if name == "update" {
			p.raw("stacksmith update cli --plan")
			p.text("To install the stable CLI")
			p.raw("stacksmith update")
		} else {
			p.linuxExample(false, example...)
		}
	}
	if o.candidate {
		p.text("Review this one-time trial from the current stable CLI. Check that the previous CLI can still read saved settings and work.")
	} else if o.tag != "" {
		p.text("Review the selected stable tag and independently approved 40-character commit before installing.")
	} else if name == "update cli" {
		p.text("Use --tag TAG --commit SHA for a stable release with an approved 40-character commit, or --candidate TAG for one trial. Both need a separate decision.")
	}
	p.text("To return to a saved preview")
	p.raw("stacksmith resume")
	if !preview {
		p.text("This updater checks the installed file before reporting the new version.")
	}
	if !o.verbose {
		return
	}
	p.heading("Offline recovery")
	p.text("This updater saves a private review on the host before installation, even if the recovery tool is missing or outdated.")
	p.text("With the current tool installed, export the matching review")
	p.raw("sudo stacksmith-recover export")
	p.text("Compare the update ID, hashes and receipt. Restoring a compatible previous CLI is a separate decision. Services, settings and data stay in place.")
	p.raw(releaseGuide + "interruption-and-rollback")
	if !preview && o.tag == "" {
		p.heading("Preview in a script")
		p.raw(sudoCLI + "update cli --plan --json")
	}
}

func (p printer) taskAdvice(o options, name string, task []string, preview bool) {
	switch name {
	case "setup":
		p.setupHelp(o.verbose)
	case "init", "init server", "init combined":
		if !preview && !o.check && o.config == "" {
			if name == "init server" && !o.setup {
				p.text("To enter settings in a private terminal")
				p.raw("stacksmith init server --setup")
			}
			if name == "init" {
				p.text("Use --config PATH for existing private settings.")
			} else if !o.setup {
				p.text("For existing private settings, replace --setup with --config PATH.")
			}
			p.text("Saving settings starts no services. Review installation separately.")
		}
	case "join":
		if !preview {
			p.text("Use the lowercase Server hostname without a scheme or port. Let the Server reach the Agent privately on TCP 9001 and allow this host to read Server status over HTTPS.")
			p.text("Check Home in Portainer before registering the Agent.")
			if o.verbose {
				p.text("This host needs Docker 28 or newer, /var/lib/docker and Tailscale.")
				p.raw(bootstrapGuide + "join-an-agent")
			}
		}
	case "adopt":
		if len(task) == 1 {
			p.text("Use --component to select portainer, agent, traefik, maintenance, applications or all. A preview without a selection covers all recognized components.")
		}
	case "upgrade", "update server", "maintenance update-server":
		p.text("Replacing Portainer Server requires a matching verified backup less than 24 hours old.")
		if name == "upgrade" && !preview {
			p.text("Omit --plan to decide about restarts after the review.")
		}
		if name == "upgrade" {
			if o.verbose {
				p.text("A missing backup can block the upgrade. You can still see the proposed restarts.")
			}
			p.text("For routine maintenance of Traefik or the Agent only")
			p.raw("stacksmith maintenance update --plan")
		}
	case "maintenance", "status":
		if !preview {
			if name == "maintenance" || o.verbose {
				p.heading("Dated runs on the Linux host")
				p.raw("journalctl -u stacksmith-maintenance.service --utc")
			}
			if o.verbose {
				p.text("The last result covers a previous attempt. Pausing the timer leaves running work alone. Resuming can start a missed run immediately.")
			}
			if name == "status" {
				p.text("To check the last result or manage the schedule on Linux")
				p.raw("stacksmith maintenance")
			}
			p.heading("Preview restarts on the Linux host")
			p.text("All managed services, including Portainer Server")
			p.raw("stacksmith upgrade --plan")
			p.text("Routine maintenance of Traefik or the Agent only")
			p.raw("stacksmith maintenance update --plan")
		}
	case "uninstall", "uninstall cli", "uninstall services", "uninstall all":
		switch {
		case name == "uninstall" && !preview:
			p.text("For a preview, choose cli, services or all and add --plan.")
			p.text("To erase data too, test recovery first. Then preview permanent removal")
			p.raw("stacksmith uninstall all --purge --plan")
		case name == "uninstall cli":
			p.text("Approval removes this file")
			p.raw(cliupdate.InstalledPath)
			p.text("Check the host and journal for interrupted work. Only after independent reconciliation, repeat --reconciled once per unresolved full ID.")
		case o.purge && preview:
			p.text("This preview removes nothing. The printed command with the full review ID and --erase HOST acts immediately. Check the exact hostname.")
		case o.purge:
			p.text("In the removal prompt, only erase followed by the exact hostname authorizes erasure. Enter cancels.")
		}
		if o.purge {
			p.erasureHelp(o.verbose)
		} else {
			p.raw(removalGuide)
		}
	case "backup":
		p.text("Missing settings? Check the expected repository mount and this folder")
		p.raw("/etc/stacksmith/recovery")
		p.text("Never initialize over a missing or existing backup.")
		p.raw(recovery.ProvisionGuide)
	case "restore", "recover":
		p.text("For a CLI update, check the Linux host offline")
		p.raw("sudo stacksmith-recover")
	case "plan":
		p.text("plan update previews routine services. plan update cli previews Stacksmith. Use upgrade --plan to check all managed services.")
		p.heading("Preview over SSH from this computer")
		p.shell("stacksmith plan adopt --host compute --inventory fleet.yml")
		p.text("For supported previews, --fleet saves one review per host. Approval always targets one host.")
	case "apply":
		if o.erase == "" {
			p.text("Only an erasure review needs --erase HOST. It permanently deletes the reviewed data.")
			p.heading("To start an approved change over SSH")
			p.text("Use the same inventory and host as the preview.")
			p.shell("stacksmith apply --plan ID --host compute --inventory fleet.yml")
			p.text("Lost the result? Check the journal on the original host. For erasure, use the separate receipt instead. Never replay an approval.")
		} else {
			p.erasureHelp(o.verbose)
		}
	case "resume":
		p.text("Use --verbose to include older records. Type list after viewing a record to see the same choices again.")
		if o.verbose {
			p.heading("Before a change")
			p.text("Local checks start when you choose a task. Stacksmith asks before contacting another service or reopening selected settings.")
			p.text("For Portainer setup or sign-in")
			p.raw("stacksmith setup")
		}
	case "work":
		if len(task) == 1 {
			p.text("Read the original plan and check its outcome")
			p.raw(sudoCLI + "work ID")
		}
		p.text("To continue a saved task")
		p.raw("stacksmith resume")
		if o.verbose {
			p.heading("After a lost reply")
			p.text("Check the receipt and journal before acting. Never replay an uncertain change.")
			p.text("To discard an unused review and keep settings")
			p.raw(sudoCLI + "work discard ID")
		}
	case "rollout":
		p.text("Use next to stage another batch, resume to verify a pending host, or discard:ID to stop between batches.")
	case "rollout discard":
		p.text("On each Agent, compare unused reviews in sudo stacksmith work --verbose with the coordinator journal. Use work discard ID only for an exact match.")
	case "export":
		p.exportHelp()
	case "inventory":
		p.heading("Example private fleet.yml")
		p.raw("schemaVersion: 1")
		p.raw("hosts:")
		p.raw("  compute:")
		p.raw("    address: operator@compute.example")
		p.raw("    role: agent")
		p.text("Use the exact Linux hostname for --host. Put the SSH login and destination in address. Choose server, agent or combined. Keep credentials elsewhere.")
		p.raw(inventoryGuide)
	case "catalog", "catalog list", "catalog search", "secrets":
		p.text("Run from the checkout or add --catalog PATH with an absolute path. Repeat it to compare sources.")
		if name == "secrets" {
			p.text("To check an older CLI, run this on the Linux host from the same catalogue revision. Use verify APP to check existing files.")
		}
		if name == "catalog" && o.verbose {
			p.text("For scripts, use catalog list --json or catalog search TERM --json.")
		}
	}
	if o.verbose && name != "verify" {
		p.appHelp(name)
	}
}

func (p printer) setupHelp(verbose bool) {
	p.heading("Run Portainer here")
	p.text("Have Docker with Compose, systemd and a Cloudflare DNS token ready. Saving settings and starting services are separate decisions.")
	if verbose {
		p.text("Point the Portainer hostname at the Tailscale IPv4 shown by setup. Use an A record or a CNAME. Choose DNS only in Cloudflare.")
		p.text("Have a certificate contact email ready. Restrict the token to your zone with Zone / Zone / Read and Zone / DNS / Edit. Enter it only at the hidden prompt.")
		p.raw(accessGuide)
		p.text("To check the host before entering settings")
		p.raw("stacksmith init server --check --verbose")
		p.heading("First Server sign-in")
		p.text(temporaryPassword)
		p.text("At the hidden prompt, enter it once. Sign in as admin from an allowed device at the printed HTTPS address.")
		p.environmentWizard()
		p.text("Change the password under My account. Sign in again and open local on Home. Compare Host > Details > Hostname with this Docker host.")
		p.text("Automated installations keep the initial password in this private file. Portainer reads it at startup. After rotation it contains the old password.")
		p.raw("/etc/stacksmith/core/admin-password")
	} else {
		p.text("Point your hostname at the address setup shows.")
		p.text("For a separate readiness check")
		p.raw("stacksmith init server --check")
	}
	p.heading("Connect this host to an existing Server")
	p.text("Have the Server hostname and shared secret. Allow TCP 9001 only from the Server on the private network. This host needs HTTPS access to Server status.")
	if verbose {
		p.text("Check the hostname before allowing contact. Enter the Server's AGENT_SECRET only at the hidden prompt. Setup installs only the Agent here. Check Home in Portainer. If the environment is missing, register it once.")
		p.raw(bootstrapGuide + "join-an-agent")
	} else {
		p.text("For DNS, token permissions and first sign-in")
		p.raw("stacksmith setup --help --verbose")
	}
	p.heading("Preview in a script with private settings")
	p.raw(sudoCLI + "init server --plan --json")
}

const inventoryGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/operators.md#inspect-a-fleet"

func (p printer) exportHelp() {
	p.text("Exit 0 covers the selection. Exit 2 means incomplete checks. Exit 1 has no proposal. A null inventory in the report means no usable proposal.")
}

func (o options) validHelpSelection() bool {
	return safeInventoryPath(o.inventory) && (o.all && o.host == "" || !o.all && fleet.ValidName(o.host))
}

func (o options) customInventory() bool {
	return o.inventorySet || o.inventory != "" && o.inventory != defaultInventory
}

// Only explicit previews run over SSH. An interactive choice belongs
// on the original Linux host.
func remotePreview(name string) bool {
	command, _, _ := strings.Cut(name, " ")
	return isChange(command) && command != "plan" && name != "update cli" && command != "upgrade" && command != "uninstall"
}

func supportsRemoteHelp(name string, all bool) bool {
	command, _, _ := strings.Cut(name, " ")
	switch command {
	case "status", "doctor", "discover", "export", "brief", "verify", "plan":
		return true
	case "apply", "catalog", "secrets":
		return !all
	}
	return remotePreview(name)
}

// A retired positional login never selects an inventory host.
func (p printer) retiredHelp(o options, args []string) {
	p.text(topics["inspect"].effect)
	p.raw("stacksmith status")
	if args[0] == "doctor" {
		p.raw("stacksmith doctor")
	}
	p.heading("From this computer over SSH")
	if len(args) == 1 && o.validHelpSelection() {
		p.command(o.command("status")...)
		return
	}
	p.text("For installed hosts, use a private inventory.")
	p.shell("stacksmith inventory --help")
}

func (p printer) selectedHelp(o options, name string, t topic, example []string, preview bool) {
	p.title(t.title)
	if name != "plan" {
		p.text(t.effect)
	}
	if preview || name == "plan" {
		p.text("Save a review on each selected host over SSH. No change starts.")
	} else {
		p.heading("From this computer over SSH")
	}
	p.command(o.command(example...)...)
	switch name {
	case "plan":
		p.text("On each original Linux host, use resume to review again or work discard ID to discard an unused review.")
	case "adopt":
		if !slices.Contains(example, "--component") {
			p.text("Without --component, this covers all recognized components.")
		}
	case "update server", "maintenance update-server":
		p.text("Each Server needs a matching verified backup less than 24 hours old.")
	case "export":
		p.exportHelp()
	case "apply":
		p.text("If the reply is missing, check the host and journal. Never replay an approval.")
	case "catalog":
		p.text("Use catalog search TERM to find one app.")
	}
	if o.verbose && !preview {
		p.raw(inventoryGuide)
	}
}
