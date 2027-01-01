package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestBrowserChoicesAndReview(t *testing.T) {
	peers := []discovery.Device{
		{Name: "desk", Address: "100.64.0.2", ID: "private-desk-id"},
		{Name: "tablet", Address: "100.64.0.3", ID: "private-tablet-id"},
	}
	s := &base.Setup{Address: "100.64.0.1", Config: base.Config{
		Server: "admin.studio.test", Email: "ops@studio.test", AgentIPs: []string{"100.64.0.5"},
	}}
	var out, diag bytes.Buffer
	p := printer{out: &out, width: 44}
	g := newGuide(t.Context(), strings.NewReader("9\n Desk, 2, 100.64.0.4\n\ny\n"), p, printer{out: &diag, width: 44}, options{})
	g.fresh = func() error { return nil }
	if err := g.browserAccess(s, peers); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Config.Devices, peers) || !slices.Equal(s.Config.AdminIPs, []string{"100.64.0.2", "100.64.0.3", "100.64.0.4"}) {
		t.Fatal("the mixed selection must bind the name and number but keep the explicit IP manual")
	}
	if !strings.Contains(out.String(), "1. desk") || !strings.Contains(out.String(), "2. tablet") ||
		!strings.Contains(diag.String(), "Choose a listed device") || strings.Contains(diag.String(), "Try again") {
		t.Fatal("the plain-text list and a correction must be visible before review")
	}
	if strings.Contains(out.String(), "private-") {
		t.Fatal("the device list exposed a private identity")
	}
	out.Reset()
	p.reviewServer(s)
	review := strings.Join(strings.Fields(out.String()), " ")
	for _, item := range []string{"desk 100.64.0.2", "tablet 100.64.0.3", "100.64.0.4", "100.64.0.5"} {
		if !strings.Contains(review, item) {
			t.Errorf("missing %s in the selected access review", item)
		}
	}
	if strings.Contains(out.String()+diag.String(), "private-") {
		t.Fatal("the private binding identity appeared in the review or diagnostics")
	}
	if err := g.backupAccess(s); err != nil || slices.Contains(s.Config.AdminIPs, s.Address) {
		t.Fatal("Enter must not add local management access")
	}
	if err := g.backupAccess(s); err != nil || !slices.Contains(s.Config.AdminIPs, s.Address) {
		t.Fatal("the separate local backup decision was lost")
	}
	if err := chooseDevices(s, peers, "tablet"); err != nil ||
		!slices.Equal(s.Config.AdminIPs, []string{"100.64.0.3", s.Address}) ||
		!slices.Equal(s.Config.Devices, peers[1:]) || !slices.Equal(s.Config.AgentIPs, []string{"100.64.0.5"}) ||
		deviceAnswer(s, peers) != "tablet" {
		t.Fatal("editing browser devices changed other grants or offered the local IP as a device")
	}
}

