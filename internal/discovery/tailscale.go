package discovery

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"sort"
	"strconv"
)

func observeTailscale(ctx context.Context, s *Snapshot, p probes) {
	t := &s.Tailscale
	data, err := p.run(ctx, "tailscale", "status", "--json", "--peers=false")
	var status struct {
		BackendState string
		TailscaleIPs []string
	}
	if err != nil || json.Unmarshal(data, &status) != nil || status.BackendState == "" {
		s.issue("tailscale.status-unknown")
		return
	}
	t.Known = true
	t.Connected = status.BackendState == "Running"
	for _, ip := range status.TailscaleIPs {
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" {
			s.issue("tailscale.address-invalid")
			continue
		}
		t.IPs = append(t.IPs, addr.String())
	}
	sort.Strings(t.IPs)
	out, err := p.run(ctx, "tailscale", "serve", "status", "--json")
	var serve *struct {
		TCP         map[string]struct{ TCPForward, TerminateTLS string }
		AllowFunnel map[string]bool
	}
	if err != nil || json.Unmarshal(out, &serve) != nil || serve == nil {
		s.issue("tailscale.serve-unknown")
		return
	}
	// Web handlers use the TCP listeners above. Other sections (including
	// Foreground and Services) may add listeners or Funnel exposure.
	var sections map[string]json.RawMessage
	if json.Unmarshal(out, &sections) != nil {
		s.issue("tailscale.serve-unknown")
		return
	}
	for key := range sections {
		if key != "TCP" && key != "AllowFunnel" && key != "Web" {
			s.issue("tailscale.serve-unknown")
			return
		}
	}
	t.ServeKnown = true
	for port, entry := range serve.TCP {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			t.ServeKnown = false
			s.issue("tailscale.serve-unknown")
			continue
		}
		t.ServeTCP = append(t.ServeTCP, int(n))
		if n == 9001 && entry.TerminateTLS == "" && entry.TCPForward == "127.0.0.1:9001" {
			t.AgentForward = true
		}
	}
	for host, allowed := range serve.AllowFunnel {
		if _, port, err := net.SplitHostPort(host); allowed && err == nil && port == "9001" {
			t.AgentFunnel = true
		}
	}
	sort.Ints(t.ServeTCP)
}
