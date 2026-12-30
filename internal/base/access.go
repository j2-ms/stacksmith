package base

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

const (
	// Loopback is an explicit alternative to per-device access. Only a
	// separately controlled local forward can make this listener remote.
	Loopback = "loopback"
	// AdminListener is the only local management endpoint in loopback mode.
	AdminListener = "127.0.0.1:9443"
)

var adminEndpoint = netip.MustParseAddrPort(AdminListener)

func (cfg Config) CheckAccess() error {
	switch cfg.AdminAccess {
	case "":
		if len(cfg.AdminIPs) == 0 {
			return errors.New("List at least one administrator device in adminIPs or explicitly choose adminAccess: loopback.")
		}
	case Loopback:
		if len(cfg.AdminIPs) != 0 {
			return errors.New("Choose either adminIPs or adminAccess: loopback.")
		}
	default:
		return errors.New("Unknown adminAccess setting. Use adminIPs or adminAccess: loopback.")
	}
	if cfg.AccessHost != "" {
		addr, err := netip.ParseAddr(cfg.AccessHost)
		if err != nil || !tailnet.Contains(addr) || cfg.AdminAccess == Loopback {
			return errors.New("Check the Server address saved with the browser list.")
		}
	}
	seen := map[string]bool{}
	for _, ip := range slices.Concat(cfg.AdminIPs, cfg.AgentIPs) {
		a, err := netip.ParseAddr(ip)
		if err != nil || seen[ip] || !tailnet.Contains(a) {
			return errors.New("Use distinct individual Tailscale IPv4 addresses for administrators and status peers.")
		}
		seen[ip] = true
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, d := range cfg.Devices {
		if !d.Valid() || d.Address == cfg.AccessHost || !seen[d.Address] || !slices.Contains(cfg.AdminIPs, d.Address) || names[d.Name] || ids[d.ID] {
			return errors.New("Check the saved browser devices. Each name and identity must match a distinct administrator address.")
		}
		delete(seen, d.Address)
		names[d.Name], ids[d.ID] = true, true
	}
	return nil
}

var ErrDNSTimeout = errors.New("The DNS check timed out. Check the resolver on this host.")

var ErrDevicesChanged = errors.New("A device is missing, offline or changed. Wake sleeping devices and check the Server address before reviewing the list again.")

func (cfg Config) verifyDevices(ctx context.Context, address string) error {
	// The Server cannot inherit a browser's grant or leave its own local
	// backup grant behind when its Tailscale address changes.
	if cfg.AccessHost != "" && cfg.AccessHost != address {
		return ErrDevicesChanged
	}
	if len(cfg.Devices) == 0 {
		return nil
	}
	peers := discovery.BrowserDevices(ctx, address)
	if err := ctx.Err(); err != nil {
		return err
	}
	return cfg.matchDevices(peers)
}

func (cfg Config) matchDevices(peers []discovery.Device) error {
	for _, d := range cfg.Devices {
		if !slices.Contains(peers, d) {
			return ErrDevicesChanged
		}
	}
	return nil
}

func (cfg Config) authority() string {
	if cfg.AdminAccess == Loopback {
		return net.JoinHostPort(cfg.Server, strconv.Itoa(int(adminEndpoint.Port())))
	}
	return cfg.Server
}

func (cfg Config) statusClients(address string) []string {
	out := []string{address}
	for _, ip := range slices.Concat(cfg.AgentIPs, cfg.AdminIPs) {
		if ip != address {
			out = append(out, ip)
		}
	}
	return out
}

// Show each grant once. The status route also accepts every browser
// device, but repeating that list makes the distinct grants hard to see.
func (cfg Config) AccessSummary(address string) []string {
	lines := []string{"https://" + cfg.authority()}
	local := slices.Contains(cfg.AdminIPs, address)
	if cfg.AdminAccess == Loopback {
		lines = append(lines, "Login and API only on "+AdminListener+". Local processes can reach them.",
			"Remote access needs a restricted TCP forward. Stacksmith cannot verify your policy.",
			"No login on the shared app listener.")
	} else {
		lines = append(lines, "Sign-in and API access by IP (fixed list)")
		for _, ip := range cfg.AdminIPs {
			name := "Manual"
			for _, d := range cfg.Devices {
				if d.Address == ip {
					name = d.Name
					break
				}
			}
			if ip == address {
				name = "This host (local backups)"
			}
			lines = append(lines, name+"  "+ip)
		}
		lines = append(lines, "Revoke IP access before replacing devices.")
		if !local {
			lines = append(lines, "This host has status access only.")
		}
	}
	lines = append(lines, "GET /api/status needs no sign-in.", "Administration requires authentication.")
	if len(cfg.AgentIPs) > 0 {
		lines = append(lines, "Additional status-only peers", strings.Join(cfg.AgentIPs, ", "))
	}
	return lines
}

func (cfg Config) managementEnv(address string) []string {
	entry, admins := "websecure-tailscale", strings.Join(cfg.AdminIPs, ",")
	if cfg.AdminAccess == Loopback {
		entry, admins = "portainer-local", adminEndpoint.Addr().String()
	}
	return []string{
		"PORTAINER_HOSTNAME=" + cfg.Server,
		"PORTAINER_ADMIN_AUTHORITY=" + cfg.authority(),
		"PORTAINER_ADMIN_ENTRYPOINT=" + entry,
		"PORTAINER_ADMIN_RANGES=" + admins,
		"PORTAINER_STATUS_RANGES=" + strings.Join(cfg.statusClients(address), ","),
	}
}

func (cfg Config) traefikCompose() ([]byte, error) {
	data, err := asset("traefik.yml")
	if err != nil || cfg.AdminAccess != Loopback {
		return data, err
	}
	// Keep implicit application routers off the dedicated management port.
	const marker = "      # Optional local management listener"
	if bytes.Count(data, []byte(marker)) != 1 {
		return nil, errors.New("cannot isolate the management listener")
	}
	flags := "      - --entrypoints.portainer-local.address=" + AdminListener
	for _, name := range []string{"web-tailscale", "websecure-tailscale", "web-secondary", "websecure-secondary"} {
		flags += "\n      - --entrypoints." + name + ".asdefault=true"
	}
	return bytes.Replace(data, []byte(marker), []byte(flags), 1), nil
}

// ResolveServer accepts only the expected local or remote Tailscale address.
// Callers pin the returned IP for the connection and retain host for TLS.
func ResolveServer(ctx context.Context, host, address string, join bool) (string, error) {
	return resolveServer(ctx, host, address, join, net.DefaultResolver.LookupNetIP)
}

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)

func resolveServer(ctx context.Context, host, address string, join bool, lookup lookupIP) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	local, err := netip.ParseAddr(address)
	if !ValidServer(host) || err != nil || !tailnet.Contains(local) {
		return "", errors.New("Check the Portainer hostname and this host's Tailscale IPv4 address.")
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addrs, err := lookup(probe, "ip4", host)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if probe.Err() != nil {
		return "", ErrDNSTimeout
	}
	if err != nil || len(addrs) != 1 || !tailnet.Contains(addrs[0].Unmap()) {
		return "", errors.New("Check DNS. The Portainer hostname must resolve to one Tailscale IPv4 address.")
	}
	target := addrs[0].Unmap().String()
	if (target == address) == join {
		if join {
			return "", errors.New("The configured Server name points to this machine. Check DNS and choose a remote Server for the Agent.")
		}
		return "", errors.New("The Portainer hostname must point to this Server's Tailscale IPv4 address. Check DNS before setup.")
	}
	return target, nil
}
