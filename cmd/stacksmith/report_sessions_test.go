package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// These are synthetic observations. Never run local collectors to exercise
// terminal layouts or construct an SSH destination from a remote report.
func inspectionScreen(t *testing.T, width int, o options, result any, code int) string {
	t.Helper()
	var out bytes.Buffer
	(printer{out: &out, width: width, ascii: true}).render(result, o, code)
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Fatal(out.String())
	}
	return out.String()
}

func TestInspectionStopsAtTheRequestedResult(t *testing.T) {
	s := emptyHealthHost()
	s.SchemaVersion, s.Arch, s.Role = 1, "amd64", "server"
	s.Containers = []discovery.Container{{
		Name: "management", State: "running", Kind: "portainer", Owner: "compose",
		Project: "core", Service: "portainer", AgentSecret: true, ID: strings.Repeat("a", 64),
	}}
	r := observedReport(s, false)
	b := summarize(s, r.Findings)
	for _, task := range []string{"status", "discover", "doctor", "verify", "brief"} {
		var result any = s
		switch task {
		case "doctor", "verify":
			result = r
		case "brief":
			result = b
		}
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				o := options{args: []string{task}, verbose: verbose, inventory: defaultInventory}
				for _, remote := range []bool{false, true} {
					view := result
					if remote {
						o.host = s.Host
						view = []fleet.Result{{Name: s.Host, Role: s.Role, Output: data}}
					}
					out := inspectionScreen(t, width, o, view, 0)
					text := strings.Join(strings.Fields(out), " ")
					if strings.Contains(text, "Requests:") || strings.Contains(text, "Fleet:") ||
						strings.Contains(out, "\nstacksmith ") || strings.Contains(text, "new SSH connection") ||
						strings.Contains(text, "0 failed") || strings.Contains(text, "0 unverified") ||
						strings.Contains(text, "cedar") != (task != "brief" || remote) {
						t.Fatalf("%s, remote=%t: %s", task, remote, out)
					}
					switch task {
					case "status", "discover":
						if strings.Count(text, "1 container seen") != 1 || strings.Count(text, "role: server") != 1 ||
							strings.Contains(text, "owner compose") != (task == "discover" || verbose) ||
							strings.Contains(out, s.Containers[0].ID) != verbose {
							t.Fatal(out)
						}
					case "doctor", "verify":
						if strings.Contains(text, "2 checks passed") == verbose || strings.Count(text, "browser sign-in") != 1 ||
							strings.Contains(text, "Host checks only") != (task == "verify") {
							t.Fatal(out)
						}
						if !verbose && (!strings.Contains(out, "Docker inventory") || !strings.Contains(out, "Tailscale connection")) {
							t.Fatal(out)
						}
					case "brief":
						if !strings.Contains(text, "2 passed") || !strings.Contains(text, "1 container seen") ||
							strings.Contains(text, "management") || strings.Contains(text, "Keep this report private") != remote {
							t.Fatal(out)
						}
					}
				}
			}
		}
	}
}

func TestInspectionKeepsTaskOnAWorkstation(t *testing.T) {
	s := discovery.Snapshot{Host: "PRIVATE-host", OS: "windows", Issues: []string{"host.unsupported"}}
	r := observedReport(s, false)
	for _, task := range []string{"status", "discover", "doctor", "verify", "brief"} {
		var result any = s
		switch task {
		case "doctor", "verify":
			result = r
		case "brief":
			result = summarize(s, r.Findings)
		}
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			p := printer{out: &out, ascii: true, width: 20, executable: func() string { return "./PRIVATE-client" }}
			p.render(result, options{args: []string{task}, verbose: verbose}, 2)
			target := "\nstacksmith " + task
			if verbose {
				target += " --verbose"
			}
			if !strings.Contains(out.String(), target+"\n") || strings.Contains(out.String(), "0 containers") ||
				strings.Contains(out.String(), "PRIVATE") == (task == "brief") ||
				strings.Contains(out.String(), "\n./PRIVATE-client "+task+" --help\n") != (task != "brief") {
				t.Fatal(task, out.String())
			}
		}
	}
}

