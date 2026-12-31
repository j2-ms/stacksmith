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
		sudoCLI + "verify paperless --catalog /srv/catalogue"},
	"catalog": {
		"catalog [list | search TERM] [--catalog PATH]",
		"Run catalog to choose an app and see its inputs. Portainer deploys apps. For scripts, use catalog list or catalog search. No hooks run. Repeat --catalog with absolute paths to compare sources. The default is the current directory.",
		"stacksmith catalog list --catalog /srv/catalogue"},
	"catalog list": {
		"catalog list [--catalog PATH]",
		"List apps in local catalogues without running hooks. Repeat --catalog with absolute paths to compare sources. Use catalog in a terminal to choose an app and see its inputs.",
		"stacksmith catalog list --catalog /srv/catalogue"},
	"catalog search": {
		"catalog search TERM [--catalog PATH]",
		"Search local app names, IDs and requirements without running hooks. Repeat --catalog to search more checkouts.",
		"stacksmith catalog search paper --catalog /srv/catalogue"},
	"secrets": {
		"secrets list APP [--catalog PATH]",
		"Review operator inputs, generated secret names, directory variables and intended paths and owners. Reads only the catalogue. No host files checked or secrets generated. Select one source for a duplicate ID.",
		"stacksmith secrets list paperless --catalog /srv/catalogue"},
	"plan": {
		"plan CHANGE [--host NAME]",
		"Save a change for review on Linux. Use --inventory FILE for an installed SSH host. Check the host, effects, recovery and expiry. Running the apply command starts the change without another prompt.",
		sudoCLI + "plan adopt --component maintenance"},
	"adopt": {
		"adopt [--component NAME]",
		"Record a write-once comparison baseline on apply. Choose portainer, agent, traefik, maintenance or applications. The default covers all recognized components. Existing workloads and owners stay in place.",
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
		"Use --check locally before DNS or credentials to check reserved Docker names and Traefik ports. This saves no plan. Exit 2 means blocked or unchecked resources. In a terminal, --setup asks before saving missing inputs or replacing a stale device list. Planning repeats the checks. Apply starts Traefik and Portainer Server with Docker socket access.",
		sudoCLI + "init server --plan"},
	"init combined": {
		"init combined [--setup | --config PATH]",
		"Use private bootstrap settings or review missing inputs with --setup. A separate installation starts Traefik, Portainer Server and a matching local Agent with Docker access.",
		"stacksmith init combined --plan"},
	"init filter": {
		"init filter",
		"Apply installs the systemd socket filter for Traefik. Existing containers keep their mounts until a separate handoff.",
		sudoCLI + "init filter --plan"},
	"join": {
		"join [SERVER] [--config PATH]",
		"Without a name, fill missing Agent settings and confirm the configured Server in a local terminal before contact. For a preview, script or Tailscale forwarding, supply the full Server name from the private settings. Installation grants the Server Docker administration through the Agent. Register the Agent in Portainer and check authenticated access separately.",
		"stacksmith join admin.example.net --plan"},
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
		"Review a one-time upgrade of the managed services on this Linux host. Check current and proposed images, restarts, downtime and recovery. Replacing Portainer Server needs a matching verified backup less than 24 hours old. Review a new backup separately if offered. This leaves other hosts, apps, the CLI and schedules alone.",
		"stacksmith upgrade"},
	"maintenance update": {
		"maintenance update",
		"Run the installed updater's routine Traefik or Agent maintenance. Portainer Server and the CLI stay in place. Use upgrade for a one-time review of all managed services on this host.",
		sudoCLI + "maintenance update --plan"},
	"update server": {
		"update server",
		"Apply can replace Portainer Server and migrate its database. First verify a matching backup and rehearse recovery. This leaves the CLI alone.",
		sudoCLI + "update server --plan"},
	"update cli": {
		"update cli [--tag TAG --commit SHA | --candidate TAG]",
		"Check for a signed stable CLI update. Finish pending work first. Installation saves the previous executable and leaves services running. To choose a specific version, supply its stable tag and independently approved 40-character commit SHA together. To try one verified prerelease on this installation use --candidate vX.Y.Z from the current stable CLI. Ordinary updates stay on stable.",
		"stacksmith update cli --plan"},
	"uninstall": {
		"uninstall cli [--reconciled ID ...]",
		"Check this host before removing only /usr/local/bin/stacksmith. Type plan to save a preview if the checks pass. Use work removal to check blockers without saving a plan. Hand off filter, observer, fleet and job dependencies first. Apply stops no services and preserves data, backups and journals. For interrupted work, check the host, saved plan and journal first. Only after independent reconciliation, repeat --reconciled once per unresolved full plan ID. This records your review for this removal only.",
		"stacksmith uninstall cli"},
	"backup": {
		"backup APP",
		"Apply writes an encrypted restic snapshot from Portainer or a prepared export. Confirm private recovery settings and a separate password copy first.",
		sudoCLI + "backup portainer --plan"},
	"restore": {
		"restore APP",
		"Apply stages the latest verified local snapshot as private plaintext for an isolated rehearsal. Live data stays in place.",
		sudoCLI + "restore portainer --plan"},
	"recover": {
		"recover APP@SNAPSHOT",
		"Apply stages a private archive on a replacement host. Supply the complete approved snapshot ID and verify it against the independent receipt. No live data is replaced.",
		sudoCLI + "recover \"portainer@$snapshot\" --plan"},
	"egress": {
		"egress init | verify",
		"Plan private Iron Proxy resources or policy checks. Apply can create a CA and policy or run connection probes. Deployment and client trust are separate.",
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
		"apply --plan ID [--host NAME]",
		"This command starts the reviewed change without another prompt. Use its full ID on the selected Linux host within 15 minutes. If the result is missing, check the host and operation journal. Never retry automatically.",
		sudoCLI + "apply --plan \"$id\""},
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
		"On the trusted Linux coordinator, use the full reviewed approval ID. Replaces Agents one at a time and checks access through Portainer. Management may be interrupted. Check status after any disconnect.",
		sudoCLI + "rollout approve:\"$id\" --inventory fleet.yml"},
	"rollout resume": {
		"rollout resume --inventory FILE",
		"On the trusted Linux coordinator, verify the pending host and save confirmed progress without repeating an apply. Review the host journal first.",
		sudoCLI + "rollout resume --inventory fleet.yml"},
	"resume": {
		"resume [--verbose]",
		"Choose a saved change on this Linux host. Read it, recheck the original plan and decide whether to start it. Opening a record changes nothing. Use work for a read-only report.",
		"stacksmith resume"},
	"work": {
		"work [ID | removal]",
		"Read private plans and receipts on the original Linux host as an administrator. Use a full ID for the original effects or --verbose for all records. Use work removal to check blockers. This command never saves, resumes or approves work.",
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
	entry("upgrade", "Upgrade managed services on this host once.")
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
	entry("update", "Check for a signed Stacksmith update on this host.")
	entry("update cli", "Review a CLI update or select a specific release.")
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
	return p.help(o.args[1:], o.verbose)
}

