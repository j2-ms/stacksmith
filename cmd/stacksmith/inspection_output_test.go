package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// Use the same inventory and SSH fixtures for both human views and the
// machine document. No local inspection or actual SSH client is involved.
func TestInspectionFleetCoverageAndAdvice(t *testing.T) {
	useSyntheticSSH(t)
	const path = "PRIVATE list.yml"
	writeInventoryFixture(t, path, "ash", "birch")
	run := func(t *testing.T, command string, code int) string {
		t.Helper()
		args := append(strings.Fields(command), "--inventory", path)
		var out, diag bytes.Buffer
		if exit := execute(t.Context(), args, &out, &diag); exit != code || diag.Len() != 0 || strings.Contains(out.String(), "ops@") {
			t.Fatal(args, exit, out.String(), diag.String())
		}
		return out.String()
	}
	for _, task := range []string{"status", "discover", "doctor", "verify", "brief"} {
		t.Run(task, func(t *testing.T) {
			t.Setenv("STACKSMITH_TEST_SSH_COMMAND", "/usr/local/bin/stacksmith "+task+" --json")
			for _, linux := range []bool{true, false} {
				for _, host := range []string{"ash", "birch"} {
					s := emptyHealthHost()
					s.SchemaVersion, s.Host, s.Role, s.Containers = 1, host, "server", []discovery.Container{}
					prefix := "0"
					if !linux && host == "ash" {
						s = discovery.Snapshot{SchemaVersion: 1, Host: host, Role: "unknown", OS: "windows", Containers: []discovery.Container{}, Issues: []string{"host.unsupported"}}
						prefix = "2"
					}
					var value any = s
					switch task {
					case "doctor", "verify":
						value = observedReport(s, false)
					case "brief":
						value = summarize(s, discovery.Diagnose(s))
					}
					data, err := json.Marshal(value)
					if err != nil {
						t.Fatal(err)
					}
					t.Setenv("STACKSMITH_TEST_ROW_ops@"+host, prefix+string(data))
				}
				code := 0
				if !linux {
					code = 2
				}
				for _, scope := range []string{" --host ash", " --fleet"} {
					args := task + scope
					for _, mode := range []string{"", " --verbose"} {
						got := run(t, args+mode, code)
						if !strings.Contains(got, "ash") || strings.Contains(got, "birch") != (scope == " --fleet") ||
							strings.Contains(got, "require Linux") == linux || strings.Contains(got, "Requests:") != (!linux && scope == " --fleet") ||
							strings.Contains(got, "new SSH connection") || strings.Contains(got, "account access") ||
							task == "brief" && strings.Contains(got, "PRIVATE") {
							t.Fatal(args+mode, got)
						}
					}
					if linux || scope != " --fleet" {
						continue
					}
					doc := run(t, args+" --json", code)
					if !json.Valid([]byte(doc)) || strings.Count(doc, "\n") != 1 || run(t, args+" --verbose --json", code) != doc {
						t.Fatal(args, doc)
					}
				}
			}
		})
	}
}

func TestInspectionFailedExportKeepsIndividualProjects(t *testing.T) {
	useSyntheticSSH(t)
	writeInventoryFixture(t, defaultInventory, "ash", "birch")
	t.Setenv("STACKSMITH_TEST_SSH_COMMAND", "/usr/local/bin/stacksmith export --json")
	t.Setenv("STACKSMITH_TEST_ROW_ops@ash", `2{"schemaVersion":1,"hosts":{"ash":{"address":"ash","role":"server","applications":["jobs"]}}}`)
	t.Setenv("STACKSMITH_TEST_ROW_ops@birch", "1PRIVATE")
	for _, mode := range []string{"", " --verbose"} {
		var out, diag bytes.Buffer
		args := strings.Fields("export --coverage --fleet" + mode)
		code := execute(t.Context(), args, &out, &diag)
		got := out.String()
		if code != 1 || diag.Len() != 0 || strings.Contains(got, "PRIVATE") || !strings.Contains(got, "Keep the existing inventory") ||
			!strings.Contains(got, "birch: Failed") || !strings.Contains(got, "Partial report") ||
			!strings.Contains(got, "1 application project reported") || strings.Contains(got, "\njobs\n") != (mode != "") {
			t.Fatal(args, code, got, diag.String())
		}
	}
}

