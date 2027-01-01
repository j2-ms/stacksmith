package main

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func (g *guide) browserAccess(s *base.Setup, peers []discovery.Device) error {
	g.p.heading("Which devices can reach sign-in and the API?")
	if len(peers) == 0 {
		g.p.text("No verified names. Enter each device's Tailscale IPv4, separated by commas.")
	} else {
		g.p.text("Online Tailscale devices")
		var choices []string
		for i, d := range peers {
			choices = append(choices, fmt.Sprintf("%d. %s", i+1, d.Name))
		}
		g.p.deviceRows(choices)
		g.p.text("Enter names, numbers or Tailscale IPv4 addresses, separated by commas.")
	}
	g.p.text("Verify manual IPs yourself. Stacksmith cannot identify those devices.")
	g.p.text("For a restricted TCP forward, type loopback.")
	initial := deviceAnswer(s, peers)
	for {
		value, err := g.ask(question{"Browser devices", initial, nil})
		if err != nil {
			return err
		}
		if value == base.Loopback {
			if err := base.CheckLoopback(g.ctx); err != nil {
				g.diag.warn(err.Error())
				continue
			}
			s.Config.AdminAccess, s.Config.AdminIPs, s.Config.Devices, s.Config.AccessHost = base.Loopback, nil, nil, ""
			return nil
		}

		// Retain other entries against exactly the list shown. Never
		// renumber devices or present a partial selection as valid.
		parts := strings.Split(value, ",")
		for {
			err := chooseDevices(s, peers, strings.Join(parts, ","))
			if err == nil {
				return nil
			}
			bad, ok := errors.AsType[badChoice](err)
			if !ok || len(parts) < 2 {
				g.diag.warn(err.Error())
				break
			}
			g.diag.warn(fmt.Sprintf("Choice %d of %d. %s", bad.index+1, len(parts), err))
			g.p.text("Type - to remove this entry or b to replace the list.")
			replacement, err := g.read("Replacement device")
			for err == nil && strings.Contains(replacement, ",") {
				g.diag.warn("Enter just one replacement.")
				replacement, err = g.read("Replacement device")
			}
			if errors.Is(err, back) {
				break
			}
			if err != nil {
				return err
			}
			if replacement == "-" {
				parts = slices.Delete(parts, bad.index, bad.index+1)
			} else {
				parts[bad.index] = replacement
			}
		}
	}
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

type badChoice struct {
	index int
	error
}

func chooseDevices(s *base.Setup, peers []discovery.Device, answer string) error {
	cfg := s.Config
	cfg.AdminAccess, cfg.AdminIPs, cfg.Devices = "", nil, nil
	for i, part := range strings.Split(answer, ",") {
		value := strings.ToLower(strings.TrimSpace(part))
		if ip, err := netip.ParseAddr(value); err == nil {
			if !netip.MustParsePrefix(discovery.TailnetRange).Contains(ip) {
				return badChoice{i, errors.New("Enter an individual Tailscale IPv4.")}
			}
		} else if _, err := netip.ParsePrefix(value); err == nil {
			return badChoice{i, errors.New("Enter the device's Tailscale IPv4 without a network prefix.")}
		} else {
			idx := slices.IndexFunc(peers, func(d discovery.Device) bool { return d.Name == value })
			if n, err := strconv.Atoi(value); err == nil && strconv.Itoa(n) == value {
				idx = n - 1
			}
			if idx < 0 || idx >= len(peers) {
				if len(peers) == 0 {
					return badChoice{i, errors.New("Enter the device's Tailscale IPv4.")}
				}
				return badChoice{i, errors.New("Choose a listed device or enter its Tailscale IPv4.")}
			}
			value = peers[idx].Address
			cfg.Devices = append(cfg.Devices, peers[idx])
		}
		if value == s.Address {
			return badChoice{i, errors.New("Choose a different device. Local backups have a separate choice.")}
		}
		if slices.Contains(cfg.AgentIPs, value) {
			return badChoice{i, errors.New("This device has status access only. Choose another device for sign-in.")}
		}
		if slices.Contains(cfg.AdminIPs, value) {
			return badChoice{i, errors.New("You already selected this device.")}
		}
		cfg.AdminIPs = append(cfg.AdminIPs, value)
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
	yes, err := g.confirm(cli.Question{
		Review:  cli.Section{Text: []string{"Local backups and Server upgrades need the Portainer API."}},
		Prompt:  "Let local processes reach sign-in and the API?",
		OnEnter: "limit local access to status",
	})
	if err != nil {
		return err
	}
	ips := slices.DeleteFunc(slices.Clone(s.Config.AdminIPs), func(ip string) bool { return ip == s.Address })
	if yes {
		ips = append(ips, s.Address)
	}
	s.Config.AdminIPs = ips
	return nil
}

// Keep each name with its number or address. Long lists run left to
// right in the same order on screen and when read aloud. The strings
// come from the validated ASCII device inventory and address list.
func (p printer) deviceRows(items []string) {
	width := 0
	for _, item := range items {
		width = max(width, len(item))
	}
	cols := min(4, (p.width+3)/(width+3))
	if cols < 2 || len(items) <= 3 {
		for _, item := range items {
			p.text(item)
		}
		return
	}
	for row := range slices.Chunk(items, cols) {
		var line strings.Builder
		for i, item := range row {
			if i > 0 {
				line.WriteString(strings.Repeat(" ", width+3-len(row[i-1])))
			}
			line.WriteString(item)
		}
		p.raw(line.String())
	}
}

// Only group adjacent name/address pairs. The plan retains each grant
// as a separate string, independent of terminal width.
func (p printer) setupLines(lines []string) {
	var grants []string
	for _, line := range lines {
		if _, ip, pair := strings.Cut(line, "  "); pair {
			if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() {
				grants = append(grants, line)
				continue
			}
		}
		p.deviceRows(grants)
		grants = nil
		p.text(line)
	}
	p.deviceRows(grants)
}
