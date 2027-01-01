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
	if len(r.Checks) > 0 && counts["clear"] == len(r.Checks) {
		p.text("Local checks passed.")
	} else {
		p.text(fmt.Sprintf("%d blocked, %d unchecked, %d clear", counts["blocked"], counts["unchecked"], counts["clear"]))
	}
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
			switch status {
			case "blocked":
				p.heading("Blocked" + p.sep() + check.Resource)
			case "unchecked":
				p.heading("Unchecked" + p.sep() + check.Resource)
			case "clear":
				p.field("Clear", check.Resource)
				continue
			}
			p.text(explanation(check.Message))
		}
	}
}

func (p printer) readiness(r base.Readiness, verbose bool) {
	p.readinessSummary(r)
	p.readinessChecks(r, verbose)
	if r.Err() == nil {
		if !verbose {
			p.text("The required Docker names and TCP ports 80, 443 and 8082 are available.")
		}
		p.text("Nothing reserved. No plan saved.")
		p.next("Once the Portainer hostname resolves to "+r.Address+", choose to run Portainer here", installedCLI, "setup")
		return
	}
	p.raw("")
	p.text("No plan saved. No services started.")
	if canSetUpServer(r) {
		p.next("Choose to run Portainer here to recheck with sudo before entering private settings", installedCLI, "setup")
	} else {
		p.text("Preserve existing resources. Resolve these issues before setup.")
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
	}
	retry := []string{installedCLI, "setup"}
	if slices.Equal(g.defaults.args, []string{"init"}) {
		retry[1] = "init"
		if g.defaults.config != "" {
			retry = append(retry, "--config", g.defaults.config)
		}
	}
	diag.next("After resolving these issues, continue with", retry...)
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
		agent, err := g.chooseAgent(host)
		if err != nil {
			return err
		}
		task := o
		if agent {
			task.args, task.setup = []string{"join"}, false
		} else {
			g.p.text("Checking this host for Portainer and Traefik.")
			// A privileged ReadSetup already performs the full check.
			if !g.local || os.Geteuid() != 0 || o.verbose {
				if err := g.firstHostCheck(); err != nil {
					return g.taskError(o, err)
				}
			}
		}
		if err := g.perform(task); !errors.Is(err, changeGoal) {
			return err
		}
		g.p.text("Nothing saved. No services started.")
	}
}

func (g *guide) chooseAgent(host string) (bool, error) {
	var view bytes.Buffer
	p := g.p
	p.out = &view
	p.title("How do you want to manage Docker on " + host + "?")
	p.raw("")
	p.text("1. Run Portainer here. Open it over HTTPS.")
	p.text("2. Connect to Portainer elsewhere. Install only the Agent here.")
	p.heading("Choose 1 or 2. Enter quits.")
	for {
		choice, err := g.readDecision(&view)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(choice) {
		case "":
			return false, quit
		case "1", "server":
			return false, nil
		case "2", "agent":
			return true, nil
		}
		p.title("Choose 1 to run Portainer or 2 to connect this host. Enter quits.")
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
	path := g.defaults.config
	if path != "" && !safeAbsolutePath(path) {
		return nil, errors.New("Choose a clean absolute path to the private settings file.")
	}
	r, err := g.checkServer()
	if err != nil {
		return nil, err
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
	if clear && !g.defaults.verbose {
		g.p.text("Tailscale IPv4 " + r.Address)
	}
	g.p.text("No plan saved.")
	if canSetup {
		if unchecked > 0 {
			g.p.text("Setup uses sudo.")
		}
		if path != "" {
			g.p.text("Selected settings")
			g.p.raw(path)
		}
	} else {
		g.p.warn("Resolve the findings before Server setup.")
	}
	details := !g.defaults.verbose && (blocked+unchecked > 1 || narrow && !clear)
	showRoles := func() {
		g.p.raw("")
		if canSetup {
			if narrow {
				g.p.text("Server (s) gives Portainer direct Docker access.")
				g.p.text("Combined (c) uses a local Agent for Docker access.")
			} else {
				g.p.text("Server (s) runs Portainer and Traefik. Portainer manages Docker directly.")
				g.p.text("Combined (c) adds a local Agent for Docker access.")
			}
		}
		if filter {
			g.p.text("Filter (f) installs only the Traefik socket filter.")
		}
		if details {
			g.p.text("Type details for all findings.")
		}
		g.p.raw("")
	}
	showRoles()
	for {
		answer, err := g.read("Role name or letter. Enter cancels.")
		if err != nil {
			return nil, err
		}
		answer = strings.ToLower(answer)
		switch answer {
		case "":
			return nil, back
		case "details":
			if details {
				g.p.readinessChecks(r, false)
				details = false
				showRoles()
				continue
			}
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
