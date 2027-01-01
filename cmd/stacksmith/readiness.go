package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func (p printer) readinessSummary(r base.Readiness) (blocked, unchecked int) {
	counts := map[string]int{}
	for _, check := range r.Checks {
		counts[check.Status]++
	}
	p.title(r.Host + p.sep() + "Server readiness")
	p.text(fmt.Sprintf("%d blocked, %d unchecked, %d clear", counts["blocked"], counts["unchecked"], counts["clear"]))
	return counts["blocked"], counts["unchecked"]
}

func (p printer) readinessChecks(r base.Readiness, verbose bool) {
	for _, status := range []string{"blocked", "unchecked", "clear"} {
		if status == "clear" && !verbose {
			continue
		}
		for _, check := range r.Checks {
			if check.Status != status {
				continue
			}
			if status == "clear" {
				p.text("Clear" + p.sep() + check.Resource)
				continue
			}
			p.raw("")
			p.warn(status + p.sep() + check.Resource)
			p.text(strings.TrimSuffix(check.Message, ".") + ".")
		}
	}
	p.raw("")
}

func (p printer) readiness(r base.Readiness, verbose bool) {
	p.readinessSummary(r)
	p.readinessChecks(r, verbose)
	clear := r.Err() == nil
	if clear {
		p.text("Local checks passed. Reserved Docker names are available. Traefik can bind TCP 80, 443 and 8082 on the required addresses.")
		p.text("No resources reserved. Point the Portainer hostname at " + r.Address + ".")
	} else if canSetUpServer(r) {
		p.text("Some resources are unchecked. Setup can check again with sudo before asking for private settings.")
	} else {
		p.text("Preserve existing resources. Resolve the findings before setup.")
	}
	p.text("No plan saved. No services started.")
	if clear {
		p.next("Once DNS resolves here, choose to run Portainer on this host", installedCLI, "setup")
	} else if canSetUpServer(r) {
		p.next("To recheck, choose to run Portainer on this host", installedCLI, "setup")
	}
}

func (g *guide) checkServer() (base.Readiness, error) {
	result, _, err := g.run(g.ctx, options{args: []string{"init", "server"}, check: true})
	if err != nil {
		return base.Readiness{}, err
	}
	r, ok := result.(base.Readiness)
	if !ok || len(r.Checks) == 0 {
		return base.Readiness{}, errors.New("Could not check this host. Review local access before setup.")
	}
	return r, nil
}

// A standard account may be unable to inspect private resources. The
// protected task checks again before collecting or writing any inputs.
func canSetUpServer(r base.Readiness) bool {
	for _, c := range r.Checks {
		if c.Status == "clear" || c.Status == "unchecked" && os.Geteuid() != 0 {
			continue
		}
		return false
	}
	return len(r.Checks) > 0
}

func (g *guide) stopSetup(r base.Readiness) error {
	diag := g.diag
	diag.guided = false
	if g.defaults.verbose {
		diag.readiness(r, true)
	} else {
		diag.title(r.Host + diag.sep() + "Before setup")
		if os.Geteuid() != 0 {
			r.Checks = slices.DeleteFunc(slices.Clone(r.Checks), func(c base.ReadinessCheck) bool { return c.Status == "unchecked" })
		}
		diag.readinessChecks(r, false)
		diag.next("After resolving these findings, continue with", installedCLI, "setup")
	}
	diag.next("If you already run Portainer, inspect this host", installedCLI, "status")
	return applyFailed
}

// Offer goals before any Server checks, sudo or private input. Going back
// from the first answer ends the selected privileged task, if any.
var changeGoal = errors.New("choose another setup goal")

