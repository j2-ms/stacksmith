package main

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

const (
	dockerAccessAdvice    = "Check that Docker is running and its local socket is accessible."
	tailscaleAccessAdvice = "Check Tailscale access and its IPv4 address."
	serveAdvice           = "Check Tailscale Serve on this host."
	healthListenerCheck   = "ss -ltnp 'sport = :8082'"
)

func readinessAdvice(check base.ReadinessCheck) string {
	if check.Status == "unchecked" {
		switch check.ID {
		case "docker.inventory":
			return dockerAccessAdvice
		case "tailscale":
			return tailscaleAccessAdvice
		case "tailscale.serve":
			if check.Message == "Confirm Serve status on this host" {
				return serveAdvice
			}
		}
	}
	return check.Message
}

func healthPortBlocked(check base.ReadinessCheck) bool {
	return check.ID == "host.health.8082" && check.Status == "blocked" && check.Resource == "Host TCP 127.0.0.2:8082"
}

func readinessResource(check base.ReadinessCheck) string {
	if healthPortBlocked(check) {
		return strings.TrimPrefix(check.Resource, "Host ") + " for Traefik health checks"
	}
	return check.Resource
}

func (p printer) readinessSummary(r base.Readiness) (blocked, unchecked int) {
	counts := map[string]int{}
	for _, check := range r.Checks {
		counts[check.Status]++
	}
	p.title(r.Host + p.sep() + "Server readiness")
	if len(r.Checks) > 0 && counts["clear"] == len(r.Checks) {
		p.text("Local checks passed.")
	} else {
		p.counts(counts, []string{"blocked", "unchecked", "clear"})
	}
	return counts["blocked"], counts["unchecked"]
}

func (p printer) readinessChecks(r base.Readiness, verbose bool) {
	p.readinessFindings(r, !verbose, "")
	if !verbose {
		return
	}
	started := false
	for _, check := range r.Checks {
		if check.Status == "clear" {
			if !started {
				p.heading("Clear")
				started = true
			}
			p.text(check.Resource)
		}
	}
}

func (p printer) readinessFindings(r base.Readiness, compact bool, role string) {
	for _, group := range []struct{ status, title string }{
		{"blocked", "Blocked"}, {"unchecked", "Could not verify"},
	} {
		var checks []base.ReadinessCheck
		for _, check := range r.Checks {
			if check.Status == group.status {
				check.Message = readinessAdvice(check)
				checks = append(checks, check)
			}
		}
		if len(checks) == 0 {
			continue
		}
		p.heading(group.title)
		all := len(checks)
		if group.status == "unchecked" {
			checks = uncheckedPrerequisites(checks, r.Address, compact)
		}
		p.readinessGroup(checks, len(checks) < all)
		// Beside a single conflict the command is unambiguous. With
		// several ports, keep it under its own heading in the details.
		if compact && !p.guided && len(checks) == 1 && healthPortBlocked(checks[0]) {
			p.raw(healthListenerCheck)
		}
		if len(checks) < all {
			p.raw("")
			// Only the Server has a separate read-only check. Combined
			// and Agent setup also check the local Agent requirements.
			if role == "server" {
				p.text("Review local Server checks without setup")
				p.shell("stacksmith init server --check --verbose")
			} else {
				p.text("--verbose lists each unchecked resource.")
			}
		}
	}
	if !compact && !p.guided && slices.ContainsFunc(r.Checks, healthPortBlocked) {
		// A wildcard or dual-stack listener can block this bind too.
		p.heading("Find what blocks the Traefik health check")
		p.raw(healthListenerCheck)
		p.text("Look for 127.0.0.2 or a wildcard address. If the owner is unclear, ask the host administrator.")
	}
}

