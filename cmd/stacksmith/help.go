package main

import (
	"errors"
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
		"Set up Portainer and Traefik on this Linux host. Start from your usual login in a private terminal. Check Docker and Tailscale first. Review the private settings before saving them, then decide whether to start services. Finish by signing in to Portainer over HTTPS.",
		"stacksmith setup"},
	"init": {
		"init [server | combined | filter]",
		"For a first host, use setup. Run init to choose a Server, a Server with a local Agent, or just the socket filter. Check this host before installation. For either Server role use --setup in a terminal or --config PATH with private settings.",
		"stacksmith init combined --plan"},
	"init server": {
		"init server [--check | --setup | --config PATH]",
		"Use --check locally before DNS or credentials to check reserved Docker names and Traefik ports. This saves no plan. Exit 2 means blocked or unchecked resources. In a terminal, --setup reviews and saves only missing private inputs before planning. Planning repeats the checks. Apply starts Traefik and Portainer Server with Docker socket access.",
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
		"Without a name, confirm the configured Server in a local terminal before contact. For a preview, script or Tailscale forwarding, supply the full Server name from the private settings. Installation grants the Server Docker administration through the Agent. Register the Agent in Portainer and check authenticated access separately.",
		"stacksmith join admin.example.net --plan"},
	"prepare": {
		"prepare APP [--catalog PATH]",
		"For a new deployment, select a reviewed absolute catalogue path. Apply creates only declared directories and a private handoff when needed. Portainer deploys the app. For migration, preserve existing credentials and volumes. Adoption records a baseline only.",
		sudoCLI + "prepare paperless --catalog /srv/catalogue --plan"},
	"maintenance": {
		"maintenance [install | enable | disable]",
		"Run maintenance to check the schedule, pause it or resume it. Install plans an updater and disabled timer. Enable separately to start scheduling. Disable pauses a recognized Core or legacy timer. Review status and any recovery first.",
		"stacksmith maintenance install --plan"},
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
		"update cli [--tag TAG --commit SHA]",
		"Check for a signed stable CLI update. Finish pending work first. Installation saves the previous executable and leaves services running. To choose a specific version, supply its stable tag and independently approved 40-character commit SHA together.",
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
func (p printer) gettingStarted() {
	narrow := p.width < 44
	if narrow {
		p.title("Portainer over HTTPS")
	} else {
		p.title("Set up Portainer with HTTPS on Linux")
	}
	p.shell("stacksmith setup")
	p.title("Check this host")
	p.shell("stacksmith status")
	p.raw("")
	p.title("Update Stacksmith")
	p.shell("stacksmith update")
	p.title("Upgrade services")
	p.shell("stacksmith upgrade")
	p.title("Resume saved work")
	p.shell("stacksmith resume")
	p.raw("")
	if !narrow {
		p.title("Inspect a host from your workstation")
		p.shell("stacksmith inspect operator@compute")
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
		p.gettingStarted()
		return
	}
	p.title("Stacksmith commands")
	p.text("For instructions and examples, add --help to a command.")
	p.shell("stacksmith setup --help")
	for _, group := range []struct{ title, commands string }{
		{"Set up a Linux host", "setup, init, join, adopt"},
		{"Check a host or fleet", "status, doctor, inspect, discover, brief, export, verify"},
		{"Prepare apps for Portainer", "catalog, secrets list, prepare"},
		{"Maintain services", "upgrade, maintenance, rollout, egress"},
		{"Back up and recover", "backup, restore, recover"},
		{"Review and continue work", "work, resume, plan, apply"},
		{"Manage the CLI", "update, update cli, uninstall cli, licenses"},
	} {
		p.raw("")
		p.title(group.title)
		p.text(group.commands)
	}
	p.raw("")
	p.title("Options")
	p.text("--host NAME or --fleet uses --inventory FILE (default " + defaultInventory + ").")
	p.text("--catalog PATH selects a local app catalogue.")
	p.text("--json returns one value without prompts for scriptable commands.")
	p.text("--verbose shows details. --ascii uses plain labels.")
}

func (p printer) commandHelp(o options) error {
	if len(o.args) == 1 {
		p.commandIndex(o.verbose)
		return nil
	}
	return p.help(o.args[1:])
}

func (p printer) help(args []string) error {
	name := helpTopic(args)
	if name == "" || name == "help" {
		p.gettingStarted()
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
		if name == "update" {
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
	switch {
	case !preview && (name == "adopt" || name == "maintenance" || name == "uninstall" || name == "init" || name == "update" || name == "update cli" || name == "upgrade" || name == "join" || name == "init server" || name == "init combined"):
		p.shell("stacksmith " + t.usage)
	case command == "work" || command == "rollout" || isChange(command) && command != "plan":
		p.raw(sudoCLI + t.usage)
	case command == "socket-filter":
		p.raw(installedCLI + " " + t.usage)
	default:
		p.shell("stacksmith " + t.usage)
	}
	p.raw("")
	p.text(t.effect)
	if preview {
		p.text("This saves a private plan for 15 minutes and stops. Review it before you decide. Running the apply command starts the change.")
	} else if name == "init server" || name == "init combined" {
		p.shell("stacksmith init server --check")
		p.shell("stacksmith " + name + " --setup")
		p.text("Allow individual admin devices or restrict login to this host. Saving private settings does not start services. Review the installation before deciding whether to start them. For scripts, use private files and --plan.")
	} else if isChange(args[0]) && args[0] != "plan" {
		p.text("In a Linux terminal, sudo may ask you to sign in. Review the change before deciding. Enter saves the plan for later. It expires after 15 minutes.")
		if name == "update" {
			p.text("Preview the CLI update without installing it")
			p.shell("stacksmith update cli --plan")
		} else {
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
	} else if name == "resume" {
		p.text("For scripts, read saved evidence with work --json.")
	} else if name == "setup" {
		p.text("For scripts, supply private settings and use init server --plan. For other roles, see init --help.")
	} else if name == "catalog" {
		p.text("For scripts, use catalog list --json or catalog search TERM --json.")
	} else if name != "socket-filter" {
		p.text("Use --json for scripts. Use --verbose for detail.")
	}
	return nil
}
