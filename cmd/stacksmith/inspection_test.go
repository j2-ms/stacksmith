package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

func TestAdviceStopsAtLastConfirmedStep(t *testing.T) {
	// An isolated PATH prevents even a successful lookup of a real client.
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	for name, content := range map[string]string{
		"fleet.yml": "schemaVersion: 1\nhosts:\n  probe: {address: operator@compute, role: agent}\n",
		"bad.yml":   "private: do-not-echo\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		request, diagnosis, usage string
		row                       bool
	}{
		{"inspect", "expected a destination", "inspect", false},
		{"inspect invalid@host:22", "expected a destination", "inspect", false},
		{"inspect operator@compute --host probe", "single SSH destination", "inspect", false},
		{"inspect --host probe --inventory missing.yml", "missing.yml", "", false},
		{"inspect --fleet --inventory bad.yml", "bad.yml", "", false},
		{"inspect --host absent", "fleet.yml", "", false},
		{"apply --plan short", "full 64-character plan ID", "apply", false},
		{"apply --host probe --inventory missing.yml", "expected apply --plan", "apply", false},
		{"apply --plan " + id + " --host probe --inventory missing.yml", "missing.yml", "", false},
		{"inspect operator@compute", "start local tailscale", "", false},
		{"doctor operator@compute", "start local tailscale", "", false},
		{"inspect --fleet", "start local tailscale", "", true},
		{"apply --plan " + id + " --host probe", "start local ssh", "", true},
	} {
		t.Run(tc.request, func(t *testing.T) {
			for _, asJSON := range []bool{false, true} {
				args := strings.Fields(tc.request)
				if asJSON {
					args = append(args, "--json")
				}
				var out, diag bytes.Buffer
				if code := execute(t.Context(), args, &out, &diag); code != 1 {
					t.Fatalf("exit %d: %s %s", code, out.String(), diag.String())
				}
				message := diag.String()
				switch {
				case asJSON:
					if diag.Len() != 0 || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
						t.Fatal(out.String(), diag.String())
					}
					if tc.row {
						var rows []fleet.Result
						if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].Code != 1 || rows[0].Output != nil {
							t.Fatal(out.String())
						}
						message = rows[0].Error
					} else {
						var failure struct {
							SchemaVersion int
							Error         struct{ Code, Message string }
						}
						if json.Unmarshal(out.Bytes(), &failure) != nil || failure.SchemaVersion != 1 || failure.Error.Code != "operation.failed" {
							t.Fatal(out.String())
						}
						message = failure.Error.Message
					}
				case tc.row:
					if diag.Len() != 0 {
						t.Fatal(diag.String())
					}
					message = out.String()
				default:
					if out.Len() != 0 {
						t.Fatal(out.String())
					}
					if tc.usage != "" && !strings.Contains(message, "\nstacksmith "+tc.usage+" --help\n") {
						t.Fatal(message)
					}
				}
				if !strings.Contains(message, tc.diagnosis) {
					t.Fatalf("missing %q in %q", tc.diagnosis, message)
				}
				for _, wrong := range []string{"Python", "Tailscale SSH", "receipt", "uncertain", "journal", "do-not-echo", id, "\x1b"} {
					if strings.Contains(message, wrong) {
						t.Fatalf("unexpected %q in %q", wrong, message)
					}
				}
			}
		})
	}
}

func TestRecoveryAdviceDependsOnConfirmedStep(t *testing.T) {
	for _, tc := range []struct {
		command     string
		err         error
		want, avoid string
	}{
		{"rollout approve", errors.New("expected the full current batch approval ID"), "rollout approve --help", "pending host"},
		{"rollout approve", fmt.Errorf("lost response. %w", errRolloutPending), "rollout status --inventory fleet.yml", "--help"},
		{"update cli", errors.New("use a stable tag"), "update cli --help", "Sigstore"},
		{"update cli", fmt.Errorf("%w v0.3.0. Stop and check Sigstore access", cliupdate.ErrVerification), "Sigstore access", "--help"},
	} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44}
		p.failure(options{args: strings.Fields(tc.command), inventory: "fleet.yml"}, tc.err)
		if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.avoid) {
			t.Fatalf("%s: %s", tc.command, out.String())
		}
	}
}