func TestBrowserCorrectionNeverRebindsASavedChoice(t *testing.T) {
	const local = "100.64.0.1"
	desk := discovery.Device{Name: "desk", Address: "100.64.0.2", ID: "private-desk-id"}
	tablet := discovery.Device{Name: "tablet", Address: "100.64.0.3", ID: "private-tablet-id"}
	peers := []discovery.Device{desk, tablet}
	s := &base.Setup{Address: local}
	if err := chooseDevices(s, peers, "1"); err != nil {
		t.Fatal(err)
	}
	if deviceAnswer(s, []discovery.Device{tablet, desk}) != "desk" {
		t.Fatal("a saved number must become the verified name even after list reordering")
	}
	for _, input := range []string{"server", "1"} {
		self := []discovery.Device{{Name: "server", ID: "host-id", Address: local}}
		if chooseDevices(s, self, input) == nil || !slices.Equal(s.Config.AdminIPs, []string{desk.Address}) {
			t.Fatal("a device choice cannot opt into local access")
		}
	}
	for _, changed := range [][]discovery.Device{
		nil, {tablet}, {{Name: "desk", Address: desk.Address, ID: "new-id"}},
		{{Name: "desk", Address: "100.64.0.9", ID: desk.ID}},
		{{Name: "renamed", Address: desk.Address, ID: desk.ID}},
	} {
		if deviceAnswer(s, changed) != "" {
			t.Fatal("unverified mapping offered as an Enter default")
		}
	}
	for i, bad := range []string{"", "0", "01", "-1", "+1", "3", "desk,1", "desk," + desk.Address, "tablet,",
		"desk.studio.test", "missing", "loopback", "local", local, "100.64.0.0/10", "127.0.0.1", "::1", desk.ID} {
		err := chooseDevices(s, peers, bad)
		if err == nil || strings.Contains(err.Error(), desk.ID) || !slices.Equal(s.Config.Devices, peers[:1]) ||
			!slices.Equal(s.Config.AdminIPs, []string{desk.Address}) {
			t.Errorf("invalid selection %d was accepted, disclosed or changed prior answers", i)
		}
	}
	replacement := desk
	replacement.ID = "another-private-id"
	var out bytes.Buffer
	p := printer{out: &out, width: 44}
	g := newGuide(t.Context(), strings.NewReader("\nq\n"), p, p, options{})
	if !errors.Is(g.browserAccess(s, []discovery.Device{replacement}), quit) || !slices.Equal(s.Config.Devices, peers[:1]) {
		t.Fatal("Enter accepted the replacement instead of requiring a new choice")
	}
	if err := chooseDevices(s, peers, desk.Address); err != nil || len(s.Config.Devices) != 0 || deviceAnswer(s, peers) != desk.Address {
		t.Fatal("an explicitly entered IPv4 must stay manual even when the peer is visible")
	}
}

func TestChangedServerAddressCannotTransferLocalAccess(t *testing.T) {
	desk := discovery.Device{Name: "desk", Address: "100.64.0.2", ID: "desk-id"}
	tablet := discovery.Device{Name: "tablet", Address: "100.64.0.3", ID: "tablet-id"}
	peers := []discovery.Device{desk, tablet}
	for _, backups := range []bool{true, false} {
		s := &base.Setup{Address: "100.64.0.1"}
		if err := chooseDevices(s, peers, "desk,tablet"); err != nil {
			t.Fatal(err)
		}
		if backups {
			s.Config.AdminIPs = append(s.Config.AdminIPs, s.Address)
		}
		s.Address = desk.Address
		if deviceAnswer(s, peers[1:]) != "" {
			t.Fatal("stale peer became a local default")
		}
		if err := chooseDevices(s, peers[1:], "tablet"); err != nil ||
			!slices.Equal(s.Config.AdminIPs, []string{tablet.Address}) || s.Config.AccessHost != s.Address {
			t.Fatal("Server must neither inherit browser access nor leave its own IP in the device list")
		}
	}
}

func TestCorrectOnlyOneDeviceAtATime(t *testing.T) {
	peers := []discovery.Device{
		{Name: "fern", ID: "private-fern", Address: "100.64.0.21"},
		{Name: "kite", ID: "private-kite", Address: "100.64.0.22"},
	}
	for _, tc := range []struct{ answer, want string }{
		{"1,3\n2\n", "fern, kite"}, {"1,fern,2\n-\n", "fern, kite"},
		{"1,,2\n-\n", "fern, kite"}, {"1,wrong\nb\n2\n", "kite"},
		{"1,100.64.0.1\n2\n", "fern, kite"}, {"1,192.0.2.1\n2\n", "fern, kite"},
		{"1,wrong\n1,2\n2\n", "fern, kite"},
	} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44}
		g := newGuide(t.Context(), strings.NewReader(tc.answer), p, p, options{})
		s := &base.Setup{Address: "100.64.0.1"}
		if err := g.browserAccess(s, peers); err != nil || deviceAnswer(s, peers) != tc.want ||
			strings.Count(out.String(), "Choice 2 of ") != 1 || !strings.Contains(out.String(), "Replacement device") ||
			strings.Contains(out.String(), "private-") {
			t.Fatalf("unexpected correction: %v %s", err, out.String())
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 44}
	g := newGuide(t.Context(), strings.NewReader("1,wrong\nq\n"), p, p, options{})
	s := &base.Setup{Address: "100.64.0.1"}
	if err := g.browserAccess(s, peers); !errors.Is(err, quit) || len(s.Config.AdminIPs) != 0 {
		t.Fatal("cancel saved a partial selection")
	}
}

