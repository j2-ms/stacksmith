package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

type topic struct {
	usage, effect, example string
}

var topics = map[string]topic{
	"inspect": {
		"inspect [user@]host [--verbose]",
		"Use --verbose for inventory and health findings from one connection per host. From your workstation, read a Linux host over existing Tailscale SSH with /usr/bin/python3. Installs nothing. Credentials and journals stay unchecked, so a useful result exits 2. Use --inventory FILE with --fleet or --host NAME.",
		"stacksmith inspect operator@compute"},
	"status": {
		"status [--fleet | --host NAME] [--verbose]",
		"Read Docker, Tailscale and maintenance on Linux. Check the timer at boot, its next run and the separate service result. To pause scheduling, see maintenance disable --help. For installed hosts use SSH with --inventory FILE. Missing evidence exits 2.",
		"stacksmith status --fleet --inventory fleet.yml"},
	"discover": {
		"discover [--fleet | --host NAME]",
		"Read a Linux host locally or installed hosts over SSH. Review ownership and coverage before adoption. Use --json for the complete inventory.",
		"stacksmith discover --verbose"},
	"doctor": {
		"doctor [user@host] [--verbose]",
		"Read health and access findings. A destination uses Tailscale SSH and Python with the same limits as inspect. Use --fleet or --host NAME with --inventory FILE for installed CLIs over SSH. A local Linux check can also read private baselines when authorized. Exit 2 means failed or incomplete checks. For a fresh Server, use init server --check on that Linux host.",
		"stacksmith doctor operator@compute"},
	"brief": {
		"brief [--fleet | --host NAME]",
		"Read health counters. The summary omits resource names, addresses, labels and messages. Results with --host or --fleet still identify inventory hosts. Keep the whole result private.",
		"stacksmith brief --json"},
	"export": {
		"export [--fleet | --host NAME]",
		"Read an inventory proposal. Check identity, coverage and project names before saving privately. No inventory is overwritten.",
		"stacksmith export --fleet --inventory fleet.yml --json"},
	"verify": {
		"verify [APP] [--catalog PATH]",
		"Check Linux host health. With APP, use the original catalogue to check only declared directories and the private handoff. For SSH, add --host NAME and use the catalogue path on that host. Operator inputs, deployment and runtime health stay unchecked.",
		"stacksmith verify paperless --host compute --inventory fleet.yml --catalog /srv/catalogue"},
	"catalog": {
		"catalog [list | search TERM] [--catalog PATH]",
		"Choose an app and see what to supply in Portainer. Run from a reviewed catalogue checkout or pass its absolute path with --catalog. Repeat --catalog to compare sources. No hooks run.",
		"stacksmith catalog list"},
	"catalog list": {
		"catalog list [--catalog PATH]",
		"List apps without running hooks. Run from a reviewed catalogue checkout or pass its absolute path with --catalog. Use catalog in a terminal to choose an app and see its inputs.",
		"stacksmith catalog list"},
	"catalog search": {
		"catalog search TERM [--catalog PATH]",
		"Search app names, IDs and requirements without running hooks. Run from a reviewed catalogue checkout or pass its absolute path with --catalog.",
		"stacksmith catalog search paper"},
	"secrets": {
		"secrets list APP [--catalog PATH]",
		"See which values to supply in Portainer and which files Stacksmith can prepare. Run from a reviewed catalogue checkout or pass its absolute path with --catalog. This reads names only and generates no secrets.",
		"stacksmith secrets list paperless"},
	"plan": {
		"plan CHANGE",
		"Preview a change and save it on the Linux host for 15 minutes. Choose adopt, init, join, prepare, maintenance, update, upgrade, uninstall, backup, restore, recover or egress. Add --help after the task for its inputs.",
		sudoCLI + "plan adopt --component maintenance"},
	"adopt": {
		"adopt [--component NAME]",
		"Save a reference for future comparisons. In a terminal, choose a detected component. Use --component to select portainer, agent, traefik, maintenance, applications or all. A preview without a selection covers all recognized components. Existing workloads and owners stay in place.",
		"stacksmith adopt --component maintenance --plan"},
	"setup": {
		"setup",
		"Run Portainer here over HTTPS or connect this Docker host to an existing Portainer Server. Return after a disconnect or CLI reinstall to find saved work and choose whether to resume. Use a private Linux terminal with Tailscale and sudo. A new Server needs Docker with Compose, systemd, a hostname and a Cloudflare DNS token. An Agent needs the Server name and shared secret. Save settings and start services separately.",
		"stacksmith setup"},
	"init": {
		"init [server | combined | filter]",
		"For a first host, use setup. Run init to choose a Server, a Server with a local Agent, or just the socket filter. Check this host before installation. For either Server role use --setup in a terminal or --config PATH with private settings.",
		"stacksmith init combined --plan"},
	"init server": {
		"init server [--check | --setup | --config PATH]",
		"Use --check locally before DNS or credentials to check reserved Docker names and Traefik ports. This saves no plan. Exit 2 means blocked or unchecked resources. Use --setup to review settings and install Portainer Server with Docker access and Traefik.",
		"stacksmith init server --check"},
	"init combined": {
		"init combined [--setup | --config PATH]",
		"Use private bootstrap settings or review missing inputs with --setup. A separate installation starts Traefik, Portainer Server and a matching local Agent with Docker access.",
		"stacksmith init combined --plan"},
	"init filter": {
		"init filter",
		"Limit which Docker information Traefik can read. Installation enables the systemd socket now and at boot. If it already exists, testing it may start the filter service. Existing containers keep their mounts. Connect Traefik separately.",
		sudoCLI + "init filter --plan"},
	"join": {
		"join [SERVER] [--config PATH]",
		"Connect this Linux Docker host to a Portainer Server. You need its hostname, shared secret and a private route. Check the destination before allowing contact. Installation gives that Server control of Docker through the Agent.",
		"stacksmith join"},
	"prepare": {
		"prepare APP [--catalog PATH]",
		"For a new deployment, select a reviewed absolute catalogue path. Apply creates only declared directories and a private handoff when needed. Portainer deploys the app. For migration, preserve existing credentials and volumes. Adoption records a baseline only.",
		sudoCLI + "prepare paperless --catalog /srv/catalogue --plan"},
	"maintenance": {
		"maintenance [install | enable | disable | update]",
		"Run maintenance to check the schedule, pause it or resume it. Install plans an updater and disabled timer. Enable separately to start scheduling. Disable pauses a recognized Core or legacy timer. Review status and any recovery first.",
		"stacksmith maintenance install --plan"},
	"maintenance install": {
		"maintenance install",
		"Install the updater and a disabled timer on this Linux host. Use maintenance enable separately to start scheduling. A one-time upgrade needs no timer.",
		sudoCLI + "maintenance install --plan"},
	"maintenance disable": {
		"maintenance disable",
		"Apply stops and disables only the verified Core or legacy stacksmith-maintenance.timer. A running service continues. Workloads, recovery journals and failure evidence stay in place. Review status before resuming. A missed run may start immediately.",
		sudoCLI + "maintenance disable --plan"},
	"maintenance enable": {
		"maintenance enable",
		"Apply enables the installed Core timer. A missed run can start service maintenance immediately. Confirm there is no competing scheduler.",
		sudoCLI + "maintenance enable --plan"},
	"update": {
		"update",
		"Check this installed CLI against the latest signed stable release. In a Linux terminal, review the version and host before replacing Stacksmith. Services keep running. For a preview or script use update cli --plan. Use upgrade for managed services, plan update for the previous routine service preview or update server for Portainer Server alone.",
		"stacksmith update"},
	"upgrade": {
		"upgrade [--plan]",
		"Check for service upgrades on this Linux host. If all images match, the command finishes here. Otherwise review restarts, downtime and recovery. Replacing Portainer Server needs a matching verified backup less than 24 hours old. Other hosts, apps, the CLI and schedules stay unchanged.",
		"stacksmith upgrade"},
	"maintenance update": {
		"maintenance update",
		"Run the installed updater's routine Traefik or Agent maintenance. Portainer Server and the CLI stay in place. Use upgrade for a one-time review of all managed services on this host.",
		sudoCLI + "maintenance update --plan"},
	"update server": {
		"update server",
		"Run the installed updater for Portainer Server alone. A new image can restart the Server and migrate its database. You need a matching verified backup less than 24 hours old and a tested way to restore it.",
		sudoCLI + "update server --plan"},
	"update cli": {
		"update cli [--tag TAG --commit SHA | --candidate TAG]",
		"Check for a signed stable CLI update. Finish pending work first. Installation saves the previous executable and leaves services running. To choose a specific version, supply its stable tag and independently approved 40-character commit SHA together. To try one verified prerelease on this installation use --candidate vX.Y.Z from the current stable CLI. Ordinary updates stay on stable.",
		"stacksmith update cli --plan"},
	"uninstall": {
		"uninstall cli [--reconciled ID ...]",
		"Remove only /usr/local/bin/stacksmith. Running services and data stay in place. Check dependencies with work removal. Once the filter, observer, fleet and external jobs no longer need the CLI, confirm the handoff to review removal.",
		"stacksmith uninstall cli"},
	"backup": {
		"backup APP",
		"Create and verify an encrypted restic snapshot. Portainer's archive excludes deployed workloads. Other apps need a fresh export. Configure the repository first and save its password separately.",
		sudoCLI + "backup portainer --plan"},
	"restore": {
		"restore APP[@SNAPSHOT]",
		"Stage a private plaintext copy for an isolated rehearsal. Use the latest local receipt or specify its full snapshot ID after @. Live data stays in place.",
		sudoCLI + "restore portainer --plan"},
	"recover": {
		"recover APP@SNAPSHOT",
		"Stage a private plaintext archive on a replacement host. Replace SNAPSHOT with the full 64-character snapshot ID from the backup receipt. This is different from the operation ID. No live data is replaced.",
		sudoCLI + "recover portainer@SNAPSHOT --plan"},
	"egress": {
		"egress ACTION",
		"Use init to prepare a private certificate authority and policy for Iron Proxy. After deployment, use verify to test real connections. Configure client trust separately.",
		sudoCLI + "egress init --plan"},
	"egress init": {
		"egress init",
		"Prepare the private Iron Proxy policy and certificate authority. Review deployment and client trust separately.",
		sudoCLI + "egress init --plan"},
	"egress verify": {
		"egress verify",
		"Apply tests the deployed Iron Proxy with connection probes. Review destinations and policy first. System trust stays unchanged.",
		sudoCLI + "egress verify --plan"},
	"apply": {
		"apply --plan ID",
		"This command starts the reviewed change without another prompt. Replace ID with the full single-use ID on the selected Linux host within 15 minutes. If the result is missing, check saved work before acting. Never retry automatically.",
		sudoCLI + "apply --plan ID"},
	"rollout": {
		"rollout ACTION --inventory FILE",
		"On the trusted Linux coordinator, status reads progress. start:HOST and next stage Agent batches. approve:ID replaces Agents. resume verifies an uncertain outcome without replaying it. Review each batch separately.",
		sudoCLI + "rollout status --inventory fleet.yml"},
	"rollout start": {
		"rollout start:HOST --inventory FILE",
		"On the trusted Linux coordinator, check Portainer and stage a canary Agent plan over SSH. Records progress. Replacement needs separate approval.",
		sudoCLI + "rollout start:spark --inventory fleet.yml"},
	"rollout status": {
		"rollout status --inventory FILE",
		"On the Linux coordinator, compare saved progress with the selected inventory and protected settings. Reads no API key and contacts no hosts. Check any pending host and its journal before acting.",
		sudoCLI + "rollout status --inventory fleet.yml"},
	"rollout next": {
		"rollout next --inventory FILE",
		"On the trusted Linux coordinator, recheck the canary and verified Agents. Saves a fresh batch for review and invalidates earlier batch approval.",
		sudoCLI + "rollout next --inventory fleet.yml"},
	"rollout approve": {
		"rollout approve:ID --inventory FILE",
		"Replace ID with the batch approval ID from rollout status on the trusted Linux coordinator. This immediately replaces Agents one at a time and checks access through Portainer. Management may be interrupted. Check status after any disconnect.",
		sudoCLI + "rollout approve:ID --inventory fleet.yml"},
	"rollout resume": {
		"rollout resume --inventory FILE",
		"On the trusted Linux coordinator, verify the pending host and save confirmed progress without repeating an apply. Review the host journal first.",
		sudoCLI + "rollout resume --inventory fleet.yml"},
	"resume": {
		"resume [--verbose]",
		"Choose a saved change on the original Linux host. Opening a record changes nothing. Recheck the original selection before deciding whether to start it. Type details at either question for the full review.",
		"stacksmith resume"},
	"work": {
		"work [ID | removal]",
		"Read private records on the original Linux host as an administrator. Use --verbose for every ID and time, or a full ID for the original effects. Use work removal to check blockers. Nothing is started or approved.",
		sudoCLI + "work"},
	"work removal": {
		"work removal",
		"As an administrator, check what depends on this CLI. Exit 2 means a dependency or missing evidence. Review external callers separately. This saves no plan and removes nothing.",
		sudoCLI + "work removal"},
	"licenses": {
		"licenses", "Read embedded license and third-party notices offline. No root access or host changes.", "stacksmith licenses"},
	"version": {
		"--version", "Show the version of this copy of Stacksmith. Works offline.", "stacksmith -v"},
	"socket-filter": {
		"socket-filter", "Serve filtered Docker requests through systemd socket activation on Linux. Inspect the service instead of starting this by hand.", "systemctl status stacksmith-filter.socket"},
}

