package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
)

func TestManualServiceEvidenceAcrossViews(t *testing.T) {
	for _, tc := range []struct {
		action, target string
		rows           []maintenance.Result
		want           []string
	}{
		{"maintenance", "update", []maintenance.Result{
			{Component: "traefik", Status: "current", Version: "3.5.1", PreviousVersion: "3.5.1", Restart: "no"},
			{Component: "agent", Status: "changed", Version: "2.45.1", PreviousVersion: "2.45.0", Restart: "yes", ImageChanged: true},
		}, []string{"Traefik: current at 3.5.1. No restart during this check.", "Portainer Agent: changed image from 2.45.0 to 2.45.1. Restarted."}},
		{"update", "server", []maintenance.Result{
			{Component: "portainer", Status: "changed", Version: "2.45.1", PreviousVersion: "2.45.1", Restart: "yes", ImageChanged: true},
		}, []string{"Portainer Server: changed image at 2.45.1. Restarted."}},
		{"upgrade", "", []maintenance.Result{
			{Component: "portainer", Status: "changed", Version: "2.45.1", PreviousVersion: "2.45.1", Restart: "yes", DefinitionChanged: true},
			{Component: "traefik", Status: "current", Version: "3.5.1", PreviousVersion: "3.5.1", Restart: "no"},
		}, []string{"Portainer Server: changed Compose settings at 2.45.1. Restarted.", "Traefik: current at 3.5.1. No restart during this check."}},
	} {
		r := control.Receipt{SchemaVersion: 1, Host: "compute", Action: tc.action, Target: tc.target, Status: "applied", Components: tc.rows}
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			p := printer{out: &out, ascii: true, width: width}
			for _, render := range []func(control.Receipt, options){p.success, p.receipt} {
				out.Reset()
				render(r, options{})
				output := strings.Join(strings.Fields(out.String()), " ")
				for _, want := range tc.want {
					if strings.Count(output, want) != 1 {
						t.Fatalf("expected %q once in %s", want, out.String())
					}
				}
			}
		}
		raw, err := json.Marshal(r)
		var result control.Receipt
		if err != nil || json.Unmarshal(raw, &result) != nil || !slices.Equal(result.Components, tc.rows) {
			t.Fatalf("script result missing component evidence: %s", raw)
		}
	}
}

func TestStatusSeparatesTimerServiceAndRecovery(t *testing.T) {
	s := discovery.Snapshot{Host: "compute", OS: "linux", Docker: true, Maintenance: discovery.Maintenance{
		Installed: true, ConfigKnown: true, TimerKnown: true, Enabled: true, Active: true,
		TimerState: "active", TimerFileState: "enabled", NextRunKnown: true, NextRun: "2026-12-30T04:07:36Z",
		Schedule: "*-*-* 04:00:00 UTC", RandomDelay: "15min", ServiceState: "failed", ServiceResult: "exit-code",
	}}
	render := func() string {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true}
		p.snapshot(s, options{args: []string{"status"}}, 0)
		return out.String()
	}
	check := func(output string, fields ...string) {
		t.Helper()
		for _, field := range fields {
			if !strings.Contains(strings.Join(strings.Fields(output), " "), field) {
				t.Fatalf("missing %q in %s", field, output)
			}
		}
	}
	const failure = "Last maintenance service result: exit-code"
	const calendar = "Configured schedule: daily at 04:00 UTC"
	output := render()
	check(output, failure, "timer at boot: enabled", "Timer now: active", "Next run: 2026-12-30 04:07:36 UTC", calendar, "Random delay up to 15 minutes")
	if !strings.Contains(output, "\n"+sudoCLI+"maintenance disable --plan\n") {
		t.Fatal(output)
	}
	m := &s.Maintenance
	m.TimerState, m.TimerFileState, m.NextRun = "inactive", "disabled", ""
	m.Active, m.Enabled = false, false
	output = render()
	check(output, failure, "timer at boot: disabled", "Timer now: inactive", "No next run scheduled", calendar, "stays installed")
	if strings.Contains(output, "maintenance disable --plan") {
		t.Fatal("offered a pause for an already disabled timer")
	}
	m.ServiceState, m.ServiceResult, m.NextRunKnown = "activating", "", false
	m.Pending = []string{"agent"}
	s.Issues = []string{"maintenance.journal-unreadable"}
	output = render()
	check(output, "service now: activating", "Next run: unknown", "service result: unknown", "Pending maintenance on agent", "Recovery status unknown")
	if strings.Contains(output, "No next run") || strings.Contains(output, "success") {
		t.Fatal(output)
	}
	s.Issues = nil
	s.Maintenance = discovery.Maintenance{TimerKnown: true, TimerState: "absent", ServiceState: "absent", History: []string{"agent"}}
	output = render()
	check(output, "Maintenance history only: agent", "Retain the records for recovery")
	if strings.Contains(output, "adopt") {
		t.Fatal(output)
	}
}

