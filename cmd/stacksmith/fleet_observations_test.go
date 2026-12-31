package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

func TestFleetReadAndHealthAreIndependent(t *testing.T) {
	for _, cmd := range []string{"status", "discover", "doctor", "verify", "brief"} {
		t.Run(cmd, func(t *testing.T) {
			var rows []fleet.Result
			for _, name := range []string{"alpha", "blind", "exposed", "lost", "problem"} {
				row := fleet.Result{Name: name, Role: "server"}
				s := discovery.Snapshot{
					SchemaVersion: 1, OS: "linux", Host: name, Role: "server", Docker: true,
					Tailscale: discovery.Tailscale{Known: true, Connected: true, IPs: []string{"100.64.0.1"}},
					Containers: []discovery.Container{
						{Name: "portainer", Kind: "portainer", State: "running", AgentSecret: true, Owner: "stacksmith"},
						{Name: "worker", Kind: "other", State: "exited", Project: "queue", Owner: "compose"},
					},
				}
				switch name {
				case "blind":
					s.Docker, s.Containers, s.Role, s.Issues = false, []discovery.Container{}, "unknown", []string{"docker.unavailable"}
					row.Code = 2
				case "exposed":
					s.Tailscale.AgentFunnel = true
				case "lost":
					row.Code, row.Error = 1, "Unable to connect."
					rows = append(rows, row)
					continue
				case "problem":
					s.Containers[1].Privileged = true
				}
				var value any = s
				if cmd == "doctor" || cmd == "verify" || cmd == "brief" {
					r := observedReport(s, false)
					value = r
					if name != "alpha" {
						row.Code = 2
					}
					if cmd == "brief" {
						b := summarize(s, r.Findings)
						b.ObservedAt = time.Date(2026, 12, 31, 4, 0, 0, len(rows), time.UTC)
						value = b
					}
				}
				row.Output, _ = json.Marshal(value)
				rows = append(rows, row)
			}
			before, _ := json.Marshal(rows)
			for _, width := range []int{20, 44, 80} {
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				o := options{args: []string{cmd}, all: true, inventory: "checked fleet.yml"}
				p.render(rows, o, 1)
				text := strings.Join(strings.Fields(out.String()), " ")
				totals := "1 failed, 3 partial, 1 succeeded"
				if cmd == "status" || cmd == "discover" {
					totals = "1 failed, 1 partial, 3 succeeded"
				}
				rest := text
				for _, part := range []string{"Requests - " + totals, "Needs attention - exposed, problem", "lost - Failed", "exposed - ", "problem - ", "blind - ", "Docker inventory unavailable", "alpha - ", "--verbose"} {
					var found bool
					_, rest, found = strings.Cut(rest, part)
					if !found {
						t.Fatalf("%d columns, missing or misplaced %q: %s", width, part, out.String())
					}
				}
				if strings.Contains(text, "0 containers seen") || strings.Contains(text, "checks omitted") || strings.Contains(text, "sudo ") ||
					strings.Contains(text, "blind - server") || strings.Contains(out.String(), "\nstacksmith ") {
					t.Fatal(out.String())
				}
				if strings.Contains(text, "owner compose - project queue") != (cmd == "discover") || strings.Contains(text, "Host checks only") != (cmd == "verify") {
					t.Fatal(out.String())
				}
				if cmd == "brief" {
					if strings.Contains(text, "worker") || strings.Contains(text, "100.64.") || strings.Contains(text, "queue") ||
						!strings.Contains(text, "Keep this report private") || strings.Count(text, "2026-12-31T04:00:00Z") != 1 {
						t.Fatal(out.String())
					}
				} else if !strings.Contains(text, "Funnel is enabled") || !strings.Contains(text, "Privileged mode") {
					t.Fatal(out.String())
				}
				if cmd == "status" || cmd == "discover" {
					if !strings.Contains(text, "2 containers seen, 1 running") || !strings.Contains(text, "Role unknown. Expected server.") {
						t.Fatal(out.String())
					}
				}
			}
			if after, _ := json.Marshal(rows); !bytes.Equal(before, after) {
				t.Fatal("rendering changed JSON rows")
			}
		})
	}
}

