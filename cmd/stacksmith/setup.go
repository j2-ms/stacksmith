package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

var errHiddenUnavailable = errors.New("cannot confirm hidden terminal input. Use a private Linux terminal")
var errTerminalRestore = errors.New("Could not restore terminal settings. Reconnect before typing again.")

func (g *guide) setupBlocked(err error, role string) bool {
	failure, ok := errors.AsType[*base.ReadinessError](err)
	if !ok {
		return false
	}
	g.setupFindings(failure.Report, role)
	g.retrySetup(role)
	return true
}

func (g *guide) setupFindings(r base.Readiness, role string) {
	diag := g.diag
	diag.guided = false // The next command belongs at the shell, even after a role menu.
	title := "Setup stopped"
	if r.Host != "" {
		title = r.Host + diag.sep() + title
	}
	diag.title(title)
	diag.readinessFindings(r, !g.defaults.verbose, role)
	diag.raw("")
	diag.text("No settings changed. No services started.")
	if slices.ContainsFunc(r.Checks, func(c base.ReadinessCheck) bool {
		return c.Status == "blocked" && (strings.HasPrefix(c.ID, "docker.") || c.ID == "status" || c.ID == "core")
	}) {
		diag.text("Check for an existing installation")
		diag.shell("stacksmith status")
	}
}

func (g *guide) retrySetup(role string) {
	g.diag.text("After resolving this, continue with")
	switch role {
	case "join":
		g.diag.shell("stacksmith join")
	case "combined":
		g.diag.shell("stacksmith init combined --setup")
	default:
		g.diag.shell("stacksmith init server --setup")
	}
}

func (g *guide) setupInputs(role string) (*base.Setup, error) {
	// Build checks the host again after reviewing settings. Report the
	// individual probes there, and any blocking finding here immediately.
	ctx := progress.StepsOnly(g.ctx)
	done := progress.Wait(ctx, "Checking this host before setup")
	s, err := base.ReadSetup(ctx, role)
	done()
	if err != nil {
		if g.ctx.Err() != nil {
			return nil, g.ctx.Err()
		}
		if g.setupBlocked(err, role) {
			return nil, applyFailed
		}
		g.diag.warn(explanation(err.Error()))
		if errors.Is(err, base.ErrAgentForwarding) {
			g.diag.raw(bootstrapGuide + "join-an-agent")
			return nil, applyFailed
		}
		g.retrySetup(role)
		return nil, applyFailed
	}
	if s.HasConfig() && s.HasToken() && !s.NeedsDevices() {
		g.p.text("Reusing the private settings for " + s.Config.Server + ".")
		if g.defaults.verbose {
			g.p.setupFiles(s)
		}
	} else if err := g.collectInputs(s, role); err != nil {
		// The caller distinguishes deferring a partial setup from a
		// refused correction. Only success may use the reviewed values.
		return s, err
	}
	g.ctx = s.Reviewed(g.ctx)
	return s, nil
}