func helpTopic(args []string) string {
	if len(args) > 0 && args[0] == "plan" && len(args) > 1 {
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
		if name := args[0] + " " + action; topics[name].usage != "" {
			return name
		}
	}
	return args[0]
}

// The first screen is a task index. Keep each example usable on its own
// and put subcommands and script options one request away.
func (p printer) gettingStarted(workstation bool) {
	narrow := p.width < 44
	if workstation {
		// Keep the selected workstation executable for checks. Setup runs
		// on the Linux host using its own installation.
		p.title("Inspect a Linux host over Tailscale SSH")
		p.shell("stacksmith inspect operator@compute")
		p.title("Check its health")
		p.shell("stacksmith doctor operator@compute")
		if !narrow {
			p.title("Inspect hosts listed in " + defaultInventory)
			p.shell("stacksmith inspect --fleet")
			p.title("Find an app in a local catalogue")
			p.shell("stacksmith catalog")
		}
		p.raw("")
		p.title("On the Linux host, set up Portainer over HTTPS")
		p.raw("stacksmith setup")
	} else {
		if narrow {
			p.title("Set up or return")
		} else {
			p.title("Set up Portainer or return to this host")
		}
		p.shell("stacksmith setup")
		p.title("Check this host")
		p.shell("stacksmith status")
		p.title("Record a baseline")
		p.shell("stacksmith adopt")
		p.raw("")
		p.title("Update Stacksmith")
		p.shell("stacksmith update")
		p.title("Upgrade services")
		p.shell("stacksmith upgrade")
		if !narrow {
			p.title("Check or change the schedule")
			p.shell("stacksmith maintenance")
		}
		p.title("Resume saved work")
		p.shell("stacksmith resume")
		if !narrow {
			p.title("Inspect another host over Tailscale SSH")
			p.shell("stacksmith inspect operator@compute")
		}
	}
	p.title("All commands")
	p.shell("stacksmith --help --verbose")
	if narrow {
		p.text("-h or --help")
		p.text("-v or --version")
		p.text("--verbose for detail")
	} else {
		p.text("Add -h or --help to any command.")
		p.text("Use -v or --version to check this CLI.")
		p.text("Use --verbose for more detail.")
	}
}