func TestInspectionKeepsMissingCoverageAndBackupRisk(t *testing.T) {
	s := emptyHealthHost()
	s.Role = "server"
	s.Issues = []string{"remote.credentials-unverified", "remote.journals-unverified"}
	s.Maintenance = discovery.Maintenance{Installed: true, PortainerAutoUpdate: true}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			out := inspectionScreen(t, width, options{args: []string{"discover"}, verbose: verbose}, s, 2)
			text := strings.Join(strings.Fields(out), " ")
			for _, want := range []string{"Credentials were not checked", "Journals were not checked", "without a backup", "Next run: unknown"} {
				if strings.Count(text, want) != 1 {
					t.Fatal(want, out)
				}
			}
			for _, issue := range s.Issues {
				if strings.Contains(out, "\n"+issue+"\n") != verbose {
					t.Fatal(issue, out)
				}
			}
		}
	}
}

func TestInspectionHealthyTimerNeedsNoDecision(t *testing.T) {
	s := emptyHealthHost()
	s.Role = "server"
	s.Maintenance = discovery.Maintenance{
		Installed: true, TimerKnown: true, Enabled: true, Active: true,
		TimerState: "active", TimerFileState: "enabled", NextRunKnown: true,
		NextRun: "2027-01-03T05:00:00Z", ServiceState: "inactive", ServiceResult: "success",
		ConfigKnown: true, ScriptSHA256: legacyTimerDigest(t),
	}
	for _, verbose := range []bool{false, true} {
		got := inspectionScreen(t, 80, options{args: []string{"status"}, verbose: verbose}, s, 0)
		if !strings.Contains(got, "Next run: 2027-01-03 05:00:00 UTC") ||
			strings.Contains(got, "unrecognized") || strings.Contains(got, "sudo ") || strings.Contains(got, "stacksmith ") {
			t.Fatal(got)
		}
	}
}

func TestInspectionSharesOnlyIdenticalHostChecks(t *testing.T) {
	s := emptyHealthHost()
	var rows []fleet.Result
	for i := range 10 {
		s.Host = fmt.Sprintf("node-%02d", i+1)
		data, _ := json.Marshal(observedReport(s, false))
		rows = append(rows, fleet.Result{Name: s.Host, Role: "server", Output: data})
	}
	before, _ := json.Marshal(rows)
	o := options{args: []string{"doctor"}, all: true, inventory: defaultInventory}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			o.verbose = verbose
			got := inspectionScreen(t, width, o, rows, 0)
			text := strings.Join(strings.Fields(got), " ")
			expected := 1
			if verbose {
				expected = len(rows)
			}
			if strings.Count(text, "Docker inventory") != expected ||
				strings.Count(text, "Tailscale connection") != expected ||
				strings.Contains(text, "2 checks passed: Docker inventory and Tailscale connection") == verbose ||
				strings.Contains(text, "Per host") == verbose || strings.Contains(text, "--fleet") {
				t.Fatal(got)
			}
			for _, row := range rows {
				if strings.Count(text, row.Name) != 1 {
					t.Fatal(got)
				}
			}
			if !verbose && width >= 44 && rowsUsed(got, width) > 18 {
				t.Fatal(got)
			}
		}
	}
	if after, _ := json.Marshal(rows); !bytes.Equal(before, after) {
		t.Fatal("health summary altered the per-host results")
	}
	o.verbose = false
	for _, change := range []string{"scope", "message", "missing", "duplicate"} {
		r := observedReport(s, false)
		switch change {
		case "scope":
			r.Findings[0].Resource = "another-resource"
		case "message":
			r.Findings[0].Message = "Observed different evidence."
		case "missing":
			r.Findings = r.Findings[:1]
		case "duplicate":
			r.Findings[1] = r.Findings[0]
		}
		rows[len(rows)-1].Output, _ = json.Marshal(r)
		if got := inspectionScreen(t, 80, o, rows, 0); strings.Contains(got, "Per host") ||
			strings.Count(got, "Health and access") != len(rows) ||
			change != "message" && strings.Count(got, "2 checks passed") != len(rows)-1 ||
			change == "scope" && !strings.Contains(got, "Docker inventory: another-resource") {
			t.Fatal(got)
		}
	}
}