func (g *guide) collectInputs(s *base.Setup, role string) error {
	agent := role == "join"
	var fields []string
	if s.NeedsDevices() {
		g.diag.warn(base.ErrDevicesChanged.Error())
		g.p.title("Saved access for " + s.Config.Server)
		previous := s.Config.AccessHost
		if previous != "" && previous != s.Address {
			g.p.text("Server address changed from " + previous + " to " + s.Address + ".")
		}
		g.p.setupLines(s.Config.AccessSummary(previous))
		fields = append(fields, "access")
	} else if s.HasConfig() {
		g.p.text("Keeping the saved settings for " + s.Config.Server + ".")
		if agent && s.Config.Routing {
			g.p.text("These settings include Traefik for local apps.")
		}
	} else if agent {
		fields = append(fields, "server")
	} else {
		fields = append(fields, "hostname", "email", "access")
	}
	if s.HasToken() {
		if agent {
			g.p.text("Keeping the saved Agent secret.")
		} else {
			g.p.text("Keeping the saved Cloudflare token.")
		}
	} else if agent {
		fields = append(fields, "secret")
	} else {
		fields = append(fields, "token")
	}
	g.p.text("b goes back. q quits.")
	var err error
	localAnswered := s.HasConfig() && s.Config.AccessHost == s.Address
	// On first entry, ask in order. From the review, edit just one answer.
	for i, editing := 0, false; ; {
		if i < len(fields) {
			err = g.setupField(s, fields[i])
			if err == nil && fields[i] == "access" && s.Config.AdminAccess == base.Loopback {
				localAnswered = false
			}
			if err == nil && fields[i] == "access" && s.Config.AdminAccess != base.Loopback && !localAnswered {
				err = g.backupAccess(s)
				if errors.Is(err, back) {
					continue
				}
				localAnswered = err == nil
			}
			switch {
			case errors.Is(err, back) && editing:
				i = len(fields)
			case errors.Is(err, back) && i > 0:
				i--
			case errors.Is(err, back):
				return changeGoal
			case err != nil:
				return err
			case editing:
				i = len(fields)
			default:
				i++
			}
			continue
		}
		choice, err := g.settingsChoice(s, agent, fields)
		if errors.Is(err, back) {
			i, editing = len(fields)-1, true
			continue
		}
		if err != nil {
			return err
		}
		if choice == "" || choice == "n" || choice == "no" {
			return back
		}
		if choice == "y" || choice == "yes" {
			err := g.saveInputs(s, role)
			if field := slices.Index(fields, "access"); field >= 0 && errors.Is(err, base.ErrDevicesChanged) {
				g.diag.warn(err.Error())
				i, editing = field, true
				continue
			}
			return err
		}
		if choice == "backups" {
			if err := g.backupAccess(s); err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		if choice == "peers" {
			if err := g.setupField(s, choice); err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		i, editing = slices.Index(fields, choice), true
	}
}

// Show the settings after each edit. A typo changes nothing, and details
// asks only for file paths and permissions. Every answer needs fresh input.
func (g *guide) settingsChoice(s *base.Setup, agent bool, fields []string) (string, error) {
	var view bytes.Buffer
	p := g.p
	p.out = &view
	if agent {
		p.heading(s.Host + p.sep() + "Agent settings")
		p.field("Portainer Server", s.Config.Server)
		p.text("Saving keeps the secret local. No Server contacted.")
	} else {
		p.reviewServer(s)
	}
	if g.defaults.verbose {
		p.setupFiles(s)
	}
	edits := fields
	if slices.Contains(fields, "access") && s.Config.AdminAccess != base.Loopback {
		edits = append(slices.Clone(fields), "backups")
	}
	p.raw("")
	p.text("To edit, type " + strings.Join(edits, ", ") + ".")
	if !g.defaults.verbose {
		p.text("Type details for file paths and permissions.")
	}
	for {
		if view.Len() > 0 {
			p.raw("")
			p.text("Saving starts no services. Enter cancels.")
		}
		if s.NeedsDevices() {
			p.title("Replace the saved device list on " + s.Host + " and save missing settings? [y/N]")
		} else {
			p.title("Save private settings on " + s.Host + "? [y/N]")
		}
		choice, err := g.readDecision(&view)
		if err != nil {
			return "", err
		}
		choice = strings.ToLower(choice)
		switch choice {
		case "", "n", "no", "y", "yes":
			return choice, nil
		case "details":
			p.setupFiles(s)
			continue
		}
		if slices.Contains(edits, choice) || choice == "peers" && !agent && !s.HasConfig() {
			return choice, nil
		}
		g.diag.warn("Type y, a listed field name, details or Enter to cancel.")
	}
}

func (g *guide) saveInputs(s *base.Setup, role string) error {
	hadDir, hadConfig, hadToken := s.HasDirectory(), s.HasConfig(), s.HasToken()
	replacingDevices := s.NeedsDevices()
	if err := s.Save(g.ctx); err != nil {
		if errors.Is(err, base.ErrDevicesChanged) {
			return err
		}
		if g.setupBlocked(err, role) {
			return applyFailed
		}
		g.diag.warn("Could not confirm the save. No services started.")
		if replacingDevices && !s.NeedsDevices() {
			g.diag.text("The revised device list was saved.")
		}
		switch {
		case !hadToken && s.HasToken():
			g.diag.text("The private credential was saved.")
		case !hadConfig && s.HasConfig():
			g.diag.text("The settings file was saved.")
		case !hadDir && s.HasDirectory():
			g.diag.text("The private directory was created.")
		}
		g.diag.text("Keep completed files. Check the private settings before continuing.")
		return err
	}
	g.p.text("Private settings saved. Services have not started.")
	return nil
}

func (g *guide) setupField(s *base.Setup, field string) error {
	cfg := &s.Config
	switch field {
	case "server":
		g.p.text("Use the Server's full lowercase DNS name. Omit https:// and the port. You'll decide when to contact it.")
		name, err := g.ask(question{"Portainer hostname", cfg.Server, func(v string) error { return s.CheckName(g.ctx, v) }})
		if err == nil {
			cfg.Server = name
		}
		return err
	case "hostname":
		g.p.text("Use an A record or CNAME that resolves to " + s.Address + ". Choose DNS only in Cloudflare.")
		initial := cfg.Server
		for {
			label := "Portainer hostname"
			if initial != "" {
				label += " [Enter for " + initial + "]"
			}
			name, err := g.read(label)
			if err != nil {
				return err
			}
			if name == "" {
				name = initial
			}
			if err := s.CheckName(g.ctx, name); err != nil {
				if g.ctx.Err() != nil {
					return g.ctx.Err()
				}
				if base.ValidServer(name) {
					initial = name
					if errors.Is(err, base.ErrDNSTimeout) {
						g.diag.warn(err.Error())
					} else {
						g.diag.warn("Check DNS. " + name + " must resolve to " + s.Address + " only.")
					}
					g.diag.text("Correct the name or press Enter to retry.")
				} else {
					g.diag.warn(err.Error())
				}
				continue
			}
			cfg.Server = name
			return nil
		}
	case "email":
		email, err := g.ask(question{"Certificate contact email", cfg.Email, func(v string) error {
			if !base.ValidEmail(v) {
				return errors.New("Use an email address at your real domain.")
			}
			return nil
		}})
		if err == nil {
			cfg.Email = email
		}
		return err
	case "access":
		return g.browserAccess(s, discovery.BrowserDevices(g.ctx, s.Address))
	case "peers":
		g.p.text("Each joining Agent needs GET /api/status. This grants no sign-in access. Enter Tailscale IPv4 addresses separated by commas, or none.")
		initial := strings.Join(cfg.AgentIPs, ", ")
		if initial == "" {
			initial = "none"
		}
		_, err := g.ask(question{"Status-only peers", initial, func(v string) error { return setStatusPeers(s, v) }})
		return err
	case "token", "secret":
		label := "Cloudflare token"
		if field == "secret" {
			g.p.text("Ask for status access only. Verify that " + cfg.Server + " allows GET /api/status over HTTPS from " + s.Address + ".")
			g.p.text("Check the private route now. Only this Server should reach the Agent on TCP 9001.")
			g.p.text("Get AGENT_SECRET privately from that Server's administrator.")
			label = "Shared Agent secret"
		} else {
			g.p.text("Limit the Cloudflare token to your zone with Zone Read and DNS Edit.")
		}
		for {
			value, err := g.hiddenInput(label + " or protected file path")
			if errors.Is(err, errTerminalRestore) {
				g.diag.warn(errTerminalRestore.Error())
				return applyFailed
			}
			if errors.Is(err, errHiddenUnavailable) {
				g.diag.warn(explanation(err.Error()))
				g.diag.text("An administrator can save the credential in this root-owned file with mode 0600 before you retry")
				g.diag.raw(s.CredentialPath())
				return applyFailed
			}
			value, err = navigation(strings.TrimSpace(value), err)
			if err != nil {
				return err
			}
			if err = s.SetToken(value); err == nil {
				return nil
			}
			g.diag.warn(err.Error())
		}
	}
	return errors.New("unknown setup field")
}

func setStatusPeers(s *base.Setup, value string) error {
	cfg := s.Config
	cfg.AgentIPs = nil
	if value != "none" {
		for _, ip := range strings.Split(value, ",") {
			ip = strings.TrimSpace(ip)
			if ip == s.Address {
				return errors.New("This host already has status access.")
			}
			cfg.AgentIPs = append(cfg.AgentIPs, ip)
		}
	}
	if err := cfg.CheckAccess(); err != nil {
		return err
	}
	s.Config = cfg
	return nil
}

func (p printer) reviewServer(s *base.Setup) {
	p.heading(s.Host + p.sep() + "Server settings")
	p.field("Certificate contact", s.Config.Email)
	p.setupLines(s.Config.AccessSummary(s.Address))
	p.text("Cloudflare token permissions are unchecked.")
	if !s.HasConfig() {
		p.text("Type peers for Agents that need only status.")
	}
}

func (p printer) setupFiles(s *base.Setup) {
	for _, file := range []struct {
		path, mode string
		keep       bool
	}{{base.SetupDir, "0700", s.HasDirectory()}, {base.SetupFile, "0600", s.HasConfig()}, {s.CredentialPath(), "0600", s.HasToken()}} {
		action := "Create"
		if file.keep {
			action = "Keep"
		}
		if file.path == base.SetupFile && s.NeedsDevices() {
			action = "Revise devices"
		}
		p.text(action + " (root, " + file.mode + ")")
		p.raw(file.path)
	}
	if s.Config.Routing {
		p.text("Keep the Cloudflare token for local routing (root, 0600)")
		p.raw(base.TokenFile)
	}
}
