package discovery

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBrowserDevices(t *testing.T) {
	const local = "100.64.0.1"
	now := time.Date(2026, 6, 5, 12, 0, 0, 0, time.UTC)
	type node struct {
		ID, DNSName                               string
		TailscaleIPs                              []string
		Online, InNetworkMap, Expired, ShareeNode bool
		KeyExpiry                                 *time.Time
	}
	host := node{ID: "local-id", DNSName: "server.studio.test.", Online: true, TailscaleIPs: []string{local}}
	desk := node{ID: "desk-id", DNSName: "Desk.studio.test.", Online: true, InNetworkMap: true, TailscaleIPs: []string{"100.64.0.2"}}
	later := now.Add(time.Hour)
	tablet := node{ID: "tablet-id", DNSName: "tablet.studio.test.", Online: true, InNetworkMap: true,
		TailscaleIPs: []string{"fd7a:115c:a1e0::3", "100.64.0.3"}, KeyExpiry: &later}
	status := func(self node, state, suffix string, first, second node) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"BackendState": state, "Self": self, "Peer": map[string]node{"nodekey:B": first, "nodekey:A": second},
			"CurrentTailnet": map[string]any{"MagicDNSSuffix": suffix, "MagicDNSEnabled": false},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	list := func(first, second node) []Device {
		return browserDevices(status(host, "Running", "studio.test", first, second), local, now)
	}
	want := []Device{{Name: "desk", Address: "100.64.0.2", ID: "desk-id"}, {Name: "tablet", Address: "100.64.0.3", ID: "tablet-id"}}
	if !slices.Equal(list(tablet, desk), want) || !slices.Equal(list(desk, tablet), want) {
		t.Fatal("expected stable name order and verified IPv4s without requiring MagicDNS resolution")
	}
	for reason, change := range map[string]func(*node){
		"offline":          func(n *node) { n.Online = false },
		"stale":            func(n *node) { n.InNetworkMap = false },
		"expired":          func(n *node) { n.Expired = true },
		"expiry reached":   func(n *node) { n.KeyExpiry = &now },
		"shared":           func(n *node) { n.ShareeNode = true },
		"no identity":      func(n *node) { n.ID = "" },
		"invalid identity": func(n *node) { n.ID = "private\nidentity" },
		"no name":          func(n *node) { n.DNSName = "" },
		"foreign suffix":   func(n *node) { n.DNSName = "desk.other.test." },
		"nested name":      func(n *node) { n.DNSName = "desk.room.studio.test." },
		"self name":        func(n *node) { n.DNSName = "SERVER.studio.test." },
		"self identity":    func(n *node) { n.ID = host.ID },
		"self IPv4":        func(n *node) { n.TailscaleIPs = host.TailscaleIPs },
		"LAN":              func(n *node) { n.TailscaleIPs = []string{"192.168.0.2"} },
		"no IPv4":          func(n *node) { n.TailscaleIPs = []string{"fd7a:115c:a1e0::2"} },
		"ambiguous IPv4":   func(n *node) { n.TailscaleIPs = []string{"100.64.0.2", "100.64.0.9"} },
	} {
		n := desk
		change(&n)
		if !slices.Equal(list(n, tablet), want[1:]) {
			t.Errorf("%s should exclude only the affected device", reason)
		}
	}

	// An offline duplicate still makes the online peer ambiguous.
	for reason, change := range map[string]func(*node){
		"name":     func(n *node) { n.DNSName = "desk.studio.test." },
		"identity": func(n *node) { n.ID = desk.ID },
		"address":  func(n *node) { n.TailscaleIPs = desk.TailscaleIPs },
	} {
		n := tablet
		change(&n)
		for _, online := range []bool{true, false} {
			n.Online = online
			if len(list(desk, n)) != 0 {
				t.Errorf("duplicate %s offered a selection (second peer online = %t)", reason, n.Online)
			}
		}
	}
	for _, name := range []string{"1", "01", "b", "back", "q", "quit", "local", "loopback", "a,b", "a\x1b[2J", "-bad", strings.Repeat("x", 64)} {
		n := desk
		n.DNSName = name + ".studio.test."
		if !slices.Equal(list(n, tablet), want[1:]) {
			t.Errorf("unsafe or ambiguous input appeared as a selectable name for %q", name)
		}
	}
	noID, offline, lan, expired, foreign := host, host, host, host, host
	noID.ID, offline.Online, lan.TailscaleIPs = "", false, []string{"192.168.0.1"}
	expired.Expired, foreign.DNSName = true, "server.other.test."
	expiring := host
	expiring.KeyExpiry = &now
	for reason, raw := range map[string][]byte{
		"unavailable": nil, "incomplete": []byte("{"), "missing peers": []byte("{}"),
		"stopped":         status(host, "Stopped", "studio.test", desk, tablet),
		"offline":         status(offline, "Running", "studio.test", desk, tablet),
		"expired":         status(expired, "Running", "studio.test", desk, tablet),
		"expiry reached":  status(expiring, "Running", "studio.test", desk, tablet),
		"unknown self":    status(noID, "Running", "studio.test", desk, tablet),
		"unknown suffix":  status(host, "Running", "", desk, tablet),
		"wrong suffix":    status(foreign, "Running", "studio.test", desk, tablet),
		"changed address": status(lan, "Running", "studio.test", desk, tablet),
	} {
		if len(browserDevices(raw, local, now)) != 0 {
			t.Errorf("offered devices with %s inventory", reason)
		}
	}
	if len(browserDevices(status(lan, "Running", "studio.test", desk, tablet), lan.TailscaleIPs[0], now)) != 0 {
		t.Fatal("accepted a non-tailnet local address")
	}
}
