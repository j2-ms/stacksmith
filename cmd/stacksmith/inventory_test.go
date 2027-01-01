package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func TestLocalExportCompatibilityAndLostOutput(t *testing.T) {
	for _, code := range []int{0, 2} {
		s := discovery.Snapshot{OS: "linux", Host: "empty", Docker: code == 0, Role: "unknown"}
		inv := fleet.LocalExport(s, code == 2)
		for _, coverage := range []bool{false, true} {
			o := options{args: []string{"export"}, asJSON: true, coverage: coverage}
			var out, diag bytes.Buffer
			p, d := printer{out: &out}, printer{out: &diag}
			if p.inventoryResult(inv, o, code, d) != code || diag.Len() != 0 || !json.Valid(out.Bytes()) {
				t.Fatal(out.String(), diag.String())
			}
			if coverage {
				var report fleet.Proposal
				if json.Unmarshal(out.Bytes(), &report) != nil || report.Inventory != nil || report.Observation == nil || report.Coverage.Issue == "" {
					t.Fatal(out.String())
				}
			} else if out.String() != "{\"schemaVersion\":1,\"hosts\":{\"empty\":{\"address\":\"empty\",\"role\":\"unknown\"}}}\n" {
				t.Fatal(out.String())
			}
			p.out = disconnectedDisplay{}
			if p.inventoryResult(inv, o, code, d) != 1 || diag.Len() != 0 {
				t.Fatal("successful incomplete export")
			}
			o.asJSON = false
			if p.inventoryResult(inv, o, code, d) != 1 || !strings.Contains(diag.String(), "Keep the original file") {
				t.Fatal(diag.String())
			}
		}
	}
}

const privateFleet = "schemaVersion: 1\nhosts:\n  alpha: {address: ops@node.example, role: agent, applications: [mail, db]}\n  beta: {address: admin@server.example, role: server, applications: [keep]}\n"