func (p printer) commandIndex(verbose bool) {
	if !verbose {
		p.gettingStarted(runtime.GOOS != "linux")
		return
	}
	p.title("Usage")
	p.shell("stacksmith COMMAND [OPTIONS]")
	p.text("For instructions and examples, add --help to a command.")
	p.shell("stacksmith setup --help")

	section := func(title string) {
		p.raw("")
		p.title(title)
	}
	entry := func(name, effect string) {
		line := fmt.Sprintf("  %-19s %s", name, effect)
		if len(line) <= p.width {
			p.raw(line)
		} else {
			p.title(name)
			p.text(effect)
		}
	}
	section("Set up a Linux host")
	entry("setup", "Run Portainer, connect a host or resume setup.")
	entry("init", "Choose a Server, a combined host or a socket filter.")
	entry("join", "Connect this host to an existing Portainer Server.")
	entry("adopt", "Record a baseline without changing ownership.")

	section("Check a host or fleet")
	entry("status", "Check Docker, Tailscale and scheduled maintenance.")
	entry("doctor", "Find health and access problems.")
	entry("inspect", "Read a Linux host over Tailscale SSH without installing.")
	entry("discover", "Identify services and who manages them.")
	entry("brief", "Count findings without printing resource names.")
	entry("export", "Propose an inventory for review.")

	section("Prepare apps for Portainer")
	entry("catalog", "Choose an app or use list or search to find one.")
	entry("secrets list", "Show required inputs and secret names.")
	entry("prepare", "Prepare files for an app you deploy in Portainer.")
	entry("verify", "Check prepared files or host health.")

	section("Maintain services")
	entry("upgrade", "Check managed services on the Linux host for updates.")
	entry("maintenance", "Check, pause or resume scheduled maintenance.")
	entry("maintenance update", "Run routine Traefik or Agent maintenance once.")
	entry("update server", "Update Portainer Server alone.")
	entry("rollout", "Review and upgrade Agents in batches.")
	entry("egress", "Prepare or check Iron Proxy.")

	section("Back up and recover")
	entry("backup", "Create and verify an encrypted snapshot.")
	entry("restore", "Stage a local copy for a recovery rehearsal.")
	entry("recover", "Stage a specific snapshot on a replacement host.")

	section("Review and continue work")
	entry("work", "Read saved plans, receipts or removal checks.")
	entry("resume", "Recheck a saved plan before deciding.")
	entry("plan", "Save a proposed change for 15 minutes.")
	entry("apply", "Start a reviewed change without another prompt.")

	section("Manage the CLI")
	entry("update", "Check the installed Linux CLI for a signed update.")
	entry("update cli", "Review a CLI update or select a specific release.")
	entry("stacksmith-recover", "Separate Linux command to check CLI updates offline.")
	entry("uninstall cli", "Check dependencies before removing the CLI.")
	entry("licenses", "Read the license and third-party notices.")

	section("Options for supported commands")
	entry("--inventory FILE", "Use this inventory instead of "+defaultInventory+".")
	entry("--host NAME", "Select one host in the inventory.")
	entry("--fleet", "Select all hosts in the inventory.")
	entry("--catalog PATH", "Select a local app catalogue.")
	entry("--plan", "Save a preview. With apply, --plan ID starts it.")
	entry("--json", "Return one JSON value without prompts.")
	entry("--verbose", "Show full details.")
	entry("--ascii", "Use plain labels without color.")
	entry("-h, --help", "Show help for a command.")
	entry("-v, --version", "Show the version of this copy of Stacksmith.")
}

