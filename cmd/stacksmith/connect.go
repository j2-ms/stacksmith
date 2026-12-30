package main

import (
	"bytes"
	"errors"
	"strings"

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
		s, err := g.setupInputs("join")
		if err != nil {
			if errors.Is(err, back) || errors.Is(err, quit) {
				g.p.text("No settings saved. No Server contacted.")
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
		return errors.New("The selected settings request Tailscale forwarding. No Server contacted. Review your policy and use a named join preview if forwarding is intended. Otherwise remove forwardAgent from the settings.")
	}
	for {
		var review bytes.Buffer
		p := g.p
		p.out = &review
		p.title(host + p.sep() + "Connect to Portainer")
		if o.config != "" || o.verbose {
			p.text("Selected Agent settings")
			p.raw(path)
		}
		p.text("An installed Agent would let this Server administer Docker on " + host + ".")
		if settings.Routing {
			p.text("The installation also includes Traefik for local apps.")
		}
		p.text("This checks HTTPS without credentials. You decide separately whether to install. No forwarding will be enabled.")
		p.raw("")
		p.title("Check " + settings.Server + "? [y/N]")
		s, err := g.readDecision(&review)
		if err != nil {
			g.p.text("No Server contacted. No Agent installed.")
			return err
		}
		switch strings.ToLower(s) {
		case "y", "yes":
			g.ctx = settings.Reviewed(g.ctx, host)
			o.args = []string{"join", settings.Server}
			return nil
		case "", "n", "no":
			g.p.text("No Server contacted. No Agent installed.")
			return back
		}
		g.diag.warn("Type y to check the Server or press Enter to go back.")
	}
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
		p.text("The Docker filter is ready. Existing containers still use their original mounts.")
		p.text("Before switching Traefik, review the separate handoff and remove raw Docker socket access. Use the filter socket")
		p.raw("/run/stacksmith/docker.sock")
	case x.Action == "init" && (x.Target == "server" || x.Target == "combined"):
		p.title("Sign in to Portainer")
		switch {
		case next.LoginURL == "":
			p.text("Use the HTTPS address and access method in the approved Server plan. Check any required private forward and your access policy first.")
		case next.Loopback:
			p.text("Login is local to " + base.AdminListener + ". For remote sign-in, verify your restricted TCP forward first. Stacksmith did not check your access policy.")
		default:
			p.text("Use an administrator device from the reviewed access list.")
		}
		if next.LoginURL != "" {
			p.raw(next.LoginURL)
		}
		p.text("Sign in as admin. Read the initial password privately with administrator access on " + x.Host)
		p.raw("/etc/stacksmith/core/admin-password")
		p.text("Change the password at first login. Keep the private file for restarts. Test allowed, denied and revoked access independently.")
		if x.Target == "server" {
			p.text("Check that the local environment lists the intended Docker host.")
		}
	case x.Action == "join":
		p.title("Agent installed on " + x.Host)
		switch {
		case next.AgentAddress == "":
			p.text("Check forwarding on " + x.Host + " against the approved plan. Verify that only the reviewed Server can reach the Agent before registration.")
		case next.Forwarded:
			p.text("Tailscale forwarding was checked locally. Verify that only the reviewed Server can connect.")
		default:
			p.text("The Agent listens on 127.0.0.1:9001. No forwarding added. Arrange a private connection restricted to the reviewed Server before registration.")
		}
	}
	if x.Action == "join" || x.Target == "combined" {
		switch {
		case next.AgentAddress != "":
			p.text("In Portainer, add a Docker Standalone Agent environment at")
			p.raw(next.AgentAddress)
		case x.Action == "join":
			p.text("In Portainer, add a Docker Standalone Agent environment using the private Tailscale IPv4 address of " + x.Host + " on port 9001.")
		default:
			p.text("In Portainer, add a Docker Standalone Agent environment using the local Agent address in the approved plan.")
		}
		p.text("Local checks cannot confirm registration. Sign in and verify that the environment connects and lists the expected containers on " + x.Host + ".")
	}
	if o.host != "" {
		if safeInventoryPath(o.inventory) {
			p.next("Check health and access on "+o.host+" over a new SSH connection", o.command("doctor")...)
		}
		return
	}
	p.next("Check local health and access", o.command("doctor")...)
}
