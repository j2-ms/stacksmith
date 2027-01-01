package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

var errHiddenUnavailable = errors.New("cannot confirm hidden terminal input. Use a private Linux terminal")

func (g *guide) setupInputs(role string) (*base.Setup, error) {
	s, err := base.ReadSetup(g.ctx, role)
	if err != nil {
		if g.ctx.Err() != nil {
			return nil, g.ctx.Err()
		}
		g.diag.warn(explanation(err.Error()))
		if errors.Is(err, base.ErrAgentForwarding) {
			g.diag.raw(bootstrapGuide + "join-an-agent")
			return nil, applyFailed
		}
		g.diag.text("After resolving this, continue with")
		switch role {
		case "join":
			g.diag.shell("stacksmith join")
		case "combined":
			g.diag.shell("stacksmith init combined --setup")
		default:
			g.diag.shell("stacksmith setup")
		}
		return nil, applyFailed
	}
	if s.HasConfig() && s.HasToken() && !s.NeedsDevices() {
		g.p.text("Both private inputs are present. Keeping them. Services have not started.")
	} else if err := g.collectInputs(s, role == "join"); err != nil {
		// The caller distinguishes deferring a partial setup from a
		// refused correction. Only success may use the reviewed values.
		return s, err
	}
	g.ctx = s.Reviewed(g.ctx)
	return s, nil
}

