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
	seen := map[string]bool{}
	for _, ip := range slices.Concat(cfg.AdminIPs, cfg.AgentIPs) {
		a, err := netip.ParseAddr(ip)
		if err != nil || seen[ip] || !tailnet.Contains(a) {
			return errors.New("Use distinct individual Tailscale IPv4 addresses for administrators and status peers.")
		}
		seen[ip] = true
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

// AccessSummary is shared by the input review and the saved plan.
func (cfg Config) AccessSummary(address string) []string {
	var lines []string
	if cfg.AdminAccess == Loopback {
		lines = []string{
			"Portainer login and API only on " + AdminListener + " via Traefik. Local processes can reach them.",
			"Remote access to https://" + cfg.authority() + " requires your restricted TCP forward. Core cannot verify who can use it.",
			"No management login on the shared app listener. An IP and port rule cannot separate names on the same listener.",
		}
	} else {
		lines = []string{"Traefik allows the Portainer login and API at https://" + cfg.Server + " only from " + strings.Join(cfg.AdminIPs, ", ") + "."}
		if slices.Contains(cfg.AdminIPs, address) {
			lines = append(lines, "Processes on this Server can reach login and the API, including for local backups.")
		} else {
			lines = append(lines, "The Server has status access only. Local Portainer backups and Server upgrades need administrator access from this host.")
		}
	}
	return append(lines, "Portainer still requires authentication for administration.",
		"GET /api/status on "+address+":443 is also available without sign-in to "+strings.Join(cfg.statusClients(address), ", ")+".")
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
		return "", errors.New("Check the management name and this host's Tailscale IPv4 address.")
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addrs, err := lookup(probe, "ip4", host)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if probe.Err() != nil {
		return "", errors.New("The management DNS check timed out. Check the resolver on this host.")
	}
	if err != nil || len(addrs) != 1 || !tailnet.Contains(addrs[0].Unmap()) {
		return "", errors.New("Check management DNS. The Server name must resolve to one Tailscale IPv4 address.")
	}
	target := addrs[0].Unmap().String()
	if (target == address) == join {
		if join {
			return "", errors.New("The configured Server name points to this machine. Check DNS and choose a remote Server for the Agent.")
		}
		return "", errors.New("The management name must point to this Server's Tailscale IPv4 address. Check DNS before setup.")
	}
	return target, nil
}