func (p printer) help(args []string, verbose bool) error {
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
	preview := args[0] == "plan" && command != "plan" && isChange(command)
	if preview {
		t.usage = "plan " + t.usage
		if name == "init server" || name == "init combined" {
			t.usage = "plan " + name + " [--config PATH]"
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
			t.effect = topics["maintenance update"].effect
		}
		if name == "upgrade" {
			t.usage = "plan upgrade"
		}
		if name == "join" {
			t.usage = "plan join SERVER [--config PATH]"
			t.effect = "Supply the full name from the selected private settings. This preview checks that Server without prompting. Installation would let the Server administer Docker through the Agent."
		}
		t.example = sudoCLI + "plan " + strings.TrimPrefix(strings.TrimPrefix(strings.TrimSuffix(t.example, " --plan"), "sudo "), "stacksmith ")
		p.title("Stacksmith" + p.sep() + "plan " + name)
	} else {
		p.title("Stacksmith" + p.sep() + name)
	}
	if runtime.GOOS != "linux" && (isChange(command) || command == "setup" || command == "resume" || command == "work" || command == "rollout") {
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
	if name == "update cli" || name == "update" && !preview {
		p.text("Stacksmith prepares offline recovery before replacement. After a disconnect, check this host without starting the CLI.")
		p.raw("sudo stacksmith-recover")
		if verbose {
			p.text("To keep a private review copy off this host before approval")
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
		p.text("In a Linux terminal, sudo may ask you to sign in. Review the change before deciding. Enter saves the plan for later. It expires after 15 minutes.")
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
	p.raw("")
	if !preview && (name == "init server" || name == "init combined") {
		p.text("For scripts, use private files with --plan --json. Interactive setup requires a terminal.")
	} else if name == "update" && !preview {
		p.text("For scripts, run with administrator access and name the target.")
		p.raw(sudoCLI + "update cli --plan --json")
	} else if !preview && (name == "init" || name == "maintenance" || name == "join") {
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
