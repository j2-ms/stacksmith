package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
)

func (g *guide) serverSetup(role string) error {
	title := "Set up Portainer and Traefik"
	if role == "combined" {
		title += " with a local Agent"
	}
	g.p.title(title)
	g.p.text("Check this host and review the settings. Saving them does not start services. b goes back. q quits.")
	s, err := base.ReadServerSetup(g.ctx, role)
	if err != nil {
		return err
	}
	g.p.title(s.Host + g.p.sep() + "Server " + s.Address)
	if s.HasConfig() && s.HasToken() {
		g.p.text("Both private inputs are already present. Keeping the existing files. Services have not started.")
		g.ctx = s.Reviewed(g.ctx)
		return nil
	}
	var fields []string
	if s.HasConfig() {
		g.p.text("Keeping the existing Server settings.")
	} else {
		fields = append(fields, "name", "email", "access")
	}
	if s.HasToken() {
		g.p.text("Keeping the existing Cloudflare token.")
	} else {
		fields = append(fields, "token")
	}
	// On first entry, ask in order. From the review, edit just one answer.
	for i, editing := 0, false; ; {
		if i < len(fields) {
			err = g.serverField(s, fields[i])
			switch {
			case errors.Is(err, back) && editing:
				i = len(fields)
			case errors.Is(err, back) && i > 0:
				i--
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
		p.reviewServer(s)
		p.text("To edit one answer, type " + strings.Join(fields, ", ") + ".")
		p.title("Type save to write inputs and plan [Enter cancels]")
		choice, err := g.readDecision(&view)
		if errors.Is(err, back) {
			i, editing = len(fields)-1, true
			continue
		}
		if err != nil {
			return err
		}
		if choice == "" {
			return back
		}
		if choice == "save" {
			break
		}
		if choice == "peers" && !s.HasConfig() {
			if err := g.serverField(s, choice); err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		field := slices.Index(fields, choice)
		if field < 0 {
			g.diag.warn("Type save, a listed field name or Enter to cancel.")
			continue
		}
		i, editing = field, true
	}
	hadDir, hadConfig, hadToken := s.HasDirectory(), s.HasConfig(), s.HasToken()
	if err = s.Save(g.ctx); err != nil {
		g.diag.warn("Save unconfirmed. No services started.")
		switch {
		case !hadToken && s.HasToken():
			g.diag.text("The token write finished.")
		case !hadConfig && s.HasConfig():
			g.diag.text("The bootstrap settings write finished.")
		case !hadDir && s.HasDirectory():
			g.diag.text("The private directory was created.")
		}
		g.diag.text("Check the private files before continuing. Keep completed files and review unexpected ones privately.")
		return err
	}
	g.p.text("Private settings saved. Services have not started.")
	g.p.text("Preparing the installation review. If it fails, keep the files and check the reported issue.")
	g.ctx = s.Reviewed(g.ctx)
	return nil
}

func (g *guide) serverField(s *base.ServerSetup, field string) error {
	cfg := &s.Config
	switch field {
	case "name":
		g.p.text("Enter the name you want to open in your browser, such as admin.example.net. Use a DNS-only A record pointing to " + s.Address + ".")
		name, err := g.ask(question{"Management hostname", cfg.Server, func(v string) error { return s.CheckName(g.ctx, v) }})
		if err == nil {
			cfg.Server = name
		}
		return err
	case "email":
		g.p.text("Traefik uses this address for the HTTPS certificate account.")
		email, err := g.ask(question{"ACME contact email", cfg.Email, func(v string) error {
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
		g.p.text("Which devices can reach the sign-in page? Enter their Tailscale IPv4 addresses, separated by commas.")
		g.p.text("For local backups, add local. This also lets processes on this host reach sign-in and the API.")
		g.p.text("If you manage a restricted TCP forward, type loopback instead. Sign-in stays on " + base.AdminListener + ".")
		devices := slices.Clone(cfg.AdminIPs)
		if i := slices.Index(devices, s.Address); i >= 0 {
			devices[i] = "local"
		}
		initial := strings.Join(devices, ", ")
		if cfg.AdminAccess == base.Loopback {
			initial = base.Loopback
		}
		_, err := g.ask(question{"Admin device addresses", initial, func(v string) error {
			if v == base.Loopback {
				if err := base.CheckLoopback(g.ctx); err != nil {
					return err
				}
				cfg.AdminAccess, cfg.AdminIPs = base.Loopback, nil
				return nil
			}
			return setDevices(s, v, true)
		}})
		return err
	case "peers":
		g.p.text("Each joining Agent needs GET /api/status. This grants no sign-in access. Enter individual Tailscale IPv4 addresses or none.")
		initial := strings.Join(cfg.AgentIPs, ", ")
		if initial == "" {
			initial = "none"
		}
		_, err := g.ask(question{"Status-only peers", initial, func(v string) error { return setDevices(s, v, false) }})
		return err
	case "token":
		g.p.text("Use a dedicated Cloudflare API token with Zone Read and DNS Edit only for the managed zones. Wait for the hidden prompt. You can also enter an absolute path to a protected root-owned token file.")
		for {
			value, err := g.hiddenInput()
			if err != nil {
				return err
			}
			if err = s.SetToken(value); err == nil {
				return nil
			}
			g.diag.warn("Try again" + g.p.sep() + err.Error())
		}
	}
	return errors.New("unknown Server setup field")
}

func setDevices(s *base.ServerSetup, value string, admin bool) error {
	cfg := s.Config
	var ips []string
	if admin || value != "none" {
		for _, ip := range strings.Split(value, ",") {
			ip = strings.TrimSpace(ip)
			if ip == s.Address {
				return errors.New("This is the Server address. Use another device's Tailscale IPv4.")
			}
			if admin && ip == "local" {
				ip = s.Address
			}
			ips = append(ips, ip)
		}
	}
	if admin {
		if len(ips) == 1 && ips[0] == s.Address {
			return errors.New("Include a browser device with local so you can sign in.")
		}
		cfg.AdminAccess, cfg.AdminIPs = "", ips
	} else {
		cfg.AgentIPs = ips
	}
	if err := cfg.CheckAccess(); err != nil {
		return err
	}
	s.Config = cfg
	return nil
}

func (p printer) reviewServer(s *base.ServerSetup) {
	p.raw("")
	p.title(s.Host + p.sep() + "Review Server inputs")
	p.text("Certificate name " + s.Config.Server)
	p.text("ACME contact " + s.Config.Email)
	for _, line := range s.Config.AccessSummary(s.Address) {
		p.text(line)
	}
	p.text("Cloudflare token hidden. Token scope and external access unchecked.")
	for _, file := range []struct {
		path, mode string
		keep       bool
	}{{base.SetupDir, "0700", s.HasDirectory()}, {base.SetupFile, "0600", s.HasConfig()}, {base.TokenFile, "0600", s.HasToken()}} {
		action := "Create"
		if file.keep {
			action = "Keep"
		}
		p.text(action + " (root, " + file.mode + ")")
		p.raw(file.path)
	}
	p.text("After you save these files, you can review the installation and decide whether to start services.")
	if !s.HasConfig() {
		p.text("Connecting other hosts later? Type peers to give those Agents status access only.")
	}
}