func (g *guide) firstUse(o options) error {
	host, err := discovery.LocalHostname()
	if err != nil {
		return err
	}
	for {
		var view bytes.Buffer
		p := g.p
		p.out = &view
		p.title("How do you want to manage Docker on " + host + "?")
		p.raw("")
		p.text("1. Run Portainer here. Open it over HTTPS.")
		p.text("2. Connect to Portainer elsewhere. Install only the Agent here.")
		p.raw("")
		p.title("Choose 1 or 2. Enter quits.")
		choice, err := g.readDecision(&view)
		if err != nil {
			return err
		}
		task := o
		switch strings.ToLower(choice) {
		case "":
			return quit
		case "1", "server":
			g.p.text("Checking this host for Portainer and Traefik.")
			// A privileged ReadSetup already performs the full check.
			if !g.local || os.Geteuid() != 0 || o.verbose {
				if err := g.firstHostCheck(); err != nil {
					return g.taskError(o, err)
				}
			}
		case "2", "agent":
			task.args, task.setup = []string{"join"}, false
		default:
			g.diag.warn("Choose 1 to run Portainer or 2 to connect this host.")
			continue
		}
		if err := g.perform(task); !errors.Is(err, changeGoal) {
			return err
		}
		g.p.text("Nothing saved. No services started.")
	}
}

func (g *guide) firstHostCheck() error {
	r, err := g.checkServer()
	if err != nil {
		return err
	}
	if !canSetUpServer(r) {
		return g.stopSetup(r)
	}
	if g.defaults.verbose {
		g.p.readinessSummary(r)
		g.p.readinessChecks(r, true)
	}
	return nil
}

// Always check with the current account first. Viewing findings, reading
// help and backing out of this screen never require private settings.
func (g *guide) chooseSetup() ([]string, error) {
	r, err := g.checkServer()
	if err != nil {
		return nil, err
	}
	path := g.defaults.config
	if path != "" && !safeAbsolutePath(path) {
		return nil, errors.New("Choose a clean absolute path to the private settings file.")
	}
	clear := r.Err() == nil
	// The independent filter can coexist with an existing Server, but it
	// cannot use bootstrap settings or a reserved Docker configuration.
	filter := path == "" && !slices.ContainsFunc(r.Checks, func(c base.ReadinessCheck) bool {
		return c.ID == "docker.config" && c.Status == "blocked"
	})
	canSetup := canSetUpServer(r)
	if !canSetup && !filter {
		return nil, g.stopSetup(r)
	}
	narrow := g.p.width < 44
	blocked, unchecked := g.p.readinessSummary(r)
	if g.defaults.verbose {
		g.p.readinessChecks(r, true)
	} else if !clear {
		status := "unchecked"
		if blocked > 0 {
			status = "blocked"
		}
		for _, finding := range r.Checks {
			if finding.Status == status {
				g.p.warn(finding.Resource)
				if !narrow {
					g.p.text(finding.Message)
				}
				break
			}
		}
	}
	if clear {
		g.p.text("Local checks passed.")
		g.p.text("Tailscale IPv4 " + r.Address)
	}
	g.p.text("No plan saved.")
	for {
		if canSetup {
			if unchecked > 0 {
				g.p.text("Setup repeats checks as administrator.")
			}
			if path == "" {
				g.p.text("Review settings first. Decide on services separately.")
			} else {
				g.p.text("Selected settings")
				g.p.raw(path)
			}
			if narrow {
				g.p.text("Server manages Docker")
				g.p.text("Combined uses a local Agent for Docker")
			} else {
				g.p.text("Server (s) runs Portainer and Traefik. Portainer manages Docker directly.")
				g.p.text("Combined (c) adds a local Agent for Docker access.")
			}
		} else {
			g.p.warn("Resolve the findings before Server setup.")
		}
		if filter {
			g.p.text("Filter (f) installs only the Traefik socket filter.")
		}
		answer, err := g.read("Type a role name. Enter cancels.")
		if err != nil {
			return nil, err
		}
		answer = strings.ToLower(answer)
		switch answer {
		case "":
			return nil, back
		case "f", "filter":
			if filter {
				return []string{"init", "filter"}, nil
			}
		case "s", "server", "c", "combined":
			if canSetup {
				role := "server"
				if strings.HasPrefix(answer, "c") {
					role = "combined"
				}
				if path == "" {
					return []string{"init", role, "--setup"}, nil
				}
				return []string{"init", role, "--config", path}, nil
			}
		}
		g.diag.warn("Choose a listed role or press Enter to cancel.")
	}
}