func (g *guide) collectInputs(s *base.Setup, agent bool) error {
	g.p.text("b goes back. q quits.")
	var fields []string
	if s.NeedsDevices() {
		g.diag.warn(base.ErrDevicesChanged.Error())
		g.p.text("Previously saved for " + s.Config.Server)
		previous := s.Config.AccessHost
		if previous != "" && previous != s.Address {
			g.p.text("Server address changed from " + previous + " to " + s.Address + ".")
		}
		g.p.setupLines(s.Config.AccessSummary(previous))
		fields = append(fields, "access")
	} else if s.HasConfig() {
		g.p.text("Keeping the saved settings for " + s.Config.Server + ".")
	} else if agent {
		fields = append(fields, "server")
	} else {
		fields = append(fields, "hostname", "email", "access")
	}
	if s.HasToken() {
		g.p.text("Keeping the existing private credential.")
	} else if agent {
		fields = append(fields, "secret")
	} else {
		fields = append(fields, "token")
	}
	var err error
	localAnswered := s.HasConfig() && s.Config.AccessHost == s.Address
	details := g.defaults.verbose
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
		var view bytes.Buffer
		p := g.p
		p.out = &view
		if agent {
			p.title(s.Host + p.sep() + "Agent settings")
			p.text("Portainer Server " + s.Config.Server)
			p.text("Shared secret hidden. No Server contacted.")
		} else {
			p.reviewServer(s)
		}
		if details {
			p.setupFiles(s)
		}
		edits := fields
		if slices.Contains(fields, "access") && s.Config.AdminAccess != base.Loopback {
			edits = append(slices.Clone(fields), "backups")
		}
		p.raw("")
		p.text("To edit, type " + strings.Join(edits, ", ") + ".")
		if !details {
			p.text("Type details to inspect the files.")
		}
		p.raw("")
		p.text("Services stay stopped. Enter cancels.")
		if s.NeedsDevices() {
			p.title("Replace the saved device list on " + s.Host + " and save missing settings? [y/N]")
		} else {
			p.title("Save private settings on " + s.Host + "? [y/N]")
		}
		choice, err := g.readDecision(&view)
		if errors.Is(err, back) {
			i, editing = len(fields)-1, true
			continue
		}
		if err != nil {
			return err
		}
		choice = strings.ToLower(choice)
		if choice == "" || choice == "n" || choice == "no" {
			return back
		}
		if choice == "y" || choice == "yes" {
			err := g.saveInputs(s, agent)
			if field := slices.Index(fields, "access"); field >= 0 && errors.Is(err, base.ErrDevicesChanged) {
				g.diag.warn(err.Error())
				i, editing = field, true
				continue
			}
			return err
		}
		if choice == "details" {
			details = true
			continue
		}
		if choice == "backups" && slices.Contains(edits, choice) {
			if err := g.backupAccess(s); err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		if choice == "peers" && !agent && !s.HasConfig() {
			if err := g.setupField(s, choice); err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		field := slices.Index(fields, choice)
		if field < 0 {
			g.diag.warn("Type y, a listed field name, details or Enter to cancel.")
			continue
		}
		i, editing = field, true
	}
}

func (g *guide) saveInputs(s *base.Setup, agent bool) error {
	hadDir, hadConfig, hadToken := s.HasDirectory(), s.HasConfig(), s.HasToken()
	if err := s.Save(g.ctx); err != nil {
		if errors.Is(err, base.ErrDevicesChanged) {
			return err
		}
		g.diag.warn("Save unconfirmed. No services started.")
		switch {
		case !hadToken && s.HasToken():
			g.diag.text("The private credential write finished.")
		case !hadConfig && s.HasConfig():
			g.diag.text("The bootstrap settings write finished.")
		case !hadDir && s.HasDirectory():
			g.diag.text("The private directory was created.")
		}
		g.diag.text("Check the private files before continuing. Keep completed files and review unexpected ones privately.")
		return err
	}
	g.p.text("Private settings saved. Services have not started.")
	if !agent {
		g.p.text("Preparing the installation review.")
	}
	return nil
}

func (g *guide) setupField(s *base.Setup, field string) error {
	cfg := &s.Config
	switch field {
	case "server":
		g.p.text("Enter the hostname of the Portainer Server you already use. You decide when to contact it.")
		name, err := g.ask(question{"Portainer hostname", cfg.Server, func(v string) error { return s.CheckName(g.ctx, v) }})
		if err == nil {
			cfg.Server = name
		}
		return err
	case "hostname":
		g.p.text("Use an A record or CNAME that resolves to " + s.Address + ". In Cloudflare, turn off proxying.")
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
					g.diag.text("Edit the hostname or press Enter to retry.")
				} else {
					g.diag.warn("Try again" + g.p.sep() + err.Error())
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
		g.p.text("Each joining Agent needs GET /api/status. This grants no sign-in access. Enter individual Tailscale IPv4 addresses or none.")
		initial := strings.Join(cfg.AgentIPs, ", ")
		if initial == "" {
			initial = "none"
		}
		_, err := g.ask(question{"Status-only peers", initial, func(v string) error { return setStatusPeers(s, v) }})
		return err
	case "token", "secret":
		label := "Cloudflare token"
		if field == "secret" {
			g.p.text("Before sharing the secret, confirm that " + s.Address + " can read GET /api/status over HTTPS on " + cfg.Server + ". Ask for status access only. The Agent needs no sign-in access.")
			g.p.text("Check the private route before registering the environment in Portainer. Only that Server should reach the Agent on TCP 9001. Status access alone does not register it.")
			g.p.text("Use the existing Server's AGENT_SECRET. Get it privately from its administrator.")
			label = "Shared Agent secret"
		} else {
			g.p.text("Allow Zone Read and DNS Edit only for the managed Cloudflare zones.")
		}
		for {
			value, err := g.hiddenInput(label + " or protected file path")
			if errors.Is(err, errHiddenUnavailable) {
				g.diag.warn(explanation(err.Error()))
				g.diag.text("Or have an administrator save the credential privately in this root-owned file with mode 0600, then try again.")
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
			g.diag.warn("Try again" + g.p.sep() + err.Error())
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
	p.raw("")
	p.title(s.Host + p.sep() + "Server settings")
	p.text("Certificate contact " + s.Config.Email)
	p.setupLines(s.Config.AccessSummary(s.Address))
	p.text("Cloudflare token hidden. Scope unchecked.")
	if !s.HasConfig() {
		p.text("Type peers to grant Agents status access.")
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
}
