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
	Loopback     = "loopback"
	adminAddress = "127.0.0.1"
	adminPort    = 9443
)

var adminListener = net.JoinHostPort(adminAddress, strconv.Itoa(adminPort))

func (cfg Config) CheckAccess() error {
	switch cfg.AdminAccess {
	case "":
		if len(cfg.AdminIPs) == 0 {
			return errors.New("supply at least one administrator device in adminIPs or explicitly choose adminAccess: loopback")
		}
	case Loopback:
		if len(cfg.AdminIPs) != 0 {
			return errors.New("choose either adminIPs or adminAccess: loopback")
		}
	default:
		return errors.New("unknown adminAccess. Use adminIPs or adminAccess: loopback")
	}
	seen := map[string]bool{}
	for _, ip := range slices.Concat(cfg.AdminIPs, cfg.AgentIPs) {
		a, err := netip.ParseAddr(ip)
		if err != nil || seen[ip] || !tailnet.Contains(a) {
			return errors.New("use distinct individual Tailscale IPv4 addresses for admins and status peers")
		}
		seen[ip] = true
	}
	return nil
}

func (cfg Config) authority() string {
	if cfg.AdminAccess == Loopback {
		return net.JoinHostPort(cfg.Server, strconv.Itoa(adminPort))
	}
	return cfg.Server
}

func (cfg Config) statusClients(address string) []string {
	return slices.Concat([]string{address}, cfg.AgentIPs, cfg.AdminIPs)
}

// AccessSummary is shared by the input review and the saved plan.
func (cfg Config) AccessSummary(address string) []string {
	var lines []string
	if cfg.AdminAccess == Loopback {
		lines = []string{
			"Portainer login and API only on " + adminListener + " via Traefik. Local processes can reach them.",
			"Remote access to https://" + cfg.authority() + " requires your restricted TCP forward. Core cannot verify who can use it.",
			"No management login on the shared app listener. An IP and port rule cannot separate names on the same listener.",
		}
	} else {
		lines = []string{"Traefik allows the Portainer login and API at https://" + cfg.Server + " only from " + strings.Join(cfg.AdminIPs, ", ")}
	}
	return append(lines, "Portainer still requires authentication for administration.",
		"GET /api/status on "+address+":443 is also available without sign-in to "+strings.Join(cfg.statusClients(address), ", ")+".")
}

func (cfg Config) managementEnv(address string) []string {
	entry, admins := "websecure-tailscale", strings.Join(cfg.AdminIPs, ",")
	if cfg.AdminAccess == Loopback {
		entry, admins = "portainer-local", adminAddress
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
	flags := "      - --entrypoints.portainer-local.address=" + adminListener
	for _, name := range []string{"web-tailscale", "websecure-tailscale", "web-secondary", "websecure-secondary"} {
		flags += "\n      - --entrypoints." + name + ".asdefault=true"
	}
	return bytes.Replace(data, []byte(marker), []byte(flags), 1), nil
}

func resolveServer(ctx context.Context, host, address string, join bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(addrs) != 1 || !tailnet.Contains(addrs[0].Unmap()) {
		return "", errors.New("management DNS must resolve only to one Tailscale IPv4 address")
	}
	target := addrs[0].Unmap().String()
	if (target == address) == join {
		return "", errors.New("management DNS must identify this machine for init or a different host for join")
	}
	return target, nil
}
