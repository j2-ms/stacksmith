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

func (p printer) readiness(r base.Readiness, verbose bool) {
	p.readinessSummary(r)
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

// Always check with the current account first. Viewing findings, reading
// help and backing out of this screen never require private settings.
func (g *guide) chooseSetup() ([]string, error) {
	result, _, err := g.run(g.ctx, options{args: []string{"init", "server"}, check: true})
	if err != nil {
		return nil, err
	}
	r, ok := result.(base.Readiness)
	if !ok || len(r.Checks) == 0 {
		return nil, errors.New("Could not check this host. Review local access before setup.")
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
	narrow := g.p.width < 44
	for {
		blocked, unchecked := g.p.readinessSummary(r)
		if clear {
			g.p.text("Local checks passed.")
			g.p.text("Management DNS " + r.Address)
		} else {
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
		g.p.text("No plan saved.")
		canSetup := clear || blocked == 0 && unchecked > 0 && os.Geteuid() != 0
		if canSetup {
			if unchecked > 0 {
				g.p.text("Setup repeats checks as administrator.")
			}
			if path == "" {
				g.p.text("Save settings first. Decide on services separately.")
			} else {
				g.p.text("Selected settings")
				g.p.raw(path)
			}
			if narrow {
				g.p.text("s  Server manages Docker")
				g.p.text("c  Combined. Agent manages Docker for Server")
			} else {
				g.p.text("s  Server and Traefik. Server manages Docker directly.")
				g.p.text("c  Combined. Server and Traefik with a local Agent for Docker access.")
			}
		} else {
			g.p.warn("Resolve the findings before Server setup.")
		}
		if filter {
			g.p.text("f  Filter only for Traefik")
		}
		g.p.text("d  Checks   h  Help")
		answer, err := g.read("Enter back. q quits.")
		if err != nil {
			return nil, err
		}
		answer = strings.ToLower(answer)
		switch answer {
		case "":
			return nil, back
		case "h":
			if err = g.readHelp([]string{"init"}); err != nil {
				return nil, err
			}
			continue
		case "d", "check":
			if err = g.display(func(p printer) { p.readiness(r, true) }, true); err != nil {
				return nil, err
			}
			continue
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
		g.diag.warn("Choose a listed option or press Enter to go back.")
	}
}
