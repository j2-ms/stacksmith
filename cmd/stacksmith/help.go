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
		"inspect [user@]host",
		"From your workstation, read a Linux host over existing Tailscale SSH with /usr/bin/python3. Installs nothing. Credentials and journals stay unchecked, so a useful result exits 2. Use --inventory FILE with --fleet or --host NAME.",
		"stacksmith inspect operator@compute"},
	"status": {
		"status [--fleet | --host NAME]",
		"Read Docker, Tailscale and maintenance on Linux. Check the timer at boot, its next run and the separate service result. To pause scheduling, see maintenance disable --help. For installed hosts use SSH with --inventory FILE. Missing evidence exits 2.",
		"stacksmith status --fleet --inventory fleet.local.yml"},
	"discover": {
		"discover [--fleet | --host NAME]",
		"Read a Linux host locally or installed hosts over SSH. Review ownership and coverage before adoption. Use --json for the complete inventory.",
		"stacksmith discover --verbose"},
	"doctor": {
		"doctor [user@host]",
		"Read health and access findings. A destination uses Tailscale SSH and Python with the same limits as inspect. Use --fleet or --host NAME with --inventory FILE for installed CLIs over SSH. A local Linux check can also read private baselines when authorized. Exit 2 means failed or incomplete checks. For a fresh Server, use init server --check on that Linux host.",
		"stacksmith doctor operator@compute"},
	"brief": {
		"brief [--fleet | --host NAME]",
		"Read health counters. The summary omits resource names, addresses, labels and messages. Results with --host or --fleet still identify inventory hosts. Keep the whole result private.",
		"stacksmith brief --json"},
	"export": {
		"export [--fleet | --host NAME]",
		"Read an inventory proposal. Check identity, coverage and project names before saving privately. No inventory is overwritten.",
		"stacksmith export --fleet --inventory fleet.local.yml --json"},
	"verify": {
		"verify [APP] [--catalog PATH]",
		"Check Linux host health. With APP, use the original catalogue to check only declared directories and the private handoff. For SSH, add --host NAME and use the catalogue path on that host. Operator inputs, deployment and runtime health stay unchecked.",
		sudoCLI + "verify paperless --catalog /srv/catalogue"},
	"catalog": {
		"catalog list | search TERM",
		"Browse local descriptors without running hooks. Repeat --catalog with absolute paths to compare sources. The default is the current directory.",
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
		sudoCLI + "adopt --component maintenance --plan"},
	"init": {
		"init server | combined | filter",
		"Apply creates new infrastructure or only the socket filter. For guided Server settings use init server --setup. Use --config PATH for private server or combined settings. Inspect existing hosts before setup.",
		sudoCLI + "init combined --plan"},
	"init server": {
		"init server [--check | --setup | --config PATH]",
		"Use --check locally before DNS or credentials to check reserved Docker names and Traefik ports. This saves no plan. Exit 2 means blocked or unchecked resources. In a terminal, --setup reviews and saves only missing private inputs before planning. Planning repeats the checks. Apply starts Traefik and Portainer Server with Docker socket access.",
		sudoCLI + "init server --plan"},
	"init combined": {
		"init combined [--config PATH]",
		"Use private bootstrap settings on a new host. Apply starts Traefik, Portainer Server and a matching local Agent with Docker access.",
		sudoCLI + "init combined --plan"},
	"init filter": {
		"init filter",
		"Apply installs the systemd socket filter for Traefik. Existing containers keep their mounts until a separate handoff.",
		sudoCLI + "init filter --plan"},
	"join": {
		"join SERVER [--config PATH]",
		"Apply creates a Portainer Agent and grants the configured server Docker administration. Match the server in private bootstrap settings. Keep the shared secret out of arguments.",
		sudoCLI + "join admin.example.net --plan"},
	"prepare": {
		"prepare APP [--catalog PATH]",
		"For a new deployment, select a reviewed absolute catalogue path. Apply creates only declared directories and a private handoff when needed. Portainer deploys the app. For migration, preserve existing credentials and volumes. Adoption records a baseline only.",
		sudoCLI + "prepare paperless --catalog /srv/catalogue --plan"},
	"maintenance": {
		"maintenance install | enable | disable",
		"Install plans an updater and disabled timer. Enable separately to start scheduling. Disable pauses a recognized Core or legacy timer. Review status and any recovery first.",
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
		"update [server | cli]",
		"To update Stacksmith itself, use update cli. Plain update is for routine Traefik or Agent maintenance. Use update server to upgrade Portainer Server after a verified backup.",
		sudoCLI + "update --plan"},
	"update server": {
		"update server",
		"Apply can replace Portainer Server and migrate its database. First verify a matching backup and rehearse recovery. This leaves the CLI alone.",
		sudoCLI + "update server --plan"},
	"update cli": {
		"update cli [--tag TAG --commit SHA]",
		"Update Stacksmith to the latest signed stable release. This keeps a recovery copy and leaves services running. Finish pending work first. To choose a specific release, supply both the approved tag and the full 40-character commit.",
		sudoCLI + "update cli"},
	"uninstall": {
		"uninstall cli [--reconciled ID ...]",
		"On the installed Linux host, preview removal of only /usr/local/bin/stacksmith. Use work removal to check blockers without saving a plan. Hand off filter, observer, fleet and job dependencies first. Apply stops no services and preserves data, backups and journals. For interrupted work, check the host, saved plan and journal first. Only after independent reconciliation, repeat --reconciled once per unresolved full plan ID. This records your review for this removal only.",
		sudoCLI + "uninstall cli"},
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
		sudoCLI + "rollout status --inventory fleet.local.yml"},
	"rollout start": {
		"rollout start:HOST --inventory FILE",
		"On the trusted Linux coordinator, check Portainer and stage a canary Agent plan over SSH. Records progress. Replacement needs separate approval.",
		sudoCLI + "rollout start:spark --inventory fleet.local.yml"},
	"rollout status": {
		"rollout status --inventory FILE",
		"On the Linux coordinator, compare saved progress with the selected inventory and protected settings. Reads no API key and contacts no hosts. Check any pending host and its journal before acting.",
		sudoCLI + "rollout status --inventory fleet.local.yml"},
	"rollout next": {
		"rollout next --inventory FILE",
		"On the trusted Linux coordinator, recheck the canary and verified Agents. Saves a fresh batch for review and invalidates earlier batch approval.",
		sudoCLI + "rollout next --inventory fleet.local.yml"},
	"rollout approve": {
		"rollout approve:ID --inventory FILE",
		"On the trusted Linux coordinator, use the full reviewed approval ID. Replaces Agents one at a time and checks access through Portainer. Management may be interrupted. Check status after any disconnect.",
		sudoCLI + "rollout approve:\"$id\" --inventory fleet.local.yml"},
	"rollout resume": {
		"rollout resume --inventory FILE",
		"On the trusted Linux coordinator, verify the pending host and save confirmed progress without repeating an apply. Review the host journal first.",
		sudoCLI + "rollout resume --inventory fleet.local.yml"},
	"work": {
		"work [ID | removal]",
		"On the original Linux host, use authorized root access to read unfinished work and recent receipts. Use a full ID for the original impact or --verbose for all records. Use work removal to check blockers. No plan or approval is created.",
		sudoCLI + "work"},
	"work removal": {
		"work removal",
		"Read local CLI removal blockers as an authorized Linux root operator. Exit 2 means a dependency or missing evidence. Review external callers separately. This check saves no plan and removes nothing.",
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

func (p printer) help(args []string) error {
	name := helpTopic(args)
	if name == "" || name == "help" {
		p.title("Stacksmith" + p.sep() + "Portainer host toolkit")
		p.text("Read a host without installing there")
		p.shell("stacksmith inspect operator@compute")
		p.raw("")
		p.title("Workstation")
		p.text("inspect, doctor, catalog, secrets list")
		p.title("Linux host")
		p.text("status, discover, doctor, brief, export, verify")
		p.text("plan, adopt, init, join, prepare, apply, work")
		p.text("maintenance, update, rollout, egress")
		p.text("backup, restore, recover")
		p.title("CLI")
		p.text("update cli, uninstall cli, licenses")
		p.raw("")
		p.text("Check your version with -v or --version.")
		p.text("Use -h or --help for command details.")
		p.shell("stacksmith update cli --help")
		p.text("--host NAME or --fleet with --inventory FILE (default fleet.yml)")
		p.text("--catalog PATH selects a local source")
		p.text("--json returns one value without prompts")
		p.text("--verbose shows details")
		p.text("--ascii uses plain labels")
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
		if name == "init server" {
			t.usage = "plan init server [--config PATH]"
		}
		t.example = strings.Replace(strings.TrimSuffix(t.example, " --plan"), sudoCLI, sudoCLI+"plan ", 1)
		p.title("Stacksmith" + p.sep() + "plan " + name)
	} else {
		p.title("Stacksmith" + p.sep() + name)
	}
	switch {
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
	} else if name == "init server" {
		p.shell(sudoCLI + "init server --check")
		p.shell(sudoCLI + "init server --setup")
		p.text("Allow individual admin devices or restrict login to this host. Saving private settings does not start services. Review the installation before deciding whether to start them. For scripts, use private files and --plan.")
	} else if isChange(args[0]) && args[0] != "plan" {
		p.text("You need administrator access on the Linux host. In a terminal, review the change and decide whether to start it. Press Enter to decide later. The plan expires after 15 minutes.")
		p.text("Use --plan to save a preview and stop.")
	}
	p.raw("")
	p.title("Example")
	p.shell(t.example)
	p.raw("")
	if name == "init server" {
		p.text("Use --json with --check or --plan. Interactive setup requires a terminal.")
	} else if name != "socket-filter" {
		p.text("Use --json for scripts. Use --verbose for detail.")
	}
	return nil
}