func TestMaintenanceCalendarKeepsCustomRulesAndUnknownNextRun(t *testing.T) {
	for _, tc := range []struct {
		calendar, delay, schedule, wait string
	}{
		{"*-*-* 04:00:00 UTC", "15min", "daily at 04:00 UTC", "15 minutes"},
		{"*-*-* 06:12:38 UTC", "1min", "daily at 06:12:38 UTC", "1 minute"},
		{"Mon *-*-* 04:00:00 UTC", "1h 15min", "Mon *-*-* 04:00:00 UTC", "1h 15min"},
		{"*-*-* 04:00:00 UTC, Fri 10:00", "0", "*-*-* 04:00:00 UTC, Fri 10:00", ""},
	} {
		s := discovery.Snapshot{Maintenance: discovery.Maintenance{
			Installed: true, Schedule: tc.calendar, RandomDelay: tc.delay, ServiceState: "inactive", ServiceResult: "success",
		}}
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				p.maintenance(s, options{verbose: verbose})
				got := strings.Join(strings.Fields(out.String()), " ")
				if strings.Count(got, "Configured schedule: "+tc.schedule) != 1 ||
					strings.Count(got, "Next run: unknown") != 1 || strings.Contains(got, "No next run") ||
					strings.Count(got, "Last maintenance service result: success") != 1 ||
					strings.Contains(got, "Random delay") != (tc.wait != "") ||
					tc.wait != "" && !strings.Contains(got, "Random delay up to "+tc.wait) ||
					tc.calendar != tc.schedule && strings.Contains(got, tc.calendar) {
					t.Fatal(tc, out.String())
				}
			}
		}
	}
}

func TestPauseTaskAndReceipt(t *testing.T) {
	for _, tc := range []struct {
		input, want string
	}{
		{"pause\n", "maintenance disable"},
		{"resume\n", "maintenance enable"},
	} {
		g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.input)), p: printer{out: io.Discard}, diag: printer{out: io.Discard}}
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"status"}) {
				t.Fatal("unexpected task", o)
			}
			m := discovery.Maintenance{Installed: true, TimerKnown: true, TimerState: "active", TimerFileState: "enabled", NextRunKnown: true, ServiceState: "inactive"}
			if tc.want == "maintenance enable" {
				m.TimerState = "inactive"
				m.TimerFileState = "disabled"
			}
			return discovery.Snapshot{Host: "compute", Role: "server", Docker: true, Maintenance: m}, 0, nil
		}
		args, err := g.scheduleTask()
		if err != nil || !slices.Equal(args, strings.Fields(tc.want)) {
			t.Fatal(args, err)
		}
	}
	o, err := parse(strings.Fields("maintenance disable --plan --json"))
	if err != nil || !o.preview || !o.asJSON || !slices.Equal(o.args, []string{"maintenance", "disable"}) {
		t.Fatal(o, err)
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 44}
	p.receipt(control.Receipt{Host: "compute", Action: "maintenance", Target: "disable", Status: "applied"}, options{})
	for _, want := range []string{"Scheduled maintenance is paused", "Disabled at boot", "no next run", "Active work can still finish", "missed run"} {
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), want) {
			t.Fatal(want, out.String())
		}
	}
	if strings.Contains(out.String(), sudoCLI) || strings.Contains(out.String(), "stacksmith-maintenance.timer") {
		t.Fatal("unneeded work after a confirmed pause", out.String())
	}
}