func TestInspectionInterruptionAndFailedReads(t *testing.T) {
	useSyntheticSSH(t)
	if err := os.WriteFile(defaultInventory, []byte(privateFleet), 0600); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{"status", "discover", "doctor", "verify", "brief", "export"} {
		for _, verbose := range []bool{false, true} {
			args := []string{task, "--fleet"}
			if verbose {
				args = append(args, "--verbose")
			}
			var out, diag bytes.Buffer
			ctx, cancel := context.WithCancel(t.Context())
			ctx = progress.With(ctx, func(phase string) {
				if strings.HasPrefix(phase, "Running ") {
					cancel()
				}
			})
			code := execute(ctx, args, &out, &diag)
			cancel()
			got := diag.String()
			if code != 1 || out.Len() != 0 || !strings.Contains(got, "Results before interruption") ||
				!strings.Contains(got, "Not checked: beta") || !strings.Contains(got, "alpha") ||
				strings.Contains(got, "\nInterrupted.\n") || strings.Contains(got, "No inventory proposal") != (task == "export") ||
				task == "brief" && (strings.Index(got, "Keep this report private") < 0 || strings.Index(got, "Keep this report private") > strings.Index(got, "beta")) {
				t.Fatal(args, code, out.String(), got)
			}
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	rows := (fleet.Inventory{}).Unchecked([]string{"alpha", "beta"})
	p.interruptedFleet(rows, options{args: []string{"status"}, all: true})
	if !strings.Contains(out.String(), "Interrupted before any host was checked.") || !strings.Contains(out.String(), "Not checked: alpha, beta") || strings.Contains(out.String(), "Requests:") {
		t.Fatal(out.String())
	}

	t.Setenv("PATH", t.TempDir())
	for _, mode := range []string{"", " --verbose"} {
		out.Reset()
		var diag bytes.Buffer
		if code := execute(t.Context(), strings.Fields("status --fleet"+mode), &out, &diag); code != 1 || diag.Len() != 0 ||
			strings.Count(out.String(), "No remote request sent.") != 1 || !strings.Contains(out.String(), "alpha, beta: Failed") {
			t.Fatal(code, out.String(), diag.String())
		}
	}
}

func TestInspectionRepeatedAdviceAndOlderReports(t *testing.T) {
	s := emptyHealthHost()
	s.Issues = []string{"maintenance.timer-unknown", "maintenance.service-unknown", "tailscale.serve-unknown", "tailscale.status-unknown"}
	s.Tailscale = discovery.Tailscale{}
	s.Containers = []discovery.Container{{Name: "api", Privileged: true}, {Name: "web", Privileged: true, InsecureAPI: true}}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			for _, task := range []string{"status", "discover"} {
				result := inspectionScreen(t, width, options{args: []string{task}, verbose: verbose}, s, 2)
				plain := strings.Join(strings.Fields(result), " ")
				if strings.Count(plain, "Privileged mode") != 1 || !strings.Contains(plain, "api, web: Privileged mode") || !strings.Contains(plain, "web: Traefik enables insecure API") {
					t.Fatal(result)
				}
			}
			for _, task := range []string{"doctor", "verify"} {
				o := options{args: []string{task}, verbose: verbose}
				result := healthText(t, width, o, observedReport(s, false))
				if strings.Count(result, "Check the systemd units") != 1 || strings.Count(result, "Check Tailscale on this host") != 1 {
					t.Fatal(result)
				}
				for _, id := range s.Issues {
					if !strings.Contains(result, checkNames[id]) || strings.Contains(result, id) != verbose {
						t.Fatal(id, result)
					}
				}
				o.host, o.inventory = s.Host, defaultInventory
				for _, checks := range [][]discovery.Finding{{}, {{ID: "tailscale.connected", Status: "passed", Resource: s.Host}}} {
					data, _ := json.Marshal(report{SchemaVersion: 1, Host: s.Host, Findings: checks})
					rows := []fleet.Result{{Name: s.Host, Role: "server", Output: data}}
					result = inspectionScreen(t, width, o, rows, 0)
					if strings.Contains(result, "\nstacksmith ") || !strings.Contains(result, "Warning:") || strings.Contains(result, "0 containers") {
						t.Fatal(result)
					}
				}
			}
		}
	}
}

func TestInspectionSharesOnlyMissingDockerLists(t *testing.T) {
	var rows []fleet.Result
	for _, name := range []string{"ash", "birch"} {
		s := discovery.Snapshot{SchemaVersion: 1, Host: name, OS: "linux", Role: "unknown", Containers: []discovery.Container{}}
		data, _ := json.Marshal(s)
		rows = append(rows, fleet.Result{Name: name, Role: "server", Code: 2, Output: data})
	}
	for _, task := range []string{"status", "discover"} {
		for _, verbose := range []bool{false, true} {
			o := options{args: []string{task}, all: true, inventory: defaultInventory, verbose: verbose}
			got := healthText(t, 44, o, rows)
			want := 1
			if verbose {
				want = 2
			}
			if strings.Count(got, "Docker inventory unavailable") != want || strings.Count(got, "Expected server.") != 2 ||
				strings.Contains(got, "0 containers") || strings.Contains(got, "each reported host") == verbose {
				t.Fatal(got)
			}
		}
	}
}
