package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
)

func (g *guide) serverSetup() error {
	g.p.title("Set up a new Server")
	g.p.text("Check this host, review missing inputs and save a plan. No services will start. b goes back. q quits.")
	s, err := base.ReadServerSetup(g.ctx)
	if err != nil {
		return err
	}
	g.p.title(s.Host + g.p.sep() + "Server " + s.Address)
	if s.HasConfig() && s.HasToken() {
		g.p.text("Both private inputs are already present. Keeping them and planning from the files.")
		return nil
	}
	var fields []string
	if s.HasConfig() {
		g.p.text("Keeping the existing Server settings.")
	} else {
		fields = append(fields, "name", "email", "access", "peers")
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
		if err := g.freshDecision(); err != nil {
			return err
		}
		g.reviewServer(s)
		g.p.text("To edit one answer, type " + strings.Join(fields, ", ") + ".")
		choice, err := g.ask(question{"Type save to write inputs and plan [Enter cancels]", "", func(v string) error {
			if v == "" || v == "save" || slices.Contains(fields, v) {
				return nil
			}
			return errors.New("type save, a listed field name or Enter to cancel")
		}})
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
		i, editing = slices.Index(fields, choice), true
	}
	if err = s.Save(g.ctx); err != nil {
		g.diag.warn("Save unconfirmed. No services started. Check the private files and run setup again to keep completed inputs.")
		return err
	}
	g.p.text("Private inputs saved. Planning now. If planning fails, keep the files and resolve the reported issue.")
	return nil
}

func (g *guide) serverField(s *base.ServerSetup, field string) error {
	cfg := &s.Config
	switch field {
	case "name":
		g.p.text("Use the full private DNS name for the Portainer certificate and browser. It must resolve to this Server's Tailscale IPv4.")
		name, err := g.ask(question{"Management hostname", cfg.Server, func(v string) error { return s.CheckName(g.ctx, v) }})
		if err == nil {
			cfg.Server = name
		}
		return err
	case "email":
		g.p.text("Traefik uses this contact for the ACME certificate account.")
		email, err := g.ask(question{"ACME contact email", cfg.Email, func(v string) error {
			if !base.ValidEmail(v) {
				return errors.New("use an email address at your real domain")
			}
			return nil
		}})
		if err == nil {
			cfg.Email = email
		}
		return err
	case "access":
		g.p.text("Enter the Tailscale IPv4 of each device you browse from, separated by commas. Do not use the Server address or a network range.")
		g.p.text("Only if you manage a restricted TCP forward, type loopback to keep login and API on 127.0.0.1:9443. Core cannot verify your access policy.")
		initial := strings.Join(cfg.AdminIPs, ", ")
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
		g.p.text("The Server can read its version. Optional peers can only GET /api/status without signing in. Enter their individual Tailscale IPv4 addresses or none.")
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
				return errors.New("this is the Server address. Use another device's Tailscale IPv4")
			}
			ips = append(ips, ip)
		}
	}
	if admin {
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

func (g *guide) reviewServer(s *base.ServerSetup) {
	g.p.raw("")
	g.p.title(s.Host + g.p.sep() + "Review Server inputs")
	g.p.text("Certificate name " + s.Config.Server)
	g.p.text("ACME contact " + s.Config.Email)
	for _, line := range s.Config.AccessSummary(s.Address) {
		g.p.text(line)
	}
	g.p.text("Cloudflare token hidden. Token scope and external access unchecked.")
	for _, file := range []struct {
		path, mode string
		keep       bool
	}{{base.SetupDir, "0700", s.HasDirectory()}, {base.SetupFile, "0600", s.HasConfig()}, {base.TokenFile, "0600", s.HasToken()}} {
		action := "Create"
		if file.keep {
			action = "Keep"
		}
		g.p.text(action + " (root, " + file.mode + ")")
		g.p.raw(file.path)
	}
	g.p.text("Then save a private plan under /var/lib/stacksmith. Starting services requires separate approval.")
}
