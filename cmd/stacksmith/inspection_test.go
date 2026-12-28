package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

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

func TestInspectionMenuKeepsOnlyTheSelectedDestination(t *testing.T) {
	const destination = "operator@alias"
	for _, workstation := range []bool{false, true} {
		choice := "10"
		if workstation {
			choice = "1"
		}
		for _, width := range []int{44, 80} {
			for _, tc := range []struct {
				input       string
				calls, exit int
			}{
				{"r\nq\n", 2, 0}, {"oops\nr\nq\n", 2, 0}, {"b\nq\n", 1, 0},
				{"\nq\n", 1, 0}, {"q\n", 1, 0}, {"", 1, 1}, {"r", 1, 1},
			} {
				var out, diag bytes.Buffer
				g := guide{
					ctx: t.Context(), input: bufio.NewReader(strings.NewReader(choice + "\n" + destination + "\n" + tc.input)),
					p:    printer{out: &out, width: width, executable: func() string { return "./stacksmith" }},
					diag: printer{out: &diag, width: width},
				}
				calls := 0
				g.run = func(_ context.Context, o options) (any, int, error) {
					calls++
					switch {
					case calls == 1 && slices.Equal(o.args, []string{"inspect", destination}):
						return discovery.Snapshot{Host: "reported", OS: "linux"}, 2, nil
					case calls == 2 && slices.Equal(o.args, []string{"doctor", destination}):
						return report{Host: "reported"}, 2, nil
					default:
						t.Fatalf("unexpected call %d: %v", calls, o.args)
						return nil, 1, nil
					}
				}
				exit := g.home(workstation)
				if calls != tc.calls || exit != tc.exit {
					t.Fatal(tc, calls, exit, out.String(), diag.String())
				}
				for _, want := range []string{"Reported hostname reported", "Check journals directly on " + destination,
					"Review remote findings (shell command)", "\n./stacksmith doctor " + destination + "\n", "Menu\nr Review findings for " + destination} {
					if !strings.Contains(out.String(), want) {
						t.Fatalf("missing %q in %q", want, out.String())
					}
				}
				if strings.Contains(out.String(), "doctor reported") || (!workstation && !strings.Contains(out.String(), "Check local health and access")) {
					t.Fatal(out.String())
				}
			}
		}
	}
}
