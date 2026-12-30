package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func (g *guide) browserAccess(s *base.Setup, peers []discovery.Device) error {
	g.p.title("Who can reach sign-in and the API?")
	if len(peers) == 0 {
		g.p.text("No unambiguous online peers visible. Use the browser's Tailscale IPv4.")
	} else {
		g.p.text("Online Tailscale devices")
		for i, d := range peers {
			g.p.text(fmt.Sprintf("%d. %s", i+1, d.Name))
		}
		g.p.text("Choose names, numbers or individual Tailscale IPv4s, separated by commas.")
	}
	g.p.text("For a restricted TCP forward, type loopback.")
	initial := deviceAnswer(s, peers)
	_, err := g.ask(question{"Browser devices", initial, func(value string) error {
		if value == base.Loopback {
			if err := base.CheckLoopback(g.ctx); err != nil {
				return err
			}
			s.Config.AdminAccess, s.Config.AdminIPs, s.Config.Devices, s.Config.AccessHost = base.Loopback, nil, nil, ""
			return nil
		}
		return chooseDevices(s, peers, value)
	}})
	return err
}

// Never default to a previously displayed number, or to a name whose
// device or address changed. Either would silently change the selection.
func deviceAnswer(s *base.Setup, peers []discovery.Device) string {
	if s.Config.AdminAccess == base.Loopback {
		return base.Loopback
	}
	if s.Config.AccessHost != "" && s.Config.AccessHost != s.Address {
		return ""
	}
	var names []string
	for _, ip := range s.Config.AdminIPs {
		name := ip
		for _, selected := range s.Config.Devices {
			if selected.Address == ip {
				if ip == s.Address || !slices.Contains(peers, selected) {
					return ""
				}
				name = selected.Name
			}
		}
		if ip != s.Address {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func chooseDevices(s *base.Setup, peers []discovery.Device, answer string) error {
	cfg := s.Config
	cfg.AdminAccess, cfg.AdminIPs, cfg.Devices = "", nil, nil
	for _, part := range strings.Split(answer, ",") {
		value := strings.ToLower(strings.TrimSpace(part))
		if value == s.Address {
			return errors.New("Choose a different device. Local backups have a separate choice.")
		}
		if ip, err := netip.ParseAddr(value); err == nil && ip.Is4() {
			cfg.AdminIPs = append(cfg.AdminIPs, value)
			continue
		}
		idx := slices.IndexFunc(peers, func(d discovery.Device) bool { return d.Name == value })
		if n, err := strconv.Atoi(value); err == nil && strconv.Itoa(n) == value {
			idx = n - 1
		}
		if idx < 0 || idx >= len(peers) {
			return errors.New("Choose a listed device or enter its Tailscale IPv4.")
		}
		d := peers[idx]
		if d.Address == s.Address {
			return errors.New("Choose a different device. Local backups have a separate choice.")
		}
		cfg.AdminIPs = append(cfg.AdminIPs, d.Address)
		cfg.Devices = append(cfg.Devices, d)
	}
	cfg.AccessHost = s.Address
	if s.Config.AccessHost == s.Address && slices.Contains(s.Config.AdminIPs, s.Address) {
		cfg.AdminIPs = append(cfg.AdminIPs, s.Address)
	}
	if err := cfg.CheckAccess(); err != nil {
		return err
	}
	s.Config = cfg
	return nil
}

func (g *guide) backupAccess(s *base.Setup) error {
	for {
		var view bytes.Buffer
		p := g.p
		p.out = &view
		p.text("Local backups and Server upgrades need access to the Portainer API.")
		p.title("Also let local processes reach sign-in and the API? [y/N]")
		choice, err := g.readDecision(&view)
		if err != nil {
			return err
		}
		ips := slices.DeleteFunc(slices.Clone(s.Config.AdminIPs), func(ip string) bool { return ip == s.Address })
		switch strings.ToLower(choice) {
		case "y", "yes":
			s.Config.AdminIPs = append(ips, s.Address)
		case "", "n", "no":
			s.Config.AdminIPs = ips
		default:
			g.diag.warn("Type y for yes or press Enter for no.")
			continue
		}
		return nil
	}
}
