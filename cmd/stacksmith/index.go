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

func adminTask(command, description string) cli.Command {
	return cli.Command{Text: sudoCLI + command, Description: description}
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
		start.Title = "On the Linux host as your usual user"
	}
	sections = append(sections, start)
	if workstation {
		sections[0].Commands = append(sections[0].Commands,
			task("upgrade --plan", "Preview service restarts"),
			task("uninstall", "Review what to remove or keep"))
		// A long, quoted executable can consume several physical rows.
		// Keep the full index copyable and avoid repeating the path.
		if len(p.invocation("stacksmith --help --verbose"))+2 > p.width {
			sections = append(sections, cli.Section{Title: "On this workstation", Text: []string{
				"status --help (SSH), update --help (CLI)",
				"Find apps with catalog search TERM.",
			}})
			sections = append(sections, p.commands("All commands", task("--help --verbose", "")))
		} else {
			sections = append(sections, p.commands("On this workstation",
				task("status --help", "Check installed hosts over SSH"),
				task("catalog search TERM", "Find an app in a local checkout"),
				task("update --help", "How to update only the CLI"),
				task("--help --verbose", "All commands")))
		}
	} else {
		sections = append(sections, host.commands("Maintain this host",
			task("upgrade --plan", "Preview service restarts"),
			task("update", "Install the latest stable CLI"),
			task("resume", "Return to saved work"),
			task("uninstall", "Review what to remove or keep")))
		sections = append(sections, p.commands("All commands", task("--help --verbose", "")))
	}
	p.sections(sections...)
	p.text("Help -h or --help. Version -v or --version.")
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
		host.commands("Set up a Linux host",
			task("setup", setupTask),
			task("init", "Choose a Server, combined setup or filter"),
			task("init server --check", "Check readiness without credentials"),
			task("join", "Connect Docker to an existing Server"),
			task("adopt", "Record a baseline without changing ownership")),
		host.commands("Check a Linux host",
			task("status", "Check services and scheduled maintenance"),
			task("doctor", "Check health and access"),
			task("discover", "Identify services and who manages them"),
			task("brief", "Count findings without resource names"),
			task("export", "Propose a private inventory"),
			task("verify", "Check host health")),
		p.commands("On this computer",
			task("inventory check", "Validate a private fleet file offline"),
			task("status --help", "Check installed hosts over SSH"),
			task("catalog", "Browse a local catalogue"),
			task("catalog search TERM", "Find an app"),
			task("secrets list APP", "Show inputs and secret names"),
			task("licenses", "Read licenses and notices offline")),
		host.commands("Prepare apps on the Linux host",
			task("prepare APP --plan", "Preview files for deployment in Portainer"),
			adminTask("verify APP", "Check local app files without deploying")),
		host.commands("Maintain services on Linux",
			task("upgrade --plan", "Preview service restarts and downtime"),
			task("upgrade", "Review and approve a one-time upgrade"),
			task("maintenance", "Check, pause or resume the schedule"),
			task("maintenance update", "Review routine Traefik or Agent updates"),
			task("update server", "Review an update to Portainer Server"),
			adminTask("rollout status", "Check an Agent rollout on the coordinator"),
			task("egress --help", "Prepare or check Iron Proxy")),
		host.commands("Back up and recover on Linux",
			task("backup APP", "Create and verify an encrypted snapshot"),
			task("restore APP", "Stage a local copy for rehearsal"),
			task("recover APP@SNAPSHOT", "Stage a copy on a replacement host")),
		host.commands("Continue on the original host",
			task("resume", "Recheck a saved change"),
			adminTask("work", "Read private reviews and results"),
			adminTask("work removal", "Check what depends on the CLI"),
			adminTask("work discard ID", "Discard an unused review"),
			task("plan CHANGE", "Save a preview without applying it"),
			adminTask("apply --plan ID", "Start the change without another prompt")),
		host.commands("Manage Stacksmith on Linux",
			task("-v", "Check the installed version first"),
			task("update cli --plan", "Preview a CLI update"),
			task("update", "Install the latest signed stable CLI"),
			cli.Command{Text: "sudo stacksmith-recover", Description: "Check an interrupted CLI update offline"},
			task("uninstall", "Review what to remove or keep")),
		cli.Section{Title: "Options for supported commands", Commands: []cli.Command{
			{Text: "--inventory FILE", Description: "Use this inventory instead of " + defaultInventory},
			{Text: "--host NAME", Description: "Select one inventory host over SSH"},
			{Text: "--fleet", Description: "Select the entire inventory"},
			{Text: "--catalog PATH", Description: "Select an absolute catalogue path"},
			{Text: "--plan", Description: "Preview only. With apply, --plan ID starts the change"},
			{Text: "--json", Description: "Return one JSON value without prompts"},
			{Text: "--verbose", Description: "Show checks and troubleshooting details"},
			{Text: "--ascii", Description: "Use plain labels without color"},
			{Text: "-h, --help", Description: "Show command help"},
			{Text: "-v, --version", Description: "Show the version of this copy"},
		}},
	)
}

func (p printer) workstationAdvice(o options) {
	// The Linux host runs its own installed copy. Keep the requested task
	// and detail level, never a workstation executable or a remote value.
	task := "status"
	if len(o.args) == 1 {
		switch o.args[0] {
		case "discover", "doctor", "verify", "brief":
			task = o.args[0]
		}
	}
	p.text("Sign in to the Linux host and run")
	line := installedCLI + " " + task
	if o.verbose {
		line += " --verbose"
	}
	p.raw(line)
	if task != "brief" {
		p.next("To check installed hosts from this computer", "stacksmith", task, "--help")
	}
}
