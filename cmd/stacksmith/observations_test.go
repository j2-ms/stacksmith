package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestNameUnreadableFilesWithoutHidingOtherMaintenanceGaps(t *testing.T) {
	for _, tc := range []struct {
		script, service, issue string
		extra                  bool
	}{
		{"known", "inactive", "maintenance.config-unreadable", false},
		{"known", "inactive", "maintenance.config-invalid", false},
		{"known", "absent", "maintenance.config-unreadable", true},
		{"", "inactive", "maintenance.config-unreadable", true},
	} {
		s := discovery.Snapshot{Issues: []string{tc.issue, "maintenance.partial"}, Maintenance: discovery.Maintenance{
			Installed: true, TimerKnown: true, TimerState: "inactive", ServiceState: tc.service, ScriptSHA256: tc.script,
		}}
		text := strings.Join((printer{}).coverageGaps(s), " ")
		if !strings.Contains(text, coverageGap(tc.issue)) || strings.Contains(text, coverageGap("maintenance.partial")) != tc.extra {
			t.Fatal(tc, text)
		}
	}
}

func TestHealthGuidanceUsesOnlyKnownFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*discovery.Snapshot)
		want   string
	}{
		{"empty", func(*discovery.Snapshot) {}, "0 containers seen"},
		{"existing", func(s *discovery.Snapshot) { s.Role = "combined" }, "Observed role: combined"},
		{"previous installation", func(s *discovery.Snapshot) { s.Maintenance.History = []string{"agent"} }, "0 containers seen"},
		{"recovery", func(s *discovery.Snapshot) { s.Maintenance.Pending = []string{"agent"} }, "Resolve recovery first."},
		{"rollback Agent", func(s *discovery.Snapshot) {
			s.Containers = []discovery.Container{{Name: "portainer_agent__stacksmith_previous"}}
		}, "Preserve it and check the recovery journal"},
		{"failed service without a result", func(s *discovery.Snapshot) {
			s.Maintenance.ServiceState = "failed"
		}, "The maintenance service failed."},
		{"unknown", func(s *discovery.Snapshot) { s.Maintenance = discovery.Maintenance{} }, "0 containers seen"},
		{"workstation", func(s *discovery.Snapshot) {
			s.OS, s.Docker, s.Issues = "windows", false, []string{"host.unsupported"}
		}, "stacksmith doctor --help"},
		{"restricted", func(s *discovery.Snapshot) {
			s.Docker, s.Issues = false, []string{"docker.unavailable", "maintenance.journal-unreadable"}
		}, "The number of containers is unknown."},
		{"unrecognized service", func(s *discovery.Snapshot) {
			s.Containers = []discovery.Container{{Name: "demo", Kind: "other"}}
		}, "1 container seen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := discovery.Snapshot{
				Host: "local", OS: "linux", Docker: true, Role: "unknown",
				Maintenance: discovery.Maintenance{TimerKnown: true, TimerState: "absent", ServiceState: "absent"},
				Tailscale:   discovery.Tailscale{Known: true, Connected: true, IPs: []string{"100.64.0.2"}, ServeKnown: true},
			}
			tc.change(&s)
			r := observedReport(s, false)
			var output bytes.Buffer
			p := printer{out: &output, width: 80, ascii: true}
			p.render(r, options{args: []string{"doctor"}}, 2)
			got := output.String()
			if !strings.Contains(got, tc.want) || strings.Contains(got, "init server --check") != (tc.name == "empty") {
				t.Fatal(got)
			}
			if !s.Docker && strings.Contains(got, "0 containers") || tc.name == "workstation" && (!strings.Contains(got, "Linux host") || strings.Contains(got, "Check Docker access")) {
				t.Fatal(got)
			}
			if strings.Count(got, "Recovery status unknown") > 1 || strings.Count(got, "Docker inventory unavailable") > 1 {
				t.Fatal(got)
			}
			// The context used to choose the advice must not become a new
			// report field, reorder checks or change the v1 machine contract.
			data, err := json.Marshal(r)
			expected, _ := json.Marshal(report{SchemaVersion: 1, Host: s.Host, Findings: discovery.Diagnose(s)})
			if err != nil || !bytes.Equal(data, expected) {
				t.Fatal(err, string(data))
			}
		})
	}
}