func TestLongDeviceListsPreservePairingAndReadingOrder(t *testing.T) {
	choices := []string{"fern  100.64.0.1", "kite  100.64.0.2", "lake  100.64.0.3", "moss  100.64.0.4", "wave  100.64.0.5"}
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width}
		lines := append(append([]string{"Sign-in and API access by IP"}, choices...), "Status only")
		p.setupLines(lines)
		if strings.Join(strings.Fields(out.String()), " ") != strings.Join(strings.Fields(strings.Join(lines, " ")), " ") {
			t.Fatal("unexpected order or missing names", out.String())
		}
		for _, row := range strings.Split(out.String(), "\n") {
			if len(row) > width {
				t.Fatalf("line too wide at %d: %q", width, row)
			}
		}
		if width >= 44 && strings.Count(out.String(), "\n") >= len(lines) {
			t.Fatal("short names should share a row", out.String())
		}
	}
}

func TestBrowserAccessWithoutAnInventory(t *testing.T) {
	s := &base.Setup{Address: "100.64.0.1"}
	var out bytes.Buffer
	p := printer{out: &out, width: 44}
	g := newGuide(t.Context(), strings.NewReader("desk\n100.64.0.2\n"), p, p, options{})
	if err := g.browserAccess(s, nil); err != nil || !strings.Contains(out.String(), "IPv4") ||
		strings.Contains(out.String(), "listed device") ||
		len(s.Config.Devices) != 0 || deviceAnswer(s, nil) != "100.64.0.2" {
		t.Fatal("when peer data is unavailable, require an explicit address and leave it unbound")
	}
	for answer, want := range map[string]error{"b": back, "q": quit} {
		g := newGuide(t.Context(), strings.NewReader(answer+"\n"), p, p, options{})
		if !errors.Is(g.browserAccess(s, nil), want) || deviceAnswer(s, nil) != "100.64.0.2" {
			t.Fatal("navigation changed a saved manual address")
		}
	}
	s.Config = base.Config{AdminAccess: base.Loopback}
	if deviceAnswer(s, nil) != base.Loopback {
		t.Fatal("an isolated listener must remain an explicit choice")
	}
}

func TestCorrectAnAddressWithoutPromotingAStatusPeer(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			s := &base.Setup{Address: "100.64.0.1", Config: base.Config{AgentIPs: []string{"100.64.0.4"}}}
			var out, diag bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			input := "100.64.0.2,100.64.0.0/10\n100.64.0.4\n100.64.0.2\n100.64.0.3\n"
			g := newGuide(t.Context(), strings.NewReader(input), p, printer{out: &diag, width: width}, options{verbose: verbose})
			if err := g.browserAccess(s, nil); err != nil {
				t.Fatal(err)
			}
			corrections := strings.Join(strings.Fields(diag.String()), " ")
			for _, text := range []string{"without a network prefix", "status access only", "already selected this device"} {
				if !strings.Contains(corrections, text) {
					t.Fatal(width, verbose, diag.String())
				}
			}
			if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Verify manual IPs") ||
				strings.Count(corrections, "Choice 2 of 2") != 3 ||
				!slices.Equal(s.Config.AdminIPs, []string{"100.64.0.2", "100.64.0.3"}) ||
				!slices.Equal(s.Config.AgentIPs, []string{"100.64.0.4"}) || len(s.Config.Devices) != 0 {
				t.Fatal(s.Config, out.String(), diag.String())
			}
		}
	}
}
