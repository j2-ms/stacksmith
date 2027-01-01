package adopt

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestMaintenanceHistoryIsNotAnUpdater(t *testing.T) {
	s := discovery.Snapshot{Host: "worker", Docker: true, Maintenance: discovery.Maintenance{
		History: []string{"agent"}, TimerKnown: true, TimerState: "absent", ServiceState: "absent", NextRunKnown: true,
	}}
	missing := func(string) (Baseline, error) { return Baseline{}, os.ErrNotExist }
	if b := selectComponent(s, "maintenance"); b.Maintenance != nil {
		t.Fatal("retained records were offered for adoption")
	}
	if _, err := prepare(s, "maintenance", missing); err == nil {
		t.Fatal("adopted a retired updater")
	}
	m := discovery.Maintenance{Installed: true, ConfigKnown: true, TimerKnown: true, ScriptSHA256: "test", Enabled: true, Active: true}
	prior := func(string) (Baseline, error) {
		return Baseline{Host: s.Host, Component: "maintenance", Maintenance: &m}, nil
	}
	s.Maintenance = m
	s.Maintenance.TimerState = "active"
	s.Maintenance.TimerFileState = "enabled"
	s.Maintenance.NextRunKnown, s.Maintenance.NextRun = true, "2026-12-30T04:02:00Z"
	s.Maintenance.History = []string{"agent"}
	s.Maintenance.ServiceState, s.Maintenance.ServiceResult = "failed", "exit-code"
	if c, err := prepare(s, "maintenance", prior); err != nil || len(c.Items) != 0 {
		t.Fatalf("new observations broke an existing v1 baseline: %+v %v", c, err)
	}
}

func TestPartial(t *testing.T) {
	s := discovery.Snapshot{Host: "atlas", Docker: true, Containers: []discovery.Container{{Kind: "portainer", ID: "aa", State: "running"}, {Kind: "other", Owner: "unknown"}}, Issues: []string{"maintenance.timer-unknown"}}
	none := func(string) (Baseline, error) { return Baseline{}, os.ErrNotExist }
	c, err := prepare(s, "portainer", none)
	if err != nil || len(c.Items) != 1 || len(c.Items[0].Containers) != 1 || len(c.Impact.Restarts) != 0 {
		t.Fatal(c, err)
	}
	if _, err = prepare(s, "all", none); err == nil {
		t.Fatal("partial maintenance inventory accepted")
	}
	same := func(string) (Baseline, error) { return c.Items[0], nil }
	second, err := prepare(s, "portainer", same)
	if err != nil || len(second.Items) != 0 {
		t.Fatal("not idempotent")
	}
	if !strings.Contains(strings.Join(c.Impact.Review(), " "), "Save the current setup for comparison.") ||
		!strings.Contains(strings.Join(second.Impact.Review(), " "), "Existing portainer baseline matches.") {
		t.Fatal("review did not distinguish recording from comparison")
	}
	s.Containers[0].ID = "bb"
	if _, err = prepare(s, "portainer", same); err == nil {
		t.Fatal("overwrote drift")
	}
	s.Docker = false
	if _, err = prepare(s, "applications", none); err == nil {
		t.Fatal("incomplete inventory accepted")
	}
}

func TestReviewSeparatesNewAndMatchingBaselines(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", Docker: true, Containers: []discovery.Container{
		{Kind: "portainer"}, {Kind: "agent"}, {Kind: "traefik"}, {Kind: "other"},
	}}
	existing := func(k string) (Baseline, error) { return selectComponent(s, k), nil }
	c, err := prepare(s, "all", func(k string) (Baseline, error) {
		if k == "portainer" || k == "traefik" {
			return existing(k)
		}
		return Baseline{}, os.ErrNotExist
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := c.Impact.Review()
	if len(lines) != 3 || lines[0] != "Record agent and applications for comparison." ||
		lines[1] != "Saved baselines match for portainer and traefik." ||
		!strings.Contains(lines[2], "Existing owners keep control.") || len(c.Impact.Result()) != 0 {
		t.Fatal(lines)
	}
	data, err := json.Marshal(c)
	if err != nil || strings.Contains(string(data), "for comparison") ||
		!slices.Equal(c.Impact.Changes, []string{"Record agent baseline", "Record applications baseline"}) ||
		len(c.Impact.Preserves) != 3 || !slices.Equal(c.Impact.Preserves[1:], []string{"portainer baseline", "traefik baseline"}) {
		t.Fatal("the saved impact must identify each component separately", string(data), err)
	}
	s.Maintenance = discovery.Maintenance{Installed: true, ConfigKnown: true, TimerKnown: true, ScriptSHA256: "known"}
	same, err := prepare(s, "", existing)
	if err != nil || !slices.Equal(same.Impact.Result(), []string{
		"Saved baselines match for portainer, agent, traefik, maintenance and applications.",
	}) {
		t.Fatal(err, same.Impact.Result())
	}
}

func TestAllChecksBaselinesForComponentsNoLongerPresent(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", Docker: true, Containers: []discovery.Container{{Kind: "agent"}}}
	check := func(name string) (Baseline, error) {
		if name == "portainer" {
			return Baseline{Host: s.Host, Component: name, Containers: []discovery.Container{{Kind: name}}}, nil
		}
		return Baseline{}, os.ErrNotExist
	}
	if names, incomplete := Candidates(s); incomplete || len(names) != 1 || names[0] != "agent" {
		t.Fatal(names, incomplete)
	}
	if c, err := prepare(s, "all", check); err == nil || !strings.Contains(err.Error(), "portainer baseline differs") ||
		len(c.Impact.Review()) != 0 || len(c.Impact.Result()) != 0 {
		t.Fatal("missing Portainer must block the default review", err, c)
	}
	if c, err := prepare(s, "agent", check); err != nil || len(c.Items) != 1 || c.Items[0].Component != "agent" {
		t.Fatal("an explicit component stays independent", err, c)
	}
}
