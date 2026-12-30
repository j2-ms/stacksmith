package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func TestInspectionMenuKeepsOnlyTheSelectedDestination(t *testing.T) {
	const destination = "operator@alias"
	for _, workstation := range []bool{false, true} {
		choice := "10"
		if workstation {
			choice = "1"
		}
		for _, width := range []int{44, 80} {
			for _, tc := range []struct {
				input  string
				review bool
				exit   int
			}{
				{"r\nq\n", true, 0}, {"oops\nr\nq\n", true, 0}, {"d\nr\nd\n\nq\n", true, 0},
				{"b\nq\n", false, 0}, {"\nq\n", false, 0}, {"q\n", false, 0},
				{"", false, 1}, {"r", false, 1}, {"r\n", true, 1},
			} {
				var out, diag bytes.Buffer
				g := guide{
					ctx: t.Context(), input: bufio.NewReader(strings.NewReader(choice + "\n" + destination + "\n" + tc.input)),
					p:    printer{out: &out, width: width, guided: true},
					diag: printer{out: &diag, width: width},
				}
				calls := 0
				g.run = func(_ context.Context, o options) (any, int, error) {
					calls++
					if calls != 1 || !slices.Equal(o.args, []string{"inspect", destination}) {
						t.Fatalf("unexpected call %d: %v", calls, o.args)
					}
					return discovery.Snapshot{Host: "reported", OS: "linux", Arch: "amd64",
						Docker: true, Issues: []string{"remote.journals-unverified"}}, 2, nil
				}
				exit := g.home(workstation)
				if calls != 1 || exit != tc.exit {
					t.Fatal(tc, calls, exit, out.String(), diag.String())
				}
				for _, want := range []string{"Reported hostname reported", "Check journals directly on " + destination,
					"r Review findings for " + destination, "d Show inventory details"} {
					if !strings.Contains(out.String(), want) {
						t.Fatalf("missing %q in %q", want, out.String())
					}
				}
				if strings.Contains(out.String(), destination+" · Health and access") != tc.review ||
					strings.Contains(out.String(), "stacksmith doctor") || strings.Contains(out.String(), "doctor reported") ||
					(!workstation && !strings.Contains(out.String(), "Check local health and access")) {
					t.Fatal(out.String())
				}
				if strings.HasPrefix(tc.input, "d") && (!strings.Contains(out.String(), "linux/amd64") ||
					!strings.Contains(out.String(), "inventory.docker") || !strings.Contains(out.String(), "d Show all checks")) {
					t.Fatal(out.String())
				}
			}
		}
	}
}

func TestMenuDetailsOnlyWhenMoreEvidenceIsAvailable(t *testing.T) {
	check := discovery.Finding{Status: "failed", ID: "container.health", Resource: "web"}
	for _, tc := range []struct {
		result                   any
		task, input, want, avoid string
	}{
		{discovery.Snapshot{Host: "local", Docker: true}, "status", "r\nd\n\n", "inventory.docker", "stacksmith doctor"},
		{report{Host: "local", Findings: []discovery.Finding{check}}, "doctor", "\n", "container.health", "d Show all checks"},
		{brief{Checks: map[string]map[string]int{"failed": {"container.health": 3}}}, "brief", "d\n\n", "failed 3 container.health", "--verbose"},
		{brief{}, "brief", "\n", "Health summary", "d Show counts"},
		{[]catalog.Entry{}, "catalog", "\n", "0 apps", "app number"},
	} {
		var out bytes.Buffer
		g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.input)),
			p: printer{out: &out, width: 44, guided: true}, diag: printer{out: &out, width: 44}}
		if err := g.browse(tc.result, options{args: []string{tc.task}}, 0); err != nil ||
			!strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.avoid) {
			t.Fatal(tc, err, out.String())
		}
	}
}

func TestMenuCatalogueUsesTheListedSource(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "O'Neil & Co")
	entries := []catalog.Entry{
		{ID: "demo", Root: first}, {ID: "demo", Root: second},
		{ID: "--help", Root: second}, {ID: "app\nname", Root: first},
		{ID: "demo", Root: dir}, {ID: "demo", Root: first + "\n"},
	}
	var out, diag bytes.Buffer
	g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader("0\n7\nno\n3\n4\n5\n6\n2\n\n")),
		p: printer{out: &out, width: 44, guided: true}, diag: printer{out: &diag, width: 44}}
	calls := 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		calls++
		if !slices.Equal(o.args, []string{"secrets", "list", "demo"}) || !slices.Equal(o.roots, []string{second}) {
			t.Fatalf("unexpected follow-up: %+v", o)
		}
		return catalog.Preparation{Entry: entries[1], Inputs: []string{"DEMO_USER"}}, 0, nil
	}
	o := options{args: []string{"catalog", "list"}, roots: []string{first, second, first + "\n"}}
	if err := g.browse(entries, o, 0); err != nil || calls != 1 || !strings.Contains(out.String(), "2 demo") ||
		!strings.Contains(out.String(), "DEMO_USER") || strings.Contains(out.String(), "stacksmith secrets") ||
		strings.Count(diag.String(), "Choose a listed") != 3 || strings.Count(diag.String(), "Check the selected") != 4 {
		t.Fatal(err, calls, out.String(), diag.String())
	}
}
