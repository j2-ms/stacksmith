package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestHealthGuidanceUsesOnlyKnownFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*discovery.Snapshot)
		want   string
	}{
		{"empty", func(*discovery.Snapshot) {}, "0 containers seen"},
		{"existing", func(s *discovery.Snapshot) { s.Role = "combined" }, "Observed role - combined"},
		{"previous installation", func(s *discovery.Snapshot) { s.Maintenance.History = []string{"agent"} }, "0 containers seen"},
		{"recovery", func(s *discovery.Snapshot) { s.Maintenance.Pending = []string{"agent"} }, "resolve recovery"},
		{"rollback Agent", func(s *discovery.Snapshot) {
			s.Containers = []discovery.Container{{Name: "portainer_agent__stacksmith_previous"}}
		}, "Preserve it and check the recovery journal"},
		{"failed service without a result", func(s *discovery.Snapshot) {
			s.Maintenance.ServiceState = "failed"
		}, "The maintenance service failed."},
		{"unknown", func(s *discovery.Snapshot) { s.Maintenance = discovery.Maintenance{} }, "0 containers seen"},
		{"workstation", func(s *discovery.Snapshot) {
			s.OS, s.Docker, s.Issues = "windows", false, []string{"host.unsupported"}
		}, "stacksmith inspect --help"},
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
			if !s.Docker && strings.Contains(got, "0 containers") || tc.name == "workstation" && strings.Contains(got, "Docker") {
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
		} else if !strings.Contains(out.String(), "stacksmith inspect --help") {
			t.Fatal(out.String())
		}
	}
}

func TestObservationUrgencyAndOmittedChecks(t *testing.T) {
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
	for _, part := range []string{"Pending maintenance on agent", "Last maintenance service result - exit-code", "app-0", "app-4", "timer at boot", "Next run", "maintenance disable --plan"} {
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
	for _, part := range []string{"resolve recovery", "7 failed", fmt.Sprintf("%d checks omitted", len(r.Findings)-3), "stacksmith doctor --verbose"} {
		if !strings.Contains(got, part) {
			t.Fatalf("missing %q in %s", part, got)
		}
	}
	out.Reset()
	p.health(r, options{args: []string{"doctor"}, verbose: true})
	if strings.Count(out.String(), "container.health") != 5 || strings.Contains(out.String(), "omitted") ||
		strings.Contains(out.String(), "stacksmith doctor") {
		t.Fatal(out.String())
	}
}

func TestInspectionMenuPreservesTheVisibleResult(t *testing.T) {
	// These gaps match the empty remote observation in the terminal trial.
	s := discovery.Snapshot{
		SchemaVersion: 1, Host: "compute", Arch: "amd64", OS: "linux", Docker: true, Role: "unknown",
		Issues: []string{"maintenance.service-unknown", "maintenance.timer-unknown", "remote.credentials-unverified", "remote.journals-unverified", "tailscale.status-unknown"},
	}
	received := time.Date(2026, 11, 30, 8, 12, 34, 0, time.UTC)
	for _, width := range []int{20, 44, 80} {
		for _, unhealthy := range []bool{false, true} {
			view := s
			if unhealthy {
				view.Containers = []discovery.Container{{Name: "web", State: "running", Health: "unhealthy"}}
			}
			var out bytes.Buffer
			g := newGuide(t.Context(), strings.NewReader("q\n"), printer{out: &out, width: width, ascii: true, guided: true}, printer{out: &out, width: width}, options{})
			o := options{args: []string{"inspect", "operator@alias"}}
			err := g.browseObservation(view, o, 2, received)
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			count := 0
			for _, line := range lines {
				count += screenRows(line, width)
			}
			screen := strings.Join(strings.Fields(out.String()), " ")
			if !errors.Is(err, quit) || count > 24 || !strings.Contains(screen, "operator@alias") ||
				!strings.Contains(screen, "08:12:34 UTC") || !strings.Contains(screen, "Enter goes back") ||
				unhealthy != strings.Contains(screen, "web") {
				t.Fatalf("%d columns, %d rows, %v: %s", width, count, err, out.String())
			}
			if width < 44 || unhealthy {
				continue
			}
			out.Reset()
			g = newGuide(t.Context(), strings.NewReader("d\nr\nd\n\n"), g.p, g.diag, options{})
			err = g.browseObservation(view, o, 2, received)
			if err != nil || strings.Contains(out.String(), "Page ") || strings.Count(strings.Join(strings.Fields(out.String()), " "), "08:12:34 UTC") != 4 ||
				!strings.Contains(out.String(), "inventory.docker") || !strings.Contains(out.String(), "remote.journals-unverified") {
				t.Fatalf("%d columns, %v: %s", width, err, out.String())
			}
		}
	}
}
