package discovery

import (
	"context"
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Device is a selection from local tailscaled, not a DNS result. Never
// include the peer list in a host snapshot, inspection or error message.
type Device struct {
	Name    string `yaml:"name"`
	Address string `yaml:"ip"`
	ID      string `yaml:"id" json:"-"`
}

const TailnetRange = "100.64.0.0/10"

var (
	deviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	deviceID   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

func (d Device) Valid() bool {
	return deviceName.MatchString(d.Name) && deviceID.MatchString(d.ID) &&
		strings.Trim(d.Name, "0123456789") != "" &&
		!slices.Contains([]string{"b", "back", "q", "quit", "loopback", "local"}, d.Name)
}

// An empty or incomplete inventory still permits an explicit IP. It
// cannot verify a saved selection, even if another peer now has its IP.
func BrowserDevices(ctx context.Context, local string) []Device {
	raw, err := command(ctx, "tailscale", "status", "--json")
	if err != nil {
		return nil
	}
	return browserDevices(raw, local, time.Now())
}

func browserDevices(raw []byte, local string, now time.Time) []Device {
	type peer struct {
		ID, DNSName                               string
		TailscaleIPs                              []string
		Online, InNetworkMap, Expired, ShareeNode bool
		KeyExpiry                                 *time.Time
	}
	var status struct {
		BackendState   string
		CurrentTailnet struct{ MagicDNSSuffix string }
		Self           peer
		Peer           map[string]peer
	}
	network := netip.MustParsePrefix(TailnetRange)
	address, err := netip.ParseAddr(local)
	if err != nil || !network.Contains(address) ||
		json.Unmarshal(raw, &status) != nil || status.BackendState != "Running" ||
		!deviceID.MatchString(status.Self.ID) || status.Self.Expired ||
		status.Self.KeyExpiry != nil && !status.Self.KeyExpiry.After(now) ||
		!status.Self.Online || !slices.Contains(status.Self.TailscaleIPs, local) ||
		status.CurrentTailnet.MagicDNSSuffix == "" {
		return nil
	}
	suffix := "." + strings.ToLower(strings.TrimSuffix(status.CurrentTailnet.MagicDNSSuffix, ".")) + "."
	// Count duplicates before filtering offline and stale peers. A name
	// must never silently switch to the only machine that is online.
	self, ok := strings.CutSuffix(strings.ToLower(status.Self.DNSName), suffix)
	if !ok || !deviceName.MatchString(self) {
		return nil
	}
	names, ids, addresses := map[string]int{self: 1}, map[string]int{}, map[string]int{local: 1}
	var devices []Device
	for _, p := range status.Peer {
		name, sameNetwork := strings.CutSuffix(strings.ToLower(p.DNSName), suffix)
		names[name]++
		ids[p.ID]++
		var ips []netip.Addr
		for _, ip := range p.TailscaleIPs {
			if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() {
				ips = append(ips, addr)
				addresses[ip]++
			}
		}
		if !sameNetwork || !p.Online || !p.InNetworkMap || p.Expired || p.ShareeNode ||
			p.KeyExpiry != nil && !p.KeyExpiry.After(now) || len(ips) != 1 ||
			!network.Contains(ips[0]) {
			continue
		}
		d := Device{Name: name, Address: ips[0].String(), ID: p.ID}
		if d.Valid() && d.ID != status.Self.ID {
			devices = append(devices, d)
		}
	}
	devices = slices.DeleteFunc(devices, func(d Device) bool {
		return names[d.Name] != 1 || ids[d.ID] != 1 || addresses[d.Address] != 1
	})
	slices.SortFunc(devices, func(a, b Device) int { return strings.Compare(a.Name, b.Name) })
	return devices
}
