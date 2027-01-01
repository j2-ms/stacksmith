package main

import (
	"errors"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

type topic struct {
	usage, effect, example string
}

var topics = map[string]topic{
	"inspect": {
		"inspect (retired)",
		"Remote inspection has retired. Sign in to the Linux host as usual. You can still use Tailscale networking for private access without Tailscale SSH.",
		"stacksmith inventory --help"},
	"status": {
		"status [--fleet | --host NAME] [--verbose]",
		"Read Docker, Tailscale and maintenance on Linux. Check the timer at boot, its next run and the separate service result. To pause scheduling, see maintenance disable --help. For installed hosts use SSH with --inventory FILE. Missing evidence exits 2.",
		"stacksmith status --fleet --inventory fleet.yml"},
	"discover": {
		"discover [--fleet | --host NAME]",
		"Read a Linux host locally or installed hosts over SSH. Review ownership and coverage before adoption. Use --json for the complete inventory.",
		"stacksmith discover --verbose"},
	"doctor": {
		"doctor [--fleet | --host NAME] [--verbose]",
		"Check health and access on the Linux host. Use --verbose for check IDs and evidence. For counts without resource names, use brief. Exit 2 means failed or incomplete checks. For a fresh Server, use init server --check on that host. From a workstation, use an inventory name and ordinary SSH to the installed CLI.",
		"stacksmith doctor --host compute --inventory fleet.yml"},
	"brief": {
		"brief [--fleet | --host NAME]",
		"Read health counters. The summary omits resource names, addresses, labels and messages. Results with --host or --fleet still identify inventory hosts. Keep the whole result private. Use doctor privately to identify the affected resources.",
		"stacksmith brief --json"},
	"export": {
		"export [--fleet | --host NAME] [--inventory FILE] [--coverage]",
		"Read a private v1 inventory proposal. Unselected entries and known projects on partial hosts stay in the file. Use --coverage to keep the selection and partial results alongside the inventory. No files are overwritten.",
		"stacksmith export --fleet --inventory fleet.yml --coverage --json"},
	"inventory": {
		"inventory check [--inventory FILE]",
		"Create a private fleet.yml in the current directory or choose another file. Check it offline before connecting to any hosts.",
		"stacksmith inventory check --inventory fleet.yml"},
	"inventory check": {
		"inventory check [--inventory FILE]",
		"Validate a private v1 fleet file without making connections. Use --verbose for addresses and projects. Use --json for a normalized inventory to compare privately.",
		"stacksmith inventory check --inventory fleet.yml"},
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
		"Preview a change and keep it on the original Linux host until you decide or discard it. Choose adopt, init, join, prepare, maintenance, update, upgrade, uninstall, backup, restore, recover or egress. Add --help after the task for its inputs.",
		sudoCLI + "plan adopt --component maintenance"},
	"adopt": {
		"adopt [--component NAME]",
		"Save a reference for future comparisons. In a terminal, choose a detected component. Use --component to select portainer, agent, traefik, maintenance, applications or all. A preview without a selection covers all recognized components. Existing workloads and owners stay in place.",
		"stacksmith adopt --component maintenance --plan"},
	"setup": {
		"setup",
		"Start or continue setup on this host. Run Portainer here over HTTPS or connect this Docker host to an existing Portainer Server. Return after a disconnect or CLI reinstall to check what is already here. Use a private Linux terminal with Tailscale and sudo. A new Server needs Docker with Compose, systemd, a hostname and a Cloudflare DNS token. An Agent needs the Server name and shared secret. Save settings and start services separately.",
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
		"Start Traefik, Portainer Server and a matching local Agent with Docker access. The Server readiness check covers Docker, shared names and Traefik ports. Check the Agent name, port 9001, Docker access and private routing separately. Register the Agent once in Portainer.",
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
		"Check for service upgrades on this Linux host. Compare images and managed Compose settings. When both match, the command finishes here. Otherwise review restarts, downtime and recovery. Replacing Portainer Server needs a matching verified backup less than 24 hours old. Other hosts, apps, the CLI and schedules stay unchanged.",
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
		"uninstall [cli | services | all]",
		"Check what depends on Stacksmith and choose what to remove. Keep private data by default. Review CLI removal, managed services or both on the Linux host.",
		"stacksmith uninstall"},
	"uninstall cli": {
		"uninstall cli [--reconciled ID ...]",
		"Remove only /usr/local/bin/stacksmith. Services, settings and data stay in place. Check dependencies with work removal. Hand off the filter, observer, fleet and external jobs before removing the CLI.",
		"stacksmith uninstall cli --plan"},
	"uninstall services": {
		"uninstall services",
		"Review the managed services and schedules to stop. Keep the CLI, settings, data and backups. Resolve shared dependencies first.",
		"stacksmith uninstall services --plan"},
	"uninstall all": {
		"uninstall all [--purge]",
		"Retire managed services and schedules before the CLI. Keep data by default. Only --purge requests a separate, irreversible erasure review. Save independent recovery evidence first.",
		"stacksmith uninstall all --plan"},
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
		"This command starts the reviewed change without another prompt. Replace ID with the full single-use ID from the review on the selected Linux host. Stacksmith rechecks the host, executable, inputs and effects before starting. If the result is missing, check saved work before acting. Never retry automatically.",
		sudoCLI + "apply --plan ID"},
	"rollout": {
		"rollout ACTION --inventory FILE",
		"On the trusted Linux coordinator, status reads progress. start:HOST and next stage Agent batches. approve:ID replaces Agents. discard:ID stops a rollout between batches or withdraws an unused batch. resume verifies an uncertain outcome without replaying it. Review each batch separately.",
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
	"rollout discard": {
		"rollout discard:ID --inventory FILE",
		"Use the discard ID shown by rollout status to stop here after a verified batch or withdraw an unused batch. Verified Agents stay in place. Save any host IDs from rollout status --verbose first. To discard those separate previews, use work discard ID on each original host.",
		sudoCLI + "rollout discard:ID --inventory fleet.yml"},
	"rollout resume": {
		"rollout resume --inventory FILE",
		"On the trusted Linux coordinator, verify the pending host and save confirmed progress without repeating an apply. Review the host journal first.",
		sudoCLI + "rollout resume --inventory fleet.yml"},
	"resume": {
		"resume [--verbose]",
		"Choose a saved change on the original Linux host. Opening a record changes nothing. Recheck the original selection before deciding whether to start it. Type details at either question for the full review.",
		"stacksmith resume"},
	"work": {
		"work [ID | removal | discard ID]",
		"Read private records on the original Linux host as an administrator. Use --verbose for every ID and time, or a full ID for the original effects. Use work removal to check blockers. Only work discard ID changes a record. It keeps your settings.",
		sudoCLI + "work"},
	"work removal": {
		"work removal",
		"As an administrator, check what depends on this CLI. Exit 2 means a dependency or missing evidence. Review external callers separately. This saves no plan and removes nothing.",
		sudoCLI + "work removal"},
	"work discard": {
		"work discard ID",
		"Abandon an unused proposal on its original host. Copy its full ID from work --verbose. Saved settings, completed changes and evidence of any interruption stay in place.",
		sudoCLI + "work discard ID"},
	"licenses": {
		"licenses", "Read embedded license and third-party notices offline. No root access or host changes.", "stacksmith licenses"},
	"version": {
		"--version", "Show the version of this copy of Stacksmith. Works offline.", "stacksmith -v"},
	"socket-filter": {
		"socket-filter", "Only systemd starts this service. To install it, review init filter on the Linux host. Check the socket with systemctl status stacksmith-filter.socket.", "sudo stacksmith init filter --plan"},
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

func (p printer) commandHelp(o options) error {
	if len(o.args) == 1 {
		if o.host != "" || o.all || o.customInventory() {
			return p.topicHelp([]string{"status"}, o)
		}
		p.commandIndex(o.verbose)
		return nil
	}
	args := o.args[1:]
	if o.preview && args[0] != "plan" && isChange(args[0]) {
		if len(args) == 1 && args[0] == "update" && o.host == "" && !o.all && !o.customInventory() {
			p.title("Choose what to preview on the Linux host")
			p.text("Stacksmith itself")
			p.raw(sudoCLI + "update cli --plan")
			p.text("Routine service maintenance")
			p.raw(sudoCLI + "plan update")
			return nil
		}
		args = append([]string{"plan"}, args...)
	}
	return p.topicHelp(args, o)
}

func (p printer) help(args []string, verbose bool) error {
	return p.topicHelp(args, options{verbose: verbose})
}

func (p printer) topicHelp(args []string, o options) error {
	verbose := o.verbose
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
		case "work":
			if correction(task) != "" {
				return errors.New("Use work removal, work discard ID or work ID.")
			}
		case "secrets":
			if task[1] != "list" {
				return errors.New("Use secrets list APP to see the required inputs.")
			}
		case "catalog", "egress", "inventory", "maintenance", "update", "rollout", "uninstall":
			return errors.New("Unknown action for " + name + ".")
		}
	}
	if command == "uninstall" {
		if o.purge || len(o.reconciled) > 0 {
			if err := o.validateUninstall(task); err != nil {
				return err
			}
		}
		if o.purge {
			t.usage = "uninstall all --purge"
			t.effect = "Review permanent loss of local data and removal of services and the CLI. Save a verified independent backup and the full review off this host. Check any retained application data and separate backups with their owners."
			t.example = "stacksmith uninstall all --purge --plan"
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
			t.usage = "plan uninstall cli | services | all"
			t.example = "stacksmith uninstall services"
			t.effect = "Choose cli, services or all to preview removal. Use work removal to check CLI dependencies without saving a plan."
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
	}
	if retired(args) {
		p.title("Stacksmith: " + name)
		p.retiredHelp(o, args)
		return nil
	}
	if o.host != "" || o.all || o.customInventory() && command != "inventory" && command != "rollout" {
		if !preview && remotePreview(name) {
			return p.topicHelp(append([]string{"plan"}, args...), o)
		}
		return p.selectedHelp(o, name, t, preview, task)
	}
	if o.customInventory() {
		if !safeInventoryPath(o.inventory) {
			return errors.New("Check the selected inventory path.")
		}
		// Rollout examples run on the Linux coordinator, even when
		// someone reads this help from a Windows workstation.
		t.example = strings.TrimSuffix(t.example, defaultInventory) + quoteArg(o.inventory, command == "inventory" && runtime.GOOS == "windows")
	}
	if preview {
		p.title("Stacksmith: plan " + name)
	} else {
		p.title("Stacksmith: " + name)
	}
	if name == "socket-filter" {
		p.text(t.effect)
		p.title("Example")
		p.raw(t.example)
		return nil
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
	default:
		p.shell("stacksmith " + t.usage)
	}
	p.raw("")
	p.text(t.effect)
	if command == "inventory" {
		p.title("Example private fleet.yml")
		p.raw("schemaVersion: 1")
		p.raw("hosts:")
		p.raw("  compute:")
		p.raw("    address: operator@compute.example")
		p.raw("    role: agent")
		p.text("Replace compute with the exact Linux hostname for --host. Put the approved SSH login or destination in address. Choose server, agent or combined. Keep credentials elsewhere.")
		p.raw(inventoryGuide)
	}
	if command == "export" {
		p.exportHelp()
	}
	if name == "setup" {
		p.text("If you run a new Server here, setup checks this host before asking for credentials. For a separate readiness report before setup, run")
		p.raw("stacksmith init server --check")
		p.text("For an existing Server, arrange a private route from that Server to the Agent on TCP 9001. Allow this host to read Server status over HTTPS. Register the Agent separately in Portainer.")
	}
	if name == "backup" {
		p.text("Missing settings? Check the expected repository mount and /etc/stacksmith/recovery first. For a new repository only, follow Provision once. Never initialize over a missing or existing backup.")
		p.raw(recovery.ProvisionGuide)
	}
	if name == "work" || name == "resume" || name == "plan" {
		p.text("To continue setup, run stacksmith setup on the original host.")
		if verbose {
			p.text("A plan describes a proposed change. An approval starts it once, after a fresh check. A receipt records the result. If the reply was lost, check the operation journal before deciding what to do next.")
			p.raw(sudoCLI + "work --verbose")
			p.raw(sudoCLI + "work discard ID")
		}
	}
	if slices.Contains([]string{"status", "discover", "brief", "doctor", "export"}, name) {
		p.text("Use the Linux hostname under hosts with --host. The SSH destination belongs in address.")
		p.shell("stacksmith inventory --help")
		p.raw(inventoryGuide)
		if runtime.GOOS != "linux" && !strings.Contains(t.example, "--host ") && !strings.Contains(t.example, "--fleet") {
			t.example += " --host compute --inventory fleet.yml"
		}
	}
	if command == "uninstall" {
		if name == "uninstall cli" {
			p.text("For interrupted work, check the host, saved record and journal. Only after independent reconciliation, repeat --reconciled once per unresolved full ID.")
		}
		if o.purge {
			if preview {
				p.text("This preview removes nothing. A separate apply requires the full erasure review ID and --erase HOST with the exact hostname.")
			} else {
				p.text("Erasure needs a separate decision tied to the reviewed host. In a terminal, type erase followed by the exact hostname only when ready. A generic yes cannot approve erasure.")
			}
		}
		p.text("For dependencies, interruption and checks after removal")
		p.raw(removalGuide)
	}
	if name == "recover" || name == "restore" {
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
		p.text("Use the lowercase Server hostname without a scheme or port. Arrange private access from the Server to TCP 9001 and allow this host to read Server status over HTTPS. After installation, check Home in Portainer before registering the Agent.")
		if verbose {
			p.text("This host needs Docker 28 or newer, the default /var/lib/docker location and Tailscale. Allow access to the Server status route before entering the secret.")
			p.raw(bootstrapGuide + "join-an-agent")
		}
	}
	if name == "update cli" || name == "update" && !preview {
		p.text("Check the installed version first. On v0.5.0 or v0.6.0, prepare recovery once before the first update.")
		p.raw("https://github.com/j2-ms/stacksmith/blob/main/docs/release.md#prepare-the-first-update")
		p.text("Later versions prepare recovery before replacement. After a disconnect, check this host without starting the CLI.")
		p.raw("sudo stacksmith-recover")
		if verbose {
			p.text("If the review adds or replaces the recovery tool, save the full preview privately off this host. The original tool cannot export a newer review.")
			p.text("With the current tool installed, export the matching review before approval")
			p.raw("sudo stacksmith-recover export")
			p.text("Restoring a compatible previous CLI requires a separate decision. Services, settings and data stay in place.")
		}
	}
	if preview {
		p.text("This saves a private preview and stops. Review it before you decide. Running the apply command starts the change.")
	} else if name == "init server" || name == "init combined" {
		p.shell("stacksmith init server --check")
		p.shell("stacksmith " + name + " --setup")
		p.text("Allow individual admin devices or restrict login to this host. Saving private settings does not start services. Review the installation before deciding whether to start them. For scripts, use private files and --plan.")
	} else if isChange(args[0]) && args[0] != "plan" {
		if command == "uninstall" {
			p.text("Enter cancels. Review the target and the recovery instructions before typing the requested confirmation.")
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
		case "uninstall":
			p.text("For a preview, choose cli, services or all and add --plan.")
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
			p.environmentWizard()
			p.text("Change the password under My account. Sign in again and open local on Home. Compare Host > Details > Hostname with this Docker host.")
			p.text("For an automated installation, the initial password is in the private file on the Server. Portainer still reads this mount at startup. After rotation it contains the old password.")
			p.raw("/etc/stacksmith/core/admin-password")
			p.raw("")
			p.title("Connect this host to an existing Server")
			p.text("Authorize only the Server to reach the Agent before enabling any forwarding. Check the Portainer hostname before allowing contact. Enter the Server's AGENT_SECRET only at the hidden prompt. Setup installs only the Agent here. Verify the private connection and check Home in Portainer. If the environment is missing, register it once.")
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

const inventoryGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/operators.md#inspect-a-fleet"

func (p printer) exportHelp() {
	p.text("Exit 0 covers the selection. Exit 2 means partial evidence. Keep the existing file. Exit 1 has no proposal.")
	p.text("An unknown local role is an observation only. With --coverage, a null inventory means there is no usable proposal. Never redirect into the file you are reading.")
}

func (o options) validHelpSelection() bool {
	return safeInventoryPath(o.inventory) && (o.all && o.host == "" || !o.all && fleet.ValidName(o.host))
}

func (o options) customInventory() bool {
	return o.inventory != "" && o.inventory != defaultInventory
}

// Installed hosts accept explicit previews for these changes. Reading
// their help must never imply the interactive task itself runs over SSH.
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

// A retired positional login never selects an inventory host, even when
// combined with a valid --host or --fleet. Keep the fallback offline.
func (p printer) retiredHelp(o options, args []string) {
	t := topics["inspect"]
	p.text(t.effect)
	p.title("On the Linux host")
	p.raw("stacksmith status")
	if args[0] == "doctor" {
		p.raw("stacksmith doctor")
	}
	p.text("For installed hosts, use a private inventory and ordinary SSH from your workstation.")
	p.title("Example")
	if len(args) == 1 && o.validHelpSelection() {
		p.command(o.command("status")...)
		return
	}
	p.shell(t.example)
}

// Never turn a remote preview into a local one in help. Use trusted examples,
// preserving the explicit selection and quoting paths for the client's shell.
// Help is offline and never has to open the selected file.
func (p printer) selectedHelp(o options, name string, t topic, preview bool, task []string) error {
	command, _, _ := strings.Cut(name, " ")
	if command == "update" && name == "update" {
		preview = true
		t.effect = "Preview routine service maintenance, leaving Portainer Server and the CLI in place."
	}
	if !supportsRemoteHelp(name, false) {
		return errors.New("This command needs a local Linux session. No connection was requested.")
	}
	if !supportsRemoteHelp(name, o.all) {
		return errors.New("Choose one installed host with --host NAME.")
	}
	if !o.validHelpSelection() {
		if o.host != "" || o.all || !safeInventoryPath(o.inventory) {
			return errors.New("Choose one inventory name with --host or use --fleet. Check the inventory path.")
		}
		p.title("Choose a host from the inventory")
		p.text("Check the file offline first. Use --host NAME with a Linux hostname listed under hosts.")
		p.command("stacksmith", "inventory", "check", "--inventory", o.inventory)
		return nil
	}
	if len(task) > 1 && slices.Contains([]string{"status", "discover", "brief", "export"}, command) {
		return errors.New("Use --host NAME to select one inventory host. Omit any additional destination.")
	}
	if err := o.remotePaths(); err != nil {
		return err
	}
	args := strings.Fields(name)
	app := func(index int) string {
		if len(task) == index+1 && appID.MatchString(task[index]) {
			return task[index]
		}
		return "APP"
	}
	if preview {
		args = append([]string{"plan"}, args...)
		switch name {
		case "init":
			args = append(args, "server")
		case "maintenance":
			args = append(args, "update")
		case "join":
			args = append(args, "SERVER")
		case "adopt":
			if len(task) > 1 {
				if len(task) != 2 || !adopt.ValidComponent(task[1]) {
					return errors.New("Choose portainer, agent, traefik, maintenance, applications or all.")
				}
				args = append(args, "--component", task[1])
			}
		case "prepare", "backup", "restore":
			if name == "restore" && len(task) > 1 && strings.Contains(task[1], "@") {
				args = append(args, "APP@SNAPSHOT")
			} else {
				args = append(args, app(1))
			}
		case "recover":
			args = append(args, "APP@SNAPSHOT")
		case "egress":
			args = append(args, "verify")
		}
	} else {
		switch name {
		case "plan":
			args = append(args, "adopt", "--component", "maintenance")
		case "apply":
			args = append(args, "--plan", "ID")
		case "catalog":
			args = append(args, "list")
		case "catalog search":
			args = append(args, "TERM")
		case "secrets":
			args = append(args, "list", app(2))
		case "verify":
			if len(task) > 1 || len(o.roots) != 0 {
				args = append(args, app(1))
			}
		}
	}
	if command == "prepare" || command == "verify" || command == "catalog" || command == "secrets" {
		args = withRoots(args, o.roots)
	}
	if command == "init" || command == "join" {
		if o.config != "" {
			args = append(args, "--config", o.config)
		}
	}
	if command == "export" && o.coverage {
		args = append(args, "--coverage")
	}
	p.title("From this computer over SSH")
	p.text(t.effect)
	if command == "export" {
		p.exportHelp()
	}
	if preview || command == "plan" {
		p.text("This saves a review on each selected host. No change starts.")
	}
	p.title("Example")
	p.command(o.command(args...)...)
	if !preview {
		p.raw(inventoryGuide)
	}
	return nil
}