func TestFleetSharesOnlyEquivalentMaintenance(t *testing.T) {
	for _, different := range []bool{false, true} {
		var rows []fleet.Result
		for _, name := range []string{"alpha", "beta"} {
			s := discovery.Snapshot{
				SchemaVersion: 1, Host: name, OS: "linux", Role: "server", Docker: true, Containers: []discovery.Container{},
				Maintenance: discovery.Maintenance{Installed: true, TimerKnown: true, TimerState: "active", TimerFileState: "enabled", Enabled: true, Active: true,
					ServiceResult: "success", ServiceState: "inactive", NextRunKnown: true, NextRun: "2027-01-01T01:00:00Z"},
			}
			if different && name == "beta" {
				s.Maintenance.NextRun = "2027-01-01T02:00:00Z"
			}
			data, _ := json.Marshal(s)
			rows = append(rows, fleet.Result{Name: name, Role: s.Role, Output: data})
		}
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			(printer{out: &out, width: 80, ascii: true}).fleet(rows, options{args: []string{"status"}, all: true, verbose: verbose})
			text := out.String()
			if (strings.Count(text, "Maintenance timer at boot") == 1) != (!different && !verbose) ||
				strings.Contains(text, "02:00:00 UTC") != different || !strings.Contains(text, "01:00:00 UTC") {
				t.Fatal(out.String())
			}
		}
	}
}

func TestInterruptedInspectionKeepsTheOriginalSelection(t *testing.T) {
	inv := fleet.Inventory{Hosts: map[string]fleet.Host{
		"alpha": {Role: "server", Address: "ops@alpha"}, "beta": {Role: "server", Address: "ops@beta"}, "gamma": {Role: "server", Address: "ops@gamma"},
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rows, code, err := inspectFleet(ctx, inv, "", func(_ context.Context, address string) (discovery.Snapshot, error) {
		if address != "ops@alpha" {
			t.Fatalf("unexpected call to %s", address)
		}
		cancel()
		return fixtureObservation(address)
	})
	if !errors.Is(err, context.Canceled) || code != 1 || len(rows) != 3 || rows[1].Error != fleet.NotStarted || rows[2].Error != fleet.NotStarted {
		t.Fatal(rows, code, err)
	}
	var out bytes.Buffer
	(printer{out: &out, width: 80, ascii: true}).interruptedFleet(rows, options{args: []string{"inspect"}, all: true, inventory: "fleet.yml"})
	text := out.String()
	if !strings.Contains(text, "Not checked - beta, gamma") || !strings.Contains(text, "alpha - Partial inspection") ||
		strings.Contains(out.String(), "\nstacksmith ") || strings.Contains(text, "all 1 hosts") || strings.Contains(text, "ops@") {
		t.Fatal(text)
	}
}

func TestExportAdviceDoesNotAlterTheProposal(t *testing.T) {
	for _, tc := range []struct {
		role, host string
		code       int
		want       string
	}{
		{"server", "", 0, ""}, {"unknown", "", 0, "Role unknown"}, {"agent", "alpha", 0, "only the selected host"}, {"agent", "", 2, "Partial export (exit 2)"},
	} {
		inv := fleet.Inventory{SchemaVersion: 1, Hosts: map[string]fleet.Host{"alpha": {Role: tc.role, Address: "private@alpha"}}}
		before, _ := json.Marshal(inv)
		var diag bytes.Buffer
		(printer{out: &diag, width: 80, ascii: true}).exportAdvice(inv, options{args: []string{"export"}, host: tc.host}, tc.code)
		if (diag.Len() == 0) != (tc.want == "") || !strings.Contains(diag.String(), tc.want) || strings.Contains(diag.String(), "private@alpha") {
			t.Fatal(tc, diag.String())
		}
		if after, _ := json.Marshal(inv); !bytes.Equal(before, after) {
			t.Fatal("proposal changed")
		}
	}
}