func TestInspectionPreservesUrgentBriefWithoutNames(t *testing.T) {
	s := emptyHealthHost()
	s.Tailscale.AgentFunnel = true
	s.Maintenance.Pending = []string{"private-component"}
	b := summarize(s, discovery.Diagnose(s))
	for _, verbose := range []bool{false, true} {
		text := healthText(t, 20, options{args: []string{"brief"}, verbose: verbose}, b)
		if !strings.Contains(text, "Funnel is enabled") || !strings.Contains(text, "Preserve the journal") ||
			strings.Contains(text, s.Host) || strings.Contains(text, "private-component") {
			t.Fatal(text)
		}
	}
}

func TestInspectionUnknownHostHasOneSafeNextStep(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	const path = "private file.yml"
	writeInventoryFixture(t, path, "cedar")
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"status", "--host", "typo", "--inventory", path}, &out, &diag); code != 1 ||
		out.Len() != 0 || !strings.Contains(diag.String(), "Unknown inventory host") ||
		!strings.Contains(diag.String(), "\nstacksmith inventory check --inventory 'private file.yml'\n") ||
		strings.Count(diag.String(), "\nstacksmith ") != 1 || strings.Contains(diag.String(), "ops@") {
		t.Fatal(code, out.String(), diag.String())
	}
	diag.Reset()
	p := printer{out: &diag, width: 20, executable: func() string { return "C:/PRIVATE/stacksmith.exe" }}
	p.inventoryFailure(inventoryError{problem: "Unknown inventory host"})
	if strings.Contains(diag.String(), "PRIVATE") || !strings.Contains(diag.String(), "\ninventory --help\n") {
		t.Fatal(diag.String())
	}
}

func TestInspectionLostApplyReplyUsesTheOriginalID(t *testing.T) {
	useSyntheticSSH(t)
	if err := os.WriteFile("fleet.yml", []byte(privateFleet), 0600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("c", 64)
	t.Setenv("STACKSMITH_TEST_SSH_COMMAND", "/usr/local/bin/stacksmith apply --plan "+id+" --json")
	t.Setenv("STACKSMITH_TEST_ROW_ops@node.example", "1PRIVATE")
	args := []string{"apply", "--host", "alpha", "--plan", id}
	for _, machine := range []bool{false, true} {
		var out, diag bytes.Buffer
		if machine {
			args = append(args, "--json")
		}
		code := execute(t.Context(), args, &out, &diag)
		if code != 1 || diag.Len() != 0 || !strings.Contains(out.String(), "outcome uncertain") ||
			!strings.Contains(out.String(), "/var/lib/stacksmith/operations.jsonl") || !strings.Contains(out.String(), "Do not replay") ||
			strings.Contains(out.String(), "PRIVATE") || strings.Contains(out.String(), "ops@") || strings.Contains(out.String(), "apply --plan") {
			t.Fatal(code, out.String(), diag.String())
		}
		var rows []fleet.Result
		if machine {
			if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].Code != 1 ||
				rows[0].Name != "alpha" || rows[0].Output != nil || strings.Contains(out.String(), id) {
				t.Fatal(out.String())
			}
		} else if !strings.Contains(out.String(), "alpha") || !strings.Contains(out.String(), "\nsudo stacksmith work "+id+"\n") ||
			strings.Count(out.String(), id) != 1 {
			t.Fatal(out.String())
		}
	}
}
