package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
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
			p.text(check.Message)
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
		p.text("No resources reserved. Use " + r.Address + " for management DNS.")
	} else {
		p.text("Preserve existing resources. Resolve the findings before setup.")
	}
	p.text("No plan saved. No services started.")
	if clear {
		p.next("Once DNS resolves here, review missing inputs", installedCLI, "init", "server", "--setup")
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
	diag.readiness(r, g.defaults.verbose)
	diag.next("If you already run Portainer, inspect this host", installedCLI, "status")
	return applyFailed
}

// Several unchecked ports or reserved names can have the same cause.
// Keep the first prompt short. Verbose output lists each individual check.
func uncheckedResources(r base.Readiness) string {
	var names []string
	for _, c := range r.Checks {
		if c.Status != "unchecked" {
			continue
		}
		name := c.Resource
		group, _, _ := strings.Cut(c.ID, ".")
		switch group {
		case "docker":
			name = "Docker resources"
		case "host":
			name = "host ports"
		case "core", "status", "config":
			name = "reserved paths"
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// A first host has a known goal. Use init to choose other roles.
// Never ask for private settings or sudo to explain an existing conflict.
func (g *guide) firstHostCheck() error {
	g.p.title("Set up Portainer with HTTPS")
	g.p.text("Portainer will manage Docker on this host. Traefik will serve HTTPS over Tailscale.")
	r, err := g.checkServer()
	if err != nil {
		return err
	}
	if !canSetUpServer(r) {
		return g.stopSetup(r)
	}
	_, unchecked := g.p.readinessSummary(r)
	if g.defaults.verbose {
		g.p.readinessChecks(r, true)
	} else if unchecked > 0 {
		g.p.text("Unchecked" + g.p.sep() + uncheckedResources(r))
	}
	if unchecked > 0 {
		g.p.text("Setup will recheck with administrator access before asking for settings.")
	}
	if r.Address != "" {
		g.p.text("Point your Portainer hostname to this Tailscale address")
		g.p.raw(r.Address)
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
		g.p.text("Management DNS " + r.Address)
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
