package main

import (
	"errors"
	"os"
	"slices"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

// A guided task has a specific decision to make. Requests for help,
// inspections, explicit previews and evidence reports never prompt.
func (o options) guidedTask() bool {
	if o.asJSON || o.preview || o.check || o.setup || o.host != "" {
		return false
	}
	if o.all || len(o.args) == 0 {
		return false
	}
	if slices.Equal(o.args, []string{"uninstall", "cli"}) {
		return len(o.reconciled) == 0
	}
	if len(o.args) == 1 {
		switch o.args[0] {
		case "resume", "catalog", "init", "adopt", "maintenance", "uninstall":
			return true
		}
	}
	return false
}

// Start one task and return to the shell when it finishes. Never infer a
// different task or run a host check just to print the command index.
func (g *guide) startTask(o options, workstation bool) int {
	g.defaults, g.workstation = o, workstation
	if workstation && len(o.args) != 0 && o.args[0] == "resume" {
		g.diag.failure(o, terminalRequired("resume"))
		return 1
	}
	g.p.guided, g.diag.guided = true, true
	location, access := "Linux host", "Standard user"
	if workstation {
		location, access = "Operator workstation", "Read only"
	} else if os.Geteuid() == 0 {
		access = "Administrator"
	}
	host, hostErr := discovery.LocalHostname()
	if hostErr != nil {
		host = "Name unknown"
	}
	g.p.greeting(location)
	g.p.text(host + g.p.sep() + access)
	if !o.guidedTask() || workstation && o.args[0] != "catalog" ||
		o.config != "" && o.args[0] != "init" || len(o.roots) > 0 && o.args[0] != "catalog" {
		g.diag.warn("Check the command and its options. Run host changes in a Linux terminal.")
		return 1
	}

	var args []string
	var err error
	switch o.args[0] {
	case "catalog":
		args, err = g.application()
	case "init":
		args, err = g.chooseSetup()
	case "adopt":
		args, err = g.chooseBaseline()
	case "maintenance":
		args, err = g.scheduleTask()
	case "resume":
		args = []string{"work"}
	case "uninstall":
		args = []string{"work", "removal"}
		if len(o.args) == 1 {
			args = []string{"uninstall"}
		}
	default:
		return 1
	}
	if err == nil {
		err = g.task(args)
	} else if !errors.Is(err, quit) && !errors.Is(err, back) && g.ctx.Err() == nil {
		err = g.taskError(o, err)
	}
	return directExit(err, g.diag)
}