func TestInspectionSuppressesUntrustedDiagnostics(t *testing.T) {
	inv := fleet.Inventory{Hosts: map[string]fleet.Host{"probe": {Address: "operator@compute"}}}
	rows, code, err := inspectFleet(t.Context(), inv, "probe", func(context.Context, string) (discovery.Snapshot, error) {
		return discovery.Snapshot{}, errors.New("private\n\x1b[32muntrusted")
	})
	if err != nil || code != 1 || len(rows) != 1 || rows[0].Error == "" || strings.Contains(rows[0].Error, "private") {
		t.Fatal(rows, code, err)
	}
	for _, path := range []string{"private\nname", "https://private.example/path", "private\x1b[32m"} {
		msg := (inventoryError{"Inventory unavailable", path}).Error()
		if strings.Contains(msg, "private") || !strings.Contains(msg, "--inventory") {
			t.Fatal(msg)
		}
	}
}

func TestInteractiveCommandsRejectConflictingScopeAndChangeOptions(t *testing.T) {
	for _, command := range []string{
		"resume --inventory private.yml", "resume --fleet", "resume --plan", "resume --host alpha", "resume --json",
		"catalog --plan", "catalog --fleet", "catalog --host alpha", "catalog --inventory private.yml",
		"inspect operator@alias --fleet", "inspect operator@alias --host alpha", "inspect --host alpha --fleet",
		"inspect --inventory private.yml", "inspect --plan", "status --inventory private.yml",
	} {
		if _, err := parse(strings.Fields(command)); err == nil {
			t.Errorf("accepted %q", command)
		}
	}
}

func TestPlainCommandsDoNotEnterInteractiveTasks(t *testing.T) {
	for _, command := range []string{
		"status", "doctor", "inspect operator@alias", "inspect --fleet", "catalog list",
		"inspect operator@alias --verbose", "inspect --host alpha --verbose", "inspect --fleet --verbose",
		"work", "work removal", "uninstall cli --plan",
	} {
		o, err := parse(strings.Fields(command))
		if err != nil || o.guidedTask() {
			t.Fatalf("expected a single result for %q: %v", command, err)
		}
	}
}

func TestEmptyCatalogueUsesSelectedCheckout(t *testing.T) {
	root := t.TempDir()
	for _, workstation := range []bool{false, true} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44}
		g := newGuide(t.Context(), strings.NewReader(root+"\n\n"), p, p, options{})
		reads := 0
		g.run = func(_ context.Context, o options) (any, int, error) {
			reads++
			if !slices.Equal(o.args, []string{"catalog", "list"}) || !slices.Equal(o.roots, []string{root}) || o.all || o.host != "" {
				t.Fatal("unexpected catalogue scope", o)
			}
			return []catalog.Entry{}, 0, nil
		}
		if exit := startGuideTask(t, g, "catalog", workstation); exit != 0 || reads != 1 ||
			!strings.Contains(out.String(), "0 apps") || strings.Contains(out.String(), "Number for inputs") {
			t.Fatal(exit, reads, out.String())
		}
	}
}

func TestBriefAndDoctorReportAvailableEvidence(t *testing.T) {
	check := discovery.Finding{Status: "failed", ID: "container.health", Resource: "web"}
	for _, tc := range []struct {
		result               any
		command, want, avoid string
	}{
		{report{Host: "local", Findings: []discovery.Finding{check}}, "doctor", "container.health", "stacksmith doctor --verbose"},
		{brief{Checks: map[string]map[string]int{"failed": {"container.health": 3}}}, "brief --verbose", "failed 3 container.health", "stacksmith brief"},
		{brief{}, "brief", "Health summary", "container.health"},
	} {
		o, err := parse(strings.Fields(tc.command))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		(printer{out: &out, width: 44}).render(tc.result, o, 0)
		if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.avoid) {
			t.Fatal(tc.command, out.String())
		}
	}
}