func TestMaintenanceKeepsVisibleRisksAndAnExplicitChoice(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", Docker: true, Role: "agent", Maintenance: discovery.Maintenance{
		Installed: true, ConfigKnown: true, TimerKnown: true, NextRunKnown: true, TimerState: "active",
		Active: true, Enabled: true, TimerFileState: "enabled", ServiceState: "activating", ServiceResult: "exit-code",
		Pending: []string{"agent"},
	}, Issues: []string{"maintenance.journal-unreadable"}}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "resume\npause\n")
			g.p.width, g.defaults.verbose = width, verbose
			checks := 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"status"}) || checks != 0 {
					t.Fatal("unexpected follow-up", o)
				}
				checks++
				return s, 2, nil
			}
			args, err := g.scheduleTask()
			plain := strings.Join(strings.Fields(out.String()), " ")
			if err != nil || !slices.Equal(args, []string{"maintenance", "disable"}) ||
				strings.Contains(plain, "Type resume") || strings.Count(plain, "Type pause") != 1 || strings.Count(plain, "Choose pause") != 1 ||
				strings.Contains(plain, "Automatic Server updates are off.") != verbose {
				t.Fatal(args, err, out.String())
			}
			for _, part := range []string{"Pending maintenance on agent", "rollback containers", "Recovery status unknown",
				"Last maintenance service result: exit-code", "A running update can continue"} {
				if strings.Count(plain, part) != 1 {
					t.Fatal(part, out.String())
				}
			}
		}
	}
}

func TestUnknownMaintenanceUnitsDoNotSuggestAnAbsentTimer(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", OS: "linux", Issues: []string{
		"docker.unavailable", "maintenance.service-unknown", "maintenance.timer-unknown", "maintenance.journal-unreadable",
	}}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			for _, cmd := range []string{"status", "maintenance"} {
				var out bytes.Buffer
				o := options{args: []string{cmd}, verbose: verbose}
				g := simulatedTask(t, &out, "pause\nyes\n")
				g.p.width, g.p.guided = width, false
				want := "Maintenance service and timer unknown."
				if cmd == "status" {
					g.p.render(s, o, 2)
				} else {
					want = "Cannot confirm the schedule."
					g.run = func(_ context.Context, o options) (any, int, error) {
						if !slices.Equal(o.args, []string{"status"}) {
							t.Fatal("unexpected action", o)
						}
						return s, 2, nil
					}
					if code := g.startTask(o, false); code != 0 {
						t.Fatal(code, out.String())
					}
				}
				plain := strings.Join(strings.Fields(out.String()), " ")
				if strings.Count(plain, want) != 1 || strings.Count(plain, "Recovery status unknown") != 1 ||
					strings.Contains(plain, "No installed") || strings.Contains(plain, "No timer") ||
					strings.Contains(plain, "--plan") || strings.Contains(out.String(), "> ") ||
					strings.Contains(out.String(), "\nsudo stacksmith status\n") != (os.Geteuid() != 0) {
					t.Fatal(cmd, width, verbose, out.String())
				}
			}
		}
	}
}

func TestMaintenanceWithoutATimerEndsWithASafePreview(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		s := discovery.Snapshot{Host: "cedar", Docker: true, Role: "agent",
			Maintenance: discovery.Maintenance{TimerKnown: true, NextRunKnown: true, TimerState: "absent", ServiceState: "absent"}}
		for _, pending := range []bool{false, true} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "install\nyes\n")
			g.p.width = width
			if pending {
				s.Maintenance.Pending = []string{"agent"}
			}
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"status"}) {
					t.Fatal("unexpected follow-up", o)
				}
				return s, 0, nil
			}
			if code := g.startTask(options{args: []string{"maintenance"}}, false); code != 0 ||
				strings.Contains(out.String(), "\nsudo stacksmith maintenance install --plan\n") == pending ||
				strings.Contains(out.String(), "> ") || strings.Contains(out.String(), "apply --plan") {
				t.Fatal(code, out.String())
			}
		}
	}
}