func TestRemoteDoctorDoesNotInferAnEmptyInventory(t *testing.T) {
	r := report{Host: "compute", Findings: []discovery.Finding{
		{ID: "docker.unavailable", Status: "unverified"},
		{ID: "inventory.docker", Status: "unverified"},
	}}
	o := options{args: []string{"doctor"}, host: "compute", inventory: "my fleet.yml"}
	var out bytes.Buffer
	(printer{out: &out, width: 80, ascii: true}).findings(r, o)
	text := out.String()
	if strings.Count(text, "The number of containers is unknown.") != 1 || !strings.Contains(text, "account access on the selected host") ||
		strings.Contains(text, "0 containers") || strings.Contains(text, "init server") || strings.Contains(text, "sudo") {
		t.Fatal(text)
	}
}

func TestWorkstationAdviceAndExitStatus(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("the Linux collector would read a real host")
	}
	for _, flags := range [][]string{nil, {"--verbose"}, {"--json"}} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), append([]string{"doctor"}, flags...), &out, &diag)
		if code != 2 || diag.Len() != 0 || strings.Contains(out.String(), "init server") {
			t.Fatal(code, out.String(), diag.String())
		}
		if len(flags) > 0 && flags[0] == "--json" {
			if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "host.unsupported") {
				t.Fatal(out.String())
			}
		} else if !strings.Contains(out.String(), "stacksmith doctor --help") || strings.Contains(out.String(), "stacksmith status") {
			t.Fatal(out.String())
		}
	}
}

func TestObservationUrgencyAndEveryCheck(t *testing.T) {
	s := discovery.Snapshot{
		Host: "local", OS: "linux", Docker: true, Role: "agent",
		Maintenance: discovery.Maintenance{
			Installed: true, Pending: []string{"agent"}, TimerKnown: true, Active: true,
			TimerFileState: "enabled", TimerState: "active", ServiceState: "failed",
			ServiceResult: "exit-code", NextRunKnown: true, NextRun: "2026-12-31T12:00:00Z",
		},
	}
	for i := range 5 {
		s.Containers = append(s.Containers, discovery.Container{Name: fmt.Sprintf("app-%d", i), Health: "unhealthy", State: "running"})
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 80, ascii: true}
	p.snapshot(s, options{args: []string{"status"}}, 0)
	got := out.String()
	next := -1
	for _, part := range []string{"Pending maintenance on agent", "Last maintenance service result: exit-code", "app-0", "app-4", "timer at boot", "Next run", "maintenance disable --plan"} {
		if i := strings.Index(got, part); i <= next {
			t.Fatalf("missing or out of order %q in %s", part, got)
		} else {
			next = i
		}
	}
	out.Reset()
	r := observedReport(s, false)
	p.health(r, options{args: []string{"doctor"}})
	got = out.String()
	for _, part := range []string{"Interrupted maintenance: agent", "rollback containers", "Resolve recovery first.",
		"exit-code. Review the service journal.", "app-4: unhealthy", "7 failed", "Container health: app-0", "stacksmith doctor --verbose"} {
		if !strings.Contains(got, part) {
			t.Fatalf("missing %q in %s", part, got)
		}
	}
	if strings.Contains(got, "Pending maintenance on agent") || strings.Contains(got, "Last maintenance service result") {
		t.Fatal("check details repeated the condition", got)
	}
	out.Reset()
	p.health(r, options{args: []string{"doctor"}, verbose: true})
	if strings.Count(out.String(), "container.health") != 5 || strings.Contains(out.String(), "omitted") ||
		strings.Contains(out.String(), "stacksmith doctor") {
		t.Fatal(out.String())
	}
}