func (p printer) commandHelp(o options) error {
	if len(o.args) == 1 {
		p.commandIndex(o.verbose)
		return nil
	}
	args := o.args[1:]
	if o.preview && args[0] != "plan" && isChange(args[0]) {
		if len(args) == 1 && args[0] == "update" && o.host == "" {
			p.title("Choose what to preview on the Linux host")
			p.text("Stacksmith itself")
			p.raw(sudoCLI + "update cli --plan")
			p.text("Routine service maintenance")
			p.raw(sudoCLI + "plan update")
			return nil
		}
		args = append([]string{"plan"}, args...)
	}
	return p.help(args, o.verbose)
}

func (p printer) help(args []string, verbose bool) error {
	if len(args) > 1 && args[0] == "plan" && (!isChange(args[1]) || args[1] == "plan") {
		return errors.New("Only host changes can be previewed. See stacksmith plan --help.")
	}
	name := helpTopic(args)
	if name == "" || name == "help" {
		p.gettingStarted(runtime.GOOS != "linux")
		return nil
	}
	t, ok := topics[name]
	if !ok {
		return errors.New("unknown command")
	}
	command, _, _ := strings.Cut(name, " ")
	task := args
	if args[0] == "plan" {
		task = args[1:]
	}
	if len(task) > 1 && name == task[0] {
		switch name {
		case "init":
			return errors.New("Choose init server, init combined or init filter. For help choosing, use stacksmith setup on the Linux host.")
		case "catalog", "egress", "maintenance", "update", "rollout":
			return errors.New("Unknown action for " + name + ".")
		}
	}
	preview := args[0] == "plan" && command != "plan" && isChange(command)
	if preview {
		t.usage = "plan " + t.usage
		if name == "init server" || name == "init combined" {
			t.usage = "plan " + name + " [--config PATH]"
			t.example = "stacksmith " + name
			t.effect = "Check the selected private files and review the services that would start. This preview never collects or writes setup answers."
		}
		switch name {
		case "init":
			t.usage = "plan init ROLE [--config PATH]"
			t.effect = "Choose server, combined or filter. For either Server role, supply the private settings in advance. The filter takes no settings file."
		case "maintenance":
			t.usage = "plan maintenance ACTION"
			t.effect = "Choose install, enable, disable or update. Only update proposes a one-time run of routine maintenance."
		case "uninstall":
			t.effect = "Check dependencies and save a proposal to remove only the installed CLI. To check blockers without saving a plan, use work removal."
		case "update":
			t.effect = "This previews routine services. For the CLI itself use plan update cli. " + topics["maintenance update"].effect
		}
		if name == "upgrade" {
			t.usage = "plan upgrade"
		}
		if name == "join" {
			t.usage = "plan join SERVER [--config PATH]"
			t.effect = "Replace SERVER with the lowercase hostname from the private settings, without a scheme or port. This checks that Server without prompting. Installation would let it administer Docker through the Agent."
			t.example = "stacksmith join SERVER"
		}
		t.example = sudoCLI + "plan " + strings.TrimPrefix(strings.TrimPrefix(strings.TrimSuffix(t.example, " --plan"), "sudo "), "stacksmith ")
		p.title("Stacksmith" + p.sep() + "plan " + name)
	} else {
		p.title("Stacksmith" + p.sep() + name)
	}
	if runtime.GOOS != "linux" && (name == "apply" || name == "plan") {
		p.text("Run commands that use sudo on the Linux host.")
	} else if runtime.GOOS != "linux" && (isChange(command) || command == "setup" || command == "resume" || command == "work" || command == "rollout") {
		p.text("Run these examples on the Linux host.")
		p.executable = nil
	}
	switch {
	case preview || strings.HasPrefix(t.example, sudoCLI) && command != "verify":
		p.raw(sudoCLI + t.usage)
	case command == "socket-filter":
		p.raw(installedCLI + " " + t.usage)
	default:
		p.shell("stacksmith " + t.usage)
	}
	p.raw("")
	p.text(t.effect)
	if name == "recover" {
		p.text("To check a CLI update offline, use the separate command on that Linux host")
		p.raw("sudo stacksmith-recover")
	}
	if name == "plan" {
		p.text("plan update previews routine services. plan update cli previews the CLI. Use upgrade to check all managed services on one host.")
		p.text("From a workstation, select a host with an installed CLI")
		p.shell("stacksmith plan adopt --host compute --inventory fleet.yml")
		p.text("For supported previews, --fleet saves one review per host. Approval always targets a single host.")
	}
	if name == "apply" {
		p.text("To start an approved change over SSH, use the same host and inventory as the preview")
		p.shell("stacksmith apply --plan ID --host compute --inventory fleet.yml")
	}
	if name == "egress" {
		if preview {
			p.raw(sudoCLI + "plan egress verify")
		} else {
			p.raw(sudoCLI + "egress verify --plan")
		}
	}
	if name == "join" && !preview {
		p.text("Use the lowercase Server hostname without a scheme or port. After installation, register the Agent in Portainer and check access.")
		if verbose {
			p.text("This host needs Docker 28 or newer, the default /var/lib/docker location and Tailscale. Allow access to the Server status route before entering the secret.")
			p.raw(bootstrapGuide + "join-an-agent")
		}
	}
	if name == "update cli" || name == "update" && !preview {
		p.text("Stacksmith prepares offline recovery before replacement. After a disconnect, check this host without starting the CLI.")
		p.raw("sudo stacksmith-recover")
		if verbose {
			p.text("If the recovery tool is already installed, export a private copy of the review before approval")
			p.raw("sudo stacksmith-recover export")
			p.text("Restoring a compatible previous CLI requires a separate decision. Services, settings and data stay in place.")
		}
	}
	if preview {
		p.text("This saves a private plan for 15 minutes and stops. Review it before you decide. Running the apply command starts the change.")
	} else if name == "init server" || name == "init combined" {
		p.shell("stacksmith init server --check")
		p.shell("stacksmith " + name + " --setup")
		p.text("Allow individual admin devices or restrict login to this host. Saving private settings does not start services. Review the installation before deciding whether to start them. For scripts, use private files and --plan.")
	} else if isChange(args[0]) && args[0] != "plan" {
		if name == "uninstall" {
			p.text("Enter cancels at the handoff question. Only typing remove at the final review starts removal.")
			p.text("For interrupted work, check the host, saved record and journal. Only after independent reconciliation, repeat --reconciled once per unresolved full ID.")
		} else {
			p.text("If there is a change, review it before deciding. Type details for the full review. Enter postpones it.")
		}
		switch name {
		case "update":
			p.text("Preview the CLI update without installing it")
			p.shell("stacksmith update cli --plan")
		case "init":
			p.text("For a preview, name the role and use --plan with existing settings.")
		case "maintenance":
			p.text("For a preview, name the action and add --plan.")
		case "join":
			p.text("For a preview, name the configured Server and add --plan.")
		default:
			p.text("Use --plan to save a preview and stop.")
		}
	}
	p.raw("")
	p.title("Example")
	p.shell(t.example)
	if verbose {
		p.appHelp(name)
	}
	p.raw("")
	if !preview && (name == "init server" || name == "init combined") {
		p.text("For scripts, use private files with --plan --json. Interactive setup requires a terminal.")
	} else if name == "update" && !preview {
		p.text("For scripts, run with administrator access and name the target.")
		p.raw(sudoCLI + "update cli --plan --json")
	} else if !preview && name == "join" {
		p.text("For scripts, use the configured Server hostname in place of SERVER")
		p.raw(sudoCLI + "join SERVER --plan --json")
	} else if !preview && (name == "init" || name == "maintenance") {
		p.text("For scripts, run the explicit preview as an administrator.")
		p.raw(sudoCLI + strings.TrimPrefix(t.example, "stacksmith ") + " --json")
	} else if name == "resume" {
		p.text("For scripts, read saved evidence as an administrator.")
		p.raw(sudoCLI + "work --json")
	} else if name == "setup" {
		if verbose {
			p.title("Run Portainer here")
			p.text("The Portainer hostname must resolve to the Tailscale IPv4 shown by setup. Use an A record or a CNAME. Set the Cloudflare proxy status to DNS only. Have a certificate contact email ready.")
			p.text("Restrict the Cloudflare token to your zone with Zone / Zone / Read and Zone / DNS / Edit. Enter it only at the hidden prompt.")
			p.text("For device access, revocation and browser checks")
			p.raw(accessGuide)
			p.text("To check the host before entering any settings")
			p.shell("stacksmith init server --check --verbose")
			p.raw("")
			p.title("First Server sign-in")
			p.text("Set a temporary password at the hidden prompt. Sign in as admin from an allowed device at the printed HTTPS address.")
			p.text("Change the password under My account. Sign in again and open local on Home. Compare Host > Details > Hostname with this Docker host.")
			p.text("For an automated installation, the initial password is in the private file on the Server. Portainer still reads this mount at startup. After rotation it contains the old password.")
			p.raw("/etc/stacksmith/core/admin-password")
			p.raw("")
			p.title("Connect this host to an existing Server")
			p.text("Use the Portainer hostname and the Server's AGENT_SECRET. Enter the secret only at the hidden prompt. Check the destination before allowing contact. Install only the Agent here, then restrict the private connection and register it once.")
			p.raw(bootstrapGuide + "join-an-agent")
			p.raw("")
		} else {
			p.text("For DNS, token permissions and first sign-in")
			p.shell("stacksmith setup --help --verbose")
			p.raw("")
		}
		p.text("For scripts, supply private settings and preview the services as an administrator.")
		p.raw(sudoCLI + "init server --plan --json")
		p.text("For other roles, see init --help.")
	} else if name == "catalog" {
		p.text("For scripts, use catalog list --json or catalog search TERM --json.")
	} else if name != "socket-filter" {
		p.text("Use --json for scripts. Use --verbose for detail.")
	}
	return nil
}
