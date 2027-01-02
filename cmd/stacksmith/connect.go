package main

import (
	"errors"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

// A bare interactive join may save missing defaults. Only the reviewed
// protected file can supply a destination. Named commands use the same
// check in control and never collect missing inputs.
func (g *guide) confirmJoin(o *options) error {
	if o.config != "" && !safeAbsolutePath(o.config) {
		return errors.New("Choose a clean absolute path to the private settings file.")
	}
	host, err := discovery.LocalHostname()
	if err != nil {
		return err
	}
	if o.config == "" && base.AgentInputsMissing() {
		g.p.text("Checking " + host + " for the Portainer Agent.")
		if o.verbose {
			g.p.text("The Agent needs Docker Engine 28 or later with storage at /var/lib/docker.")
		}
		s, err := g.setupInputs("join")
		if err != nil {
			if errors.Is(err, back) || errors.Is(err, quit) {
				g.p.text("No settings changed. No Server contacted.")
			}
			return err
		}
		return g.reviewJoin(o, s.Host, s.JoinSettings())
	}
	settings, err := base.ReadJoin(g.ctx, o.config)
	if err != nil {
		if errors.Is(err, base.ErrAgentSettings) {
			return err // localBlocker identifies the selected settings.
		}
		g.p.text("Selected Agent settings")
		if o.config != "" {
			g.p.raw(o.config)
		} else {
			g.p.raw(base.SetupFile)
		}
		return err
	}
	return g.reviewJoin(o, host, settings)
}

func (g *guide) reviewJoin(o *options, host string, settings base.JoinSettings) error {
	path := o.config
	if path == "" {
		path = base.SetupFile
	}
	if settings.Forward {
		g.p.title("Configured Server" + g.p.sep() + settings.Server)
		if o.config != "" {
			g.p.raw(o.config)
		}
		return base.ErrAgentForwarding
	}
	review := cli.Section{
		Title: "Review Agent access",
		Text:  []string{"The Agent would let this Server administer Docker on " + host + "."},
	}
	if settings.Routing {
		review.Text = append(review.Text, "Setup includes Traefik for local apps.")
	}
	review.Text = append(review.Text, "An HTTPS check without credentials can save a plan. Installation needs separate approval. No forwarding changes.")
	if o.config != "" || o.verbose {
		review.Steps = []cli.NextStep{{Title: "Selected Agent settings", Literal: path}}
	}
	yes, err := g.confirm(cli.Question{
		Review: review, Prompt: "Check " + settings.Server + "?", OnEnter: "skip Server contact",
	})
	if err != nil || !yes {
		g.p.text("No Server contacted. No Agent installed.")
		if err == nil && g.direct {
			// No plan yet. A bare join asks before contacting the Server.
			args := []string{installedCLI, "join"}
			if o.config != "" {
				args = append(args, "--config", o.config)
			}
			g.p.next("To review Agent access later", args...)
		}
		return backOr(err)
	}
	g.ctx = settings.Reviewed(g.ctx, host)
	o.args = []string{"join", settings.Server}
	return nil
}

func (p printer) bootstrapReceipt(x control.Receipt, o options) {
	if x.Status != "applied" {
		p.warn("Installation unconfirmed. Check this host and its operation journal before taking another step.")
		return
	}
	next := x.Bootstrap
	// Machine receipts omit local follow-up details. An empty value cannot
	// tell us the access mode, the address or whether forwarding was added.
	switch {
	case x.Action == "init" && x.Target == "filter":
		p.title(x.Host + p.sep() + "The Docker filter is ready.")
		p.text("Existing containers keep their original mounts.")
		p.text("Before switching Traefik, review the handoff. Replace direct Docker socket access with this filter socket")
		p.raw("/run/stacksmith/docker.sock")
		if o.host == "" {
			p.raw(bootstrapGuide + "filter-only-and-partial-failures")
		}
	case x.Action == "init" && (x.Target == "server" || x.Target == "combined"):
		p.title(x.Host + p.sep() + "Portainer answered over HTTPS")
		switch {
		case next.LoginURL == "":
			p.text("Use the HTTPS address and access method in the approved Server plan. Check any required private forward and your access policy first.")
		case next.Loopback:
			p.text("For remote sign-in, verify the restricted TCP forward to " + base.AdminListener + " first.")
		case len(next.Browsers) > 0 && len(next.Browsers) <= 3:
			p.text("Open on " + strings.Join(next.Browsers, " or "))
		default:
			p.text("Open on an allowed administrator device")
		}
		if next.LoginURL != "" {
			p.raw(next.LoginURL)
		}
		if next.PasswordEntered {
			p.text("Sign in as admin with your temporary password.")
		} else {
			p.text("Sign in as admin. Read the temporary password privately as root on " + x.Host)
			p.raw("/etc/stacksmith/core/admin-password")
		}
		if x.Target == "server" {
			p.environmentWizard()
		}
		p.text("Change the password under My account. Sign in again.")
		p.text("Keep the old password file mounted.")
		if x.Target == "server" {
			p.heading("On Home, open local.")
		}
	case x.Action == "join":
		p.title("Agent installed on " + x.Host)
		switch {
		case next.AgentAddress == "":
			p.text("Check forwarding on " + x.Host + " against the approved plan. Verify that only the reviewed Server can reach the Agent before registration.")
		case next.Forwarded:
			p.text("Tailscale forwarding passed its local check. Verify that only the reviewed Server can connect.")
		default:
			p.text("127.0.0.1:9001 only. No forwarding added.")
			p.text("Set up and verify a private route for this Server only")
			p.raw(bootstrapGuide + "register-the-agent")
		}
	}
	if x.Target == "combined" && next.AgentAddress != "" && !o.verbose {
		p.heading("Check Home for the local Agent first.")
		p.text("Add it only once. Skip deployment commands.")
		p.text("Name it " + x.Host + ". Use this Environment URL")
		p.raw(next.AgentAddress)
		p.text("Connect, then open " + x.Host + " on Home.")
	} else if x.Action == "join" || x.Target == "combined" {
		if x.Action == "join" {
			p.heading("Sign in to " + x.Target)
		} else {
			p.heading("Connect the Agent")
		}
		p.text("Check Home first. If an expected environment is missing, stop and check with its owner.")
		p.text("For a new environment, choose Add Environments > Docker Standalone > Start Wizard > More options > Agent.")
		p.text("Skip deployment commands. Name it " + x.Host + ".")
		switch {
		case next.AgentAddress != "":
			p.text("Environment URL")
			p.raw(next.AgentAddress)
		case x.Action == "join":
			p.text("Use the private Tailscale IPv4 address of " + x.Host + " on port 9001.")
		default:
			p.text("Use the local Agent address in the approved plan.")
		}
		p.text("Connect, then Close. Open " + x.Host + " on Home.")
		p.text("Local checks cannot confirm registration.")
	}
	if x.Action == "join" || x.Target == "server" || x.Target == "combined" {
		p.verifyDockerHost(x.Host)
	}
	if o.host != "" {
		if safeInventoryPath(o.inventory) {
			p.next("Check health and access on "+o.host+" over a new SSH connection", o.command("doctor")...)
		}
		return
	}
	if x.Action == "init" && x.Target != "filter" {
		if x.Target == "server" || o.verbose {
			p.heading("Test allowed, denied and revoked devices")
			p.raw(accessGuide)
		} else {
			p.raw("")
			p.text("Test allowed, denied and revoked access.")
		}
	}
	if x.Target == "filter" || o.verbose {
		p.next("Check local health", o.command("doctor")...)
	}
}

const bootstrapGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/bootstrap.md#"
const accessGuide = bootstrapGuide + "check-access-from-another-device"

func (p printer) verifyDockerHost(host string) {
	p.text("Host > Details > Hostname must be " + host + ".")
	p.text("Check Containers for the expected workloads.")
	p.raw("")
	p.warn("If the environment is missing or the hostname differs, stop before deploying.")
}

func (p printer) environmentWizard() {
	p.text("Environment Wizard? Wait for Docker to connect, then choose Get Started.")
}
