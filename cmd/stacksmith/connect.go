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
		g.p.text("Checking this host for the Agent. No Server contact yet.")
		g.p.text("The Agent needs Docker Engine 28 or later with storage at /var/lib/docker.")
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
		Title:  "Connect " + host + " to Portainer",
		Fields: []cli.Field{{Label: "Server", Value: settings.Server}},
		Text:   []string{"An installed Agent would let this Server administer Docker on " + host + "."},
	}
	if settings.Routing {
		review.Text = append(review.Text, "The installation also includes Traefik for local apps.")
	}
	review.Text = append(review.Text, "This checks HTTPS without credentials. You decide separately whether to install. No forwarding will be enabled.")
	if o.config != "" || o.verbose {
		review.Steps = []cli.NextStep{{Title: "Selected Agent settings", Literal: path}}
	}
	yes, err := g.confirm(cli.Question{
		Review: review, Prompt: "Check " + settings.Server + "?", OnEnter: "go back without contacting the Server",
	})
	if err != nil || !yes {
		g.p.text("No Server contacted. No Agent installed.")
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
		p.text("Existing containers still use their original mounts.")
		p.text("Before switching Traefik, review the separate handoff and remove raw Docker socket access. Use the filter socket")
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
			p.text("Login is local to " + base.AdminListener + ". For remote sign-in, verify your restricted TCP forward first.")
		case len(next.Browsers) > 0 && len(next.Browsers) <= 3:
			p.text("Open on " + strings.Join(next.Browsers, " or "))
		default:
			p.text("Open on an allowed administrator device")
		}
		if next.LoginURL != "" {
			p.raw(next.LoginURL)
		}
		if next.PasswordEntered {
			p.text("In your browser, sign in as admin with your temporary password.")
		} else {
			p.text("In your browser, sign in as admin. Read the initial password privately with administrator access on " + x.Host)
			p.raw("/etc/stacksmith/core/admin-password")
		}
		if x.Target == "server" {
			p.environmentWizard()
		}
		p.text("Change the password under My account. Sign in again.")
		p.text("Keep the old password file mounted.")
		if x.Target == "server" {
			p.text("On Home, open local.")
		}
	case x.Action == "join":
		p.title("Agent installed on " + x.Host)
		switch {
		case next.AgentAddress == "":
			p.text("Check forwarding on " + x.Host + " against the approved plan. Verify that only the reviewed Server can reach the Agent before registration.")
		case next.Forwarded:
			p.text("Tailscale forwarding was checked locally. Verify that only the reviewed Server can connect.")
		default:
			p.text("127.0.0.1:9001 only. No forwarding added.")
			p.text("Allow only the reviewed Server to connect.")
			p.raw(bootstrapGuide + "register-the-agent")
		}
	}
	if x.Action == "join" || x.Target == "combined" {
		p.raw("")
		if x.Action == "join" {
			p.title("Sign in to " + x.Target + ".")
		} else {
			p.title("Connect the Agent")
		}
		p.text("Check Home first. If an expected environment is missing, stop and check with its owner.")
		p.text("New? Add Environments > Docker Standalone > Start Wizard > More options > Agent.")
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
	if x.Target == "filter" {
		p.next("Check local health", o.command("doctor")...)
	} else {
		p.command(o.command("doctor")...)
	}
	if x.Action == "init" && x.Target != "filter" {
		p.text("Test allowed, denied and revoked devices")
		p.raw(accessGuide)
	}
}

const bootstrapGuide = "https://github.com/j2-ms/stacksmith/blob/main/docs/bootstrap.md#"
const accessGuide = bootstrapGuide + "check-access-from-another-device"

func (p printer) verifyDockerHost(host string) {
	p.text("Host > Details > Hostname must match " + host + ".")
	p.text("Check Containers for the expected workloads.")
	p.raw("")
	p.warn("If the environment is missing or the hostname differs, stop before deploying.")
}

func (p printer) environmentWizard() {
	p.text("If Portainer shows the Environment Wizard, wait for Docker to connect and choose Get Started. If you're on Home, skip this step.")
}
