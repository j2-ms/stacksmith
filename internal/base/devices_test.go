package base

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"go.yaml.in/yaml/v3"
)

func TestBrowserBindingsStayPrivateAndRevalidate(t *testing.T) {
	const local = "100.64.0.1"
	desk := discovery.Device{Name: "desk", Address: "100.64.0.2", ID: "private-desk-id"}
	tablet := discovery.Device{Name: "tablet", Address: "100.64.0.3", ID: "private-tablet-id"}
	cfg := Config{
		Server: "admin.studio.test", Email: "ops@studio.test",
		AdminIPs: []string{desk.Address, tablet.Address, "100.64.0.4"}, AgentIPs: []string{"100.64.0.5"},
		Devices: []discovery.Device{desk, tablet},
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal("could not prepare the private settings")
	}
	saved, err := parse(raw, "server")
	if err != nil || !slices.Equal(saved.Devices, cfg.Devices) {
		t.Fatal("private settings must preserve both complete device bindings")
	}
	if err := saved.matchDevices([]discovery.Device{tablet, desk}); err != nil {
		t.Fatal("manual addresses and the order of the peer list must not require a new decision")
	}
	for _, peers := range [][]discovery.Device{
		nil, {desk},
		{desk, {Name: tablet.Name, Address: tablet.Address, ID: "private-replacement"}},
		{desk, {Name: "renamed", Address: tablet.Address, ID: tablet.ID}},
		{desk, {Name: tablet.Name, Address: "100.64.0.7", ID: tablet.ID}},
	} {
		err := saved.matchDevices(peers)
		if !errors.Is(err, ErrDevicesChanged) || strings.Contains(err.Error(), "private-") {
			t.Fatal("a missing or changed mapping must require a new choice without exposing identities")
		}
	}
	for _, legacy := range []Config{{AdminIPs: []string{desk.Address}}, {AdminAccess: Loopback}} {
		if legacy.CheckAccess() != nil || legacy.matchDevices(nil) != nil {
			t.Fatal("manual and isolated access must remain usable without a peer list")
		}
	}
	env := saved.managementEnv(local)
	if !slices.Contains(env, "PORTAINER_ADMIN_RANGES=100.64.0.2,100.64.0.3,100.64.0.4") ||
		!slices.Contains(env, "PORTAINER_STATUS_RANGES=100.64.0.1,100.64.0.5,100.64.0.2,100.64.0.3,100.64.0.4") {
		t.Fatal("the status-only peer or local host gained unexpected management access")
	}
	public, err := json.Marshal(Setup{Config: saved})
	if err != nil || strings.Contains(string(public)+strings.Join(env, "\n")+strings.Join(saved.AccessSummary(local), "\n"), "private-") {
		t.Fatal("a private device identity escaped into JSON, Compose or the access summary")
	}
}

func TestServerAddressIsPartOfTheDeviceDecision(t *testing.T) {
	cfg := Config{AccessHost: "100.64.0.1", AdminIPs: []string{"100.64.0.1", "100.64.0.2"}}
	if cfg.CheckAccess() != nil || cfg.verifyDevices(t.Context(), cfg.AccessHost) != nil ||
		!errors.Is(cfg.verifyDevices(t.Context(), "100.64.0.2"), ErrDevicesChanged) {
		t.Fatal("an address change must invalidate the earlier backup decision even for manual IPs")
	}
	cfg.Devices = []discovery.Device{{Name: "desk", ID: "desk-id", Address: cfg.AccessHost}}
	if cfg.CheckAccess() == nil {
		t.Fatal("a browser selection cannot be local")
	}
}

func TestBrowserBindingsRequireDistinctAdministratorAddresses(t *testing.T) {
	desk := discovery.Device{Name: "desk", Address: "100.64.0.2", ID: "private-desk-id"}
	cfg := Config{AdminIPs: []string{desk.Address, "100.64.0.3"}, AgentIPs: []string{"100.64.0.4"}}
	for _, invalid := range []discovery.Device{
		{Name: "desk", Address: "100.64.0.3", ID: "private-other"},
		{Name: "tablet", Address: "100.64.0.3", ID: desk.ID},
		{Name: "tablet", Address: desk.Address, ID: "private-other"},
		{Name: "tablet", Address: "100.64.0.4", ID: "private-other"},
		{Name: "tablet", Address: "100.64.0.5", ID: "private-other"},
		{Name: "tablet", Address: "100.64.0.3"},
		{Name: "unsafe\nname", Address: "100.64.0.3", ID: "private-other"},
	} {
		cfg.Devices = []discovery.Device{desk, invalid}
		if err := cfg.CheckAccess(); err == nil || strings.Contains(err.Error(), "private-") {
			t.Fatal("an invalid or ambiguous saved binding was accepted or exposed")
		}
	}
}

func TestBrowserCorrectionPreservesUnrelatedSettings(t *testing.T) {
	old := Config{Server: "admin.studio.test", Email: "ops@studio.test", AdminIPs: []string{"100.64.0.2"},
		Devices: []discovery.Device{{Name: "desk", Address: "100.64.0.2", ID: "old-id"}}, AgentIPs: []string{"100.64.0.3"}}
	raw, err := yaml.Marshal(old)
	if err != nil {
		t.Fatal("could not prepare the saved browser selection")
	}
	s := Setup{Config: old, saved: existingInputs{config: string(raw)}}
	s.Config.AdminIPs, s.Config.Devices = []string{"100.64.0.4"}, nil
	if s.checkCorrection(old) != nil || s.Config.Server != old.Server || s.Config.Email != old.Email ||
		!slices.Equal(s.Config.AgentIPs, old.AgentIPs) || !slices.Equal(s.Config.AdminIPs, []string{"100.64.0.4"}) || len(s.Config.Devices) != 0 {
		t.Fatal("manual correction must preserve unrelated settings and remove the stale binding")
	}
	s.Config.Email = "other@studio.test"
	if s.checkCorrection(old) == nil {
		t.Fatal("device correction must reject an unrelated email change")
	}
	s.Config.Email = old.Email
	s.saved.config = "# keep this comment\n" + string(raw)
	if s.checkCorrection(old) == nil {
		t.Fatal("automatic device correction must not rewrite custom settings")
	}
}