func TestOfflineInventoryCheckAndHelp(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const path = "my private fleet.yml"
	if err := os.WriteFile(path, []byte(privateFleet), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"inventory", "--help"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	for _, part := range []string{"schemaVersion: 1\nhosts:\n  compute:\n    address: operator@compute.example\n    role: agent", "--host", "inventory check --inventory fleet.yml"} {
		if !strings.Contains(out.String(), part) {
			t.Fatal(part, out.String())
		}
	}
	for _, flag := range []string{"--verbose", "--json"} {
		out.Reset()
		if code := execute(t.Context(), []string{"inventory", "check", "--inventory", path, flag}, &out, &diag); code != 0 || diag.Len() != 0 {
			t.Fatal(code, out.String(), diag.String())
		}
		if flag == "--json" {
			var inv fleet.Inventory
			if json.Unmarshal(out.Bytes(), &inv) != nil || inv.Validate() != nil || inv.Hosts["alpha"].Address != "ops@node.example" || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
				t.Fatal(out.String())
			}
		} else if !strings.Contains(out.String(), "No connections made") || !strings.Contains(out.String(), "ops@node.example") || !strings.Contains(out.String(), path) {
			t.Fatal(out.String())
		}
	}
	for _, name := range []string{"missing file.yml", "bad file.yml"} {
		if name == "bad file.yml" {
			if err := os.WriteFile(name, []byte("refuse: PRIVATE\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		out.Reset()
		diag.Reset()
		code := execute(t.Context(), []string{"status", "--host", "alpha", "--inventory", name}, &out, &diag)
		if code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), name) || !strings.Contains(diag.String(), "inventory --help") ||
			strings.Contains(diag.String(), "PRIVATE") || strings.Contains(diag.String(), "start local ssh") {
			t.Fatal(code, out.String(), diag.String())
		}
	}
	for _, bad := range []string{
		"inventory --fleet", "inventory check --fleet", "inventory check --host alpha", "inventory check --coverage",
		"inventory check --plan", "plan inventory check", "status --fleet --coverage", "--coverage --host alpha",
		"--coverage", "export --coverage --coverage", "inventory check extra", "inventory apply",
	} {
		if _, err := parse(strings.Fields(bad)); err == nil {
			t.Fatal("accepted invalid scope", bad)
		}
	}
}

func TestInventoryExportRoundTripAndCoverage(t *testing.T) {
	useSyntheticSSH(t)
	const path = "my private fleet.yml"
	if err := os.WriteFile(path, []byte(privateFleet), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STACKSMITH_TEST_SSH_COMMAND", "/usr/local/bin/stacksmith export --json")
	alpha := "{\"schemaVersion\":1,\"hosts\":{\"alpha\":{\"address\":\"alpha\",\"role\":\"agent\",\"applications\":[\"new\",\"db\"],\"partialExport\":true,\"private\":\"PRIVATE\"}}}"
	beta := "{\"schemaVersion\":1,\"hosts\":{\"beta\":{\"address\":\"beta\",\"role\":\"server\",\"applications\":[\"docs\"]}}}"
	for _, tc := range []struct {
		name                     string
		scope                    []string
		partial, wrapped, asJSON bool
	}{
		{"selected", []string{"--host", "alpha"}, false, false, true},
		{"selected with coverage", []string{"--host", "alpha"}, true, true, false},
		{"mixed fleet", []string{"--fleet"}, true, true, true},
		{"complete fleet", []string{"--fleet"}, false, true, true},
		{"v1 partial", []string{"--fleet"}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, prefix := 0, "0"
			if tc.partial {
				code, prefix = 2, "2"
			}
			t.Setenv("STACKSMITH_TEST_ROW_ops@node.example", prefix+alpha)
			whole := tc.scope[0] == "--fleet"
			if whole {
				t.Setenv("STACKSMITH_TEST_ROW_admin@server.example", "0"+beta)
			}
			args := append([]string{"export", "--inventory", path}, tc.scope...)
			if tc.wrapped {
				args = append(args, "--coverage")
			}
			if tc.asJSON {
				args = append(args, "--json")
			}
			var out, diag bytes.Buffer
			if exit := execute(t.Context(), args, &out, &diag); exit != code || !json.Valid(out.Bytes()) ||
				strings.Contains(out.String()+diag.String(), "PRIVATE") || strings.Contains(out.String(), "partialExport") ||
				tc.asJSON && (diag.Len() != 0 || bytes.Count(out.Bytes(), []byte{'\n'}) != 1) {
				t.Fatal(args, exit, out.String(), diag.String())
			}
			if !tc.asJSON && (!strings.Contains(diag.String(), "Check coverage on alpha") || !strings.Contains(diag.String(), "mail") ||
				!whole && !strings.Contains(diag.String(), "Kept without checking: beta")) {
				t.Fatal(diag.String())
			}
			var inv fleet.Inventory
			if tc.wrapped {
				var report fleet.Proposal
				if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.SchemaVersion != 1 || report.Inventory == nil || report.Observation != nil {
					t.Fatal(out.String(), err)
				}
				c := report.Coverage
				if c.Issue != "" || whole && (c.Scope != "fleet" || len(c.Unselected) != 0 || !slices.Equal(c.Selected, []string{"alpha", "beta"})) ||
					!whole && (c.Scope != "host" || !slices.Equal(c.Selected, []string{"alpha"}) || !slices.Equal(c.Unselected, []string{"beta"})) ||
					tc.partial && (!slices.Equal(c.Partial, []string{"alpha"}) || !slices.Equal(c.RetainedApplications["alpha"], []string{"mail"})) ||
					!tc.partial && (len(c.Partial) != 0 || len(c.RetainedApplications) != 0) {
					t.Fatal(c)
				}
				inv = *report.Inventory
			} else if json.Unmarshal(out.Bytes(), &inv) != nil || bytes.Contains(out.Bytes(), []byte("coverage")) {
				t.Fatal(out.String())
			}
			apps := []string{"db", "new"}
			if tc.partial {
				apps = []string{"db", "mail", "new"}
			}
			other := "keep"
			if whole {
				other = "docs"
			}
			if inv.Validate() != nil || inv.Hosts["alpha"].Address != "ops@node.example" || inv.Hosts["beta"].Address != "admin@server.example" ||
				!slices.Equal(inv.Hosts["alpha"].Applications, apps) || !slices.Equal(inv.Hosts["beta"].Applications, []string{other}) {
				t.Fatal(inv)
			}
			proposal, _ := json.Marshal(inv)
			if err := os.WriteFile("new proposal.json", proposal, 0600); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			diag.Reset()
			if exit := execute(t.Context(), []string{"inventory", "check", "--inventory", "new proposal.json", "--json"}, &out, &diag); exit != 0 || diag.Len() != 0 || !bytes.Equal(bytes.TrimSpace(out.Bytes()), proposal) {
				t.Fatal(exit, out.String(), diag.String())
			}
			if saved, err := os.ReadFile(path); err != nil || string(saved) != privateFleet {
				t.Fatal("inventory changed")
			}
		})
	}
	t.Setenv("STACKSMITH_TEST_ROW_admin@server.example", "0"+beta)
	for _, tc := range []struct{ prefix, old, new, want string }{
		{"0", "agent", "server", "role differs"},
		{"0", "agent", "unknown", "Role unknown"},
		{"2", "agent", "unknown", "Role unknown"},
		{"0", "alpha", "PRIVATE", "hostname differs"},
	} {
		t.Setenv("STACKSMITH_TEST_ROW_ops@node.example", tc.prefix+strings.Replace(alpha, tc.old, tc.new, 1))
		var out, diag bytes.Buffer
		exit := execute(t.Context(), []string{"export", "--fleet", "--inventory", path, "--coverage", "--json"}, &out, &diag)
		var rows []fleet.Result
		if exit != 1 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 2 || rows[0].Output != nil ||
			!strings.Contains(rows[0].Error, tc.want) || rows[1].Code != 0 || strings.Contains(out.String(), "PRIVATE") {
			t.Fatal(exit, out.String(), diag.String())
		}
	}
}

func TestCanceledExportNeverProducesAnInventory(t *testing.T) {
	useSyntheticSSH(t)
	if err := os.WriteFile("fleet.yml", []byte(privateFleet), 0600); err != nil {
		t.Fatal(err)
	}
	for _, asJSON := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		ctx = progress.With(ctx, func(phase string) {
			if strings.HasPrefix(phase, "Running export over SSH") {
				calls++
				cancel()
			}
		})
		args := []string{"export", "--fleet", "--coverage"}
		if asJSON {
			args = append(args, "--json")
		}
		var out, diag bytes.Buffer
		code := execute(ctx, args, &out, &diag)
		cancel()
		if calls != 1 || code != 1 || !asJSON && (out.Len() != 0 || !strings.Contains(diag.String(), "Interrupted") || !strings.Contains(diag.String(), "beta")) ||
			asJSON && (diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") || strings.Contains(out.String(), "hosts")) {
			t.Fatal(calls, code, out.String(), diag.String())
		}
	}
}