// Give each remedy once, in discovery order, even when two affected
// ports have an unrelated check between them.
func (p printer) readinessGroup(checks []base.ReadinessCheck, brief bool) {
	var actions []string
	resources := map[string][]string{}
	for _, check := range checks {
		if brief {
			// These instructions already name the prerequisite.
			switch check.ID {
			case "docker.inventory", "tailscale", "tailscale.serve", "docker.compose":
				p.text(explanation(check.Message))
				continue
			}
		}
		if _, seen := resources[check.Message]; !seen {
			actions = append(actions, check.Message)
		}
		resources[check.Message] = append(resources[check.Message], readinessResource(check))
	}
	for i, action := range actions {
		if i > 0 || brief {
			p.raw("")
		}
		if action == serveAdvice {
			p.text(serveAdvice)
			p.raw("tailscale serve status")
			continue
		}
		for _, resource := range resources[action] {
			p.text(resource)
		}
		if action == "" {
			continue
		}
		if len(resources[action]) > 1 && action != dockerAccessAdvice && action != tailscaleAccessAdvice {
			p.field("For each", explanation(action))
		} else {
			p.text(explanation(action))
		}
	}
}

// The caller supplies only unchecked resources, never an occupied port
// or name collision. Keep each dependent resource with its first remedy
// in the full report, and give only the remedy in the compact report.
func uncheckedPrerequisites(checks []base.ReadinessCheck, address string, compact bool) []base.ReadinessCheck {
	needDocker := slices.ContainsFunc(checks, func(c base.ReadinessCheck) bool { return c.ID == "docker.inventory" })
	needAddress := address == "" && slices.ContainsFunc(checks, func(c base.ReadinessCheck) bool { return c.ID == "tailscale" })
	out := checks[:0]
	for _, c := range checks {
		switch {
		case needDocker && (c.ID == "docker.labels" || strings.HasPrefix(c.ID, "docker.volume.") || strings.HasPrefix(c.ID, "docker.network.")):
			if compact {
				continue
			}
			if c.ID == "docker.labels" {
				c.Resource += " (container labels)"
			}
			c.Message = dockerAccessAdvice
		case needAddress && strings.HasPrefix(c.ID, "host.tailscale."):
			if compact {
				continue
			}
			c.Message = tailscaleAccessAdvice
		}
		out = append(out, c)
	}
	return out
}

func (p printer) readiness(r base.Readiness, verbose bool) {
	p.readinessSummary(r)
	if verbose {
		p.readinessChecks(r, true)
	} else {
		p.readinessFindings(r, true, "server")
	}
	if r.Err() == nil {
		if !verbose {
			p.text("The required Docker names and TCP ports 80, 443 and 8082 are available.")
		}
		p.text("Nothing reserved. No plan saved.")
		p.next("When the Portainer hostname resolves to "+r.Address+", start setup", installedCLI, "init", "server", "--setup")
		return
	}
	p.raw("")
	p.text("No plan saved. No services started.")
	if canSetUpServer(r) {
		p.next("Recheck with sudo during Server setup", installedCLI, "init", "server", "--setup")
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

func (g *guide) stopSetup(r base.Readiness, serverSelected bool) error {
	if !g.defaults.verbose && os.Geteuid() != 0 {
		r.Checks = slices.DeleteFunc(slices.Clone(r.Checks), func(c base.ReadinessCheck) bool { return c.Status == "unchecked" })
	}
	if serverSelected {
		// The operator chose the local Server. Keep that choice on retry.
		// The protected setup still rechecks the host and all private inputs.
		g.setupFindings(r, "server")
		g.retrySetup("server")
		return applyFailed
	}
	diag := g.diag
	diag.guided = false
	diag.title(r.Host + diag.sep() + "Before setup")
	diag.readinessFindings(r, !g.defaults.verbose, "server")
	retry := []string{installedCLI, "init"}
	if g.defaults.config != "" {
		retry = append(retry, "--config", g.defaults.config)
	}
	diag.next("After resolving the blockers, continue with", retry...)
	diag.next("Already running Portainer? Check this host", installedCLI, "status")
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
		return g.stopSetup(r, true)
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
		return nil, g.stopSetup(r, false)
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
				g.p.warn(readinessResource(finding))
				if !narrow {
					g.p.text(explanation(readinessAdvice(finding)))
				}
				break
			}
		}
	}
	if clear && !g.defaults.verbose {
		g.p.text("Tailscale IPv4 " + r.Address)
	}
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
				g.p.readinessFindings(r, false, "")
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
