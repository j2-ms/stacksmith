package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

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
	const failure = "Last maintenance service result - exit-code"
	const calendar = "Configured schedule - *-*-* 04:00:00 UTC"
	output := render()
	check(output, failure, "timer at boot - enabled", "Timer now - active", "Next run - 2026-12-30 04:07:36 UTC", calendar, "Random delay up to 15min")
	if !strings.Contains(output, "\n"+sudoCLI+"maintenance disable --plan\n") {
		t.Fatal(output)
	}
	m := &s.Maintenance
	m.TimerState, m.TimerFileState, m.NextRun = "inactive", "disabled", ""
	m.Active, m.Enabled = false, false
	output = render()
	check(output, failure, "timer at boot - disabled", "Timer now - inactive", "No next run scheduled", calendar, "stays installed")
	if strings.Contains(output, "maintenance disable --plan") {
		t.Fatal("offered a pause for an already disabled timer")
	}
	m.ServiceState, m.ServiceResult, m.NextRunKnown = "activating", "", false
	m.Pending = []string{"agent"}
	s.Issues = []string{"maintenance.journal-unreadable"}
	output = render()
	check(output, "service now - activating", "Next run - unknown", "service result - unknown", "Pending maintenance on agent", "Recovery status unknown")
	if strings.Contains(output, "No next run") || strings.Contains(output, "success") {
		t.Fatal(output)
	}
	s.Issues = nil
	s.Maintenance = discovery.Maintenance{TimerKnown: true, TimerState: "absent", ServiceState: "absent", History: []string{"agent"}}
	output = render()
	check(output, "Maintenance history only - agent", "Retain the records for recovery")
	if strings.Contains(output, "adopt") {
		t.Fatal(output)
	}
}

func TestPauseMenuAndReceipt(t *testing.T) {
	for _, tc := range []struct {
		choice      int
		input, want string
	}{
		{8, "upgrade\n", "upgrade"},
		{14, "pause\n", "maintenance disable"},
		{14, "resume\n", "maintenance enable"},
	} {
		g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.input)), p: printer{out: io.Discard}, diag: printer{out: io.Discard}}
		g.run = func(_ context.Context, o options) (any, int, error) {
			if tc.choice != 14 || !slices.Equal(o.args, []string{"status"}) {
				t.Fatal("unexpected task", o)
			}
			m := discovery.Maintenance{Installed: true, TimerKnown: true, TimerState: "active", TimerFileState: "enabled", NextRunKnown: true, ServiceState: "inactive"}
			if tc.want == "maintenance enable" {
				m.TimerState = "inactive"
				m.TimerFileState = "disabled"
			}
			return discovery.Snapshot{Host: "compute", Maintenance: m}, 0, nil
		}
		args, err := g.selectTask(false, tc.choice)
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
	for _, want := range []string{"stacksmith-maintenance.timer", "disabled at boot", "no next run", "missed run", sudoCLI + "status"} {
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), want) {
			t.Fatal(want, out.String())
		}
	}
}
