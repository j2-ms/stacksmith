package main

import (
	"runtime"

	"github.com/j2-ms/cli"
)

// Group related tasks so the renderer can align each group independently.
// Workstation examples use the selected client. Anything to run after
// signing in to Linux names the installed command on that host.
func (p printer) commands(title string, commands ...cli.Command) cli.Section {
	for i, c := range commands {
		commands[i].Text = p.invocation(c.Text)
		if commands[i].Text == "" {
			commands[i].Text = "[check the executable path]"
		}
	}
	return cli.Section{Title: title, Commands: commands}
}

func task(command, description string) cli.Command {
	return cli.Command{Text: "stacksmith " + command, Description: description}
}

const setupTask = "Start or continue setup on this host"

func (p printer) gettingStarted(workstation bool) {
	host := p
	var sections []cli.Section
	first := "Get started"
	if workstation {
		first = "On the Linux host"
		host.executable = nil
	}
	if p.width < 44 {
		sections = append(sections, host.commands(first,
			task("setup", setupTask),
			task("status", "Check this host"),
			task("doctor", "Check health"),
			task("uninstall", "Review removal")))
		if workstation {
			sections[0].Text = []string{"Sign in as usual."}
		}
		sections = append(sections, p.commands("All commands", task("--help --verbose", "")))
		p.sections(sections...)
		p.text("-h or --help")
		p.text("-v or --version")
		return
	}
	start := host.commands(first,
		task("setup", setupTask),
		task("status", "See what's running"),
		task("doctor", "Check health and access"))
	if workstation {
		start.Text = []string{"Sign in as usual, for example over SSH."}
	}
	sections = append(sections, start)
	if workstation {
		sections[0].Commands = append(sections[0].Commands, task("uninstall", "Review removal and retained data"))
		// A long, quoted executable can consume several physical rows.
		// Keep the full index copyable and avoid repeating the path.
		if len(p.invocation("stacksmith --help --verbose"))+2 > p.width {
			sections = append(sections, cli.Section{Title: "On this workstation", Text: []string{
				"Use status with an inventory or browse a local app catalogue.",
			}})
		} else {
			sections = append(sections, p.commands("On this workstation",
				task("status --help", "Check installed hosts over SSH"),
				task("catalog", "Explore a local app catalogue")))
		}
	} else {
		sections = append(sections, host.commands("Maintain this host",
			task("update", "Update the CLI"),
			task("upgrade", "Review service changes"),
			task("uninstall", "Review removal and retained data"),
			task("resume", "Continue another task")))
	}
	sections = append(sections, p.commands("All commands", task("--help --verbose", "")))
	p.sections(sections...)
	p.text("Add -h or --help for examples.")
	p.text("Use -v or --version to check this CLI.")
}

func (p printer) commandIndex(verbose bool) {
	if !verbose {
		p.gettingStarted(runtime.GOOS != "linux")
		return
	}
	host := p
	if runtime.GOOS != "linux" {
		host.executable = nil
	}
	p.sections(
		cli.Section{Title: "Commands", Text: []string{
			"Sign in to the Linux host for setup and changes. Add --help to a command for examples.",
			"On a workstation, use a private inventory for checks over SSH. Use an inventory name with --host or select --fleet.",
		}},
		host.commands("Set up a Linux host",
			task("setup", setupTask),
			task("init", "Choose Server, combined or socket filter"),
			task("init server --check", "Check readiness without credentials"),
			task("join", "Connect Docker to an existing Server"),
			task("adopt", "Record a baseline without changing ownership")),
		host.commands("Check a host or fleet",
			task("status", "Check services and scheduled maintenance"),
			task("doctor", "Check health and access"),
			task("discover", "Identify services and who manages them"),
			task("brief", "Count findings without resource names"),
			task("export", "Propose a private inventory"),
			task("verify", "Check host health or prepared app files")),
		p.commands("On this computer",
			task("inventory check", "Validate a private fleet file offline"),
			task("status --help", "Find installed hosts using an inventory"),
			task("catalog", "Browse a local catalogue"),
			task("catalog search TERM", "Find an app"),
			task("secrets list APP", "Show inputs and secret names"),
			task("licenses", "Read licenses and notices offline")),
		host.commands("Prepare apps on the Linux host",
			task("prepare APP --plan", "Preview files for deployment in Portainer"),
			task("verify APP", "Check local app files without deploying")),
		host.commands("Maintain services on Linux",
			task("upgrade", "Check managed services for updates"),
			task("maintenance", "Check, pause or resume the schedule"),
			task("maintenance update", "Review routine Traefik or Agent updates"),
			task("update server", "Review an update to Portainer Server"),
			task("rollout status", "Check an Agent rollout on the coordinator"),
			task("egress --help", "Prepare or check Iron Proxy")),
		host.commands("Back up and recover on Linux",
			task("backup APP", "Create and verify an encrypted snapshot"),
			task("restore APP", "Stage a local copy for rehearsal"),
			task("recover APP@SNAPSHOT", "Stage a copy on a replacement host")),
		host.commands("Continue on the original host",
			task("resume", "Find another task and recheck it"),
			task("work", "Read private records as an administrator"),
			task("work removal", "Check dependencies without removing anything"),
			task("work discard ID", "Discard an unused proposal"),
			task("plan CHANGE", "Save a proposal without applying it"),
			task("apply --plan ID", "Start a reviewed change without another prompt")),
		host.commands("Manage Stacksmith on Linux",
			task("update", "Check the installed CLI for a signed update"),
			task("update cli --plan", "Preview a CLI update"),
			cli.Command{Text: "sudo stacksmith-recover", Description: "Check an update offline"},
			task("uninstall", "Review CLI or service removal, or both")),
		cli.Section{Title: "Options for supported commands", Commands: []cli.Command{
			{Text: "--inventory FILE", Description: "Use this inventory instead of " + defaultInventory},
			{Text: "--host NAME", Description: "Select one inventory host"},
			{Text: "--fleet", Description: "Select the entire inventory"},
			{Text: "--catalog PATH", Description: "Select an app catalogue"},
			{Text: "--plan", Description: "Preview only. With apply, --plan ID starts the change"},
			{Text: "--json", Description: "Return one JSON value without prompts"},
			{Text: "--verbose", Description: "Show full details"},
			{Text: "--ascii", Description: "Use ASCII cues without color"},
			{Text: "-h, --help", Description: "Show command help"},
			{Text: "-v, --version", Description: "Show the version of this copy"},
		}},
	)
}

func (p printer) workstationAdvice() {
	p.text("Sign in to the Linux host as usual, for example over SSH. Run this there")
	p.raw("stacksmith status")
	p.next("For installed hosts, check from this workstation", "stacksmith", "status", "--help")
}
