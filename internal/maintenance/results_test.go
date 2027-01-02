package maintenance

import (
	"bytes"
	"errors"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func TestManualUpdaterObservesIdentityAndRestart(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
		if _, err := exec.LookPath(python); err != nil {
			t.Skip("Python unavailable")
		}
	}
	s, cfg := example(t, "combined", true)
	for _, target := range []string{"update", "update-server"} {
		c, err := prepare(s, target, cfg, func(string) (recovery.VerifiedBackup, error) { return proofFixture(), nil })
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "testdata/report.py")
		cmd.Stdin = bytes.NewReader(invocation(c))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
}

func TestManualResultStream(t *testing.T) {
	const current = `{"component":"traefik","status":"current","restart":"no","previousVersion":"3.6.0","version":"3.6.0"}`
	const changed = `{"component":"traefik","status":"changed","restart":"yes","previousVersion":"3.6.0","version":"3.6.0","imageChanged":true}`
	const failed = `{"component":"traefik","status":"failed","restart":"no","previousVersion":"3.6.0","version":"3.6.0"}`
	const agent = `{"component":"agent","status":"changed","restart":"yes","previousVersion":"2.44.1","version":"2.45.2","imageChanged":true}`
	const uncertain = `{"component":"agent","status":"unconfirmed","restart":"unknown","previousVersion":"2.44.1"}`
	const missing = "unconfirmed,unconfirmed"
	interruption := errors.New("stopped")
	for _, tc := range []struct {
		name, output, want string
		child              error
		applied            bool
	}{
		{"existing image", current + "\n" + agent, "current,changed", nil, true},
		{"different image same version", changed + "\n" + agent, "changed,changed", nil, true},
		{"stopped", failed, "failed,skipped", interruption, false},
		{"partial", changed + "\n" + uncertain, "changed,unconfirmed", interruption, false},
		{"lost last reply", changed + "\n" + agent[:35], "changed,unconfirmed", interruption, false},
		{"missing proof", current, "current,unconfirmed", nil, false},
		{"successful exit only", "", missing, nil, false},
		{"lost worker", "", missing, interruption, false},
		{"extra evidence", current + "\n" + agent + "\n" + agent, missing, nil, false},
		{"wrong order", agent + "\n" + current, missing, nil, false},
		{"duplicate key", strings.Replace(current, "}", `,"status":"current"}`, 1), missing, nil, false},
		{"unexpected field", strings.Replace(current, "}", `,"private":"secret"}`, 1), missing, nil, false},
		{"unsafe version", strings.ReplaceAll(current, "3.6.0", "secret"), missing, nil, false},
		{"contradictory", strings.Replace(current, "current", "changed", 1), missing, nil, false},
		{"restart during a current check", strings.Replace(current, `"no"`, `"yes"`, 1), missing, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cfg := example(t, "combined", true)
			c, err := prepare(s, "update", cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			var rows []Result
			ctx := WithResults(t.Context(), func(r []Result) { rows = r })
			err = c.report(ctx, tc.output, tc.child)
			if (err == nil) != tc.applied || tc.child != nil && !errors.Is(err, tc.child) {
				t.Fatal(err)
			}
			if len(rows) != 2 || rows[0].Status+","+rows[1].Status != tc.want {
				t.Fatal(rows)
			}
			status := "failed"
			if tc.applied {
				status = "applied"
			}
			if !ValidUpdateResults("maintenance", "update", status, rows) || !ValidUpdateResults("update", "", status, rows) ||
				ValidUpdateResults("update", "server", status, rows) || !tc.applied && ValidUpdateResults("maintenance", "update", "applied", rows) {
				t.Fatal("wrong scope accepted", rows)
			}
			for _, r := range rows {
				if strings.Contains(r.Summary(), "secret") {
					t.Fatal("private evidence escaped")
				}
			}
			switch tc.name {
			case "existing image":
				if !strings.Contains(rows[0].Summary(), "3.6.0. No restart during this check.") || !strings.Contains(rows[1].Summary(), "from 2.44.1 to 2.45.2. Restarted.") {
					t.Fatal(rows)
				}
			case "different image same version":
				if !strings.Contains(rows[0].Summary(), "changed image at 3.6.0. Restarted.") {
					t.Fatal(rows)
				}
			}
		})
	}
}

func TestUpdateEvidenceIsBoundToTheManualRequest(t *testing.T) {
	for _, tc := range []struct {
		role, target string
		names        []string
	}{
		{"agent", "agent-v2.99.2", []string{"agent"}},
		{"agent", "update", []string{"agent"}},
		{"combined", "update", []string{"traefik", "agent"}},
		{"server", "update", []string{"traefik"}},
	} {
		s, cfg := example(t, tc.role, true)
		before, err := prepare(s, tc.target, cfg, nil)
		if err != nil || len(before.Services) != len(tc.names) {
			t.Fatal(err, before.Services)
		}
		for i, c := range s.Containers {
			if !slices.Contains(tc.names, c.Kind) {
				continue
			}
			if before.Services[c.Kind] != [2]string{c.ID, c.ImageID} {
				t.Fatal("wrong binding")
			}
			s.Containers[i].ID = strings.Repeat("e", 64)
			after, err := prepare(s, tc.target, cfg, nil)
			if err != nil || plan.Digest(before) == plan.Digest(after) {
				t.Fatal("replacement unnoticed")
			}
		}
		if !bytes.Contains(invocation(before), []byte("class ReportingUpdater")) || bytes.Contains(script(before.WithAgent, "", ""), []byte("class ReportingUpdater")) {
			t.Fatal("timer changed")
		}
	}
}

func TestScheduleIdentifiesOnlyUnreadableFiles(t *testing.T) {
	for _, tc := range []struct {
		issues, paths []string
	}{
		{[]string{"maintenance.config-unreadable"}, []string{configPath}},
		{[]string{"maintenance.script-unreadable"}, []string{scriptPath}},
		{[]string{"maintenance.script-unreadable", "maintenance.partial", "maintenance.config-unreadable"}, []string{configPath, scriptPath}},
		{[]string{"maintenance.journal-unreadable"}, nil},
	} {
		s := discovery.Snapshot{Docker: true, Role: "server", Issues: tc.issues, Maintenance: discovery.Maintenance{
			TimerKnown: true, NextRunKnown: true, TimerState: "absent", ServiceState: "absent",
		}}
		if got := UnreadableUpdaterFiles(s); !slices.Equal(got, tc.paths) {
			t.Fatal(tc.issues, got)
		}
		if action, _ := ScheduleChoice(s); action != "" {
			t.Fatal("missing timer with unreadable files", tc.issues, action)
		}
	}
}

func TestUsefulScheduleOnly(t *testing.T) {
	s := discovery.Snapshot{Docker: true, Role: "server", Maintenance: discovery.Maintenance{
		TimerKnown: true, NextRunKnown: true, TimerState: "absent", ServiceState: "absent",
	}}
	if action, _ := ScheduleChoice(s); action != "install" {
		t.Fatal(action)
	}
	s.Maintenance.Pending = []string{"portainer"}
	if action, why := ScheduleChoice(s); action != "" || !strings.Contains(why, "recovery") {
		t.Fatal(action, why)
	}
	s.Maintenance.Pending = nil
	s.Issues = []string{"maintenance.journal-unreadable"}
	if action, why := ScheduleChoice(s); action != "" || !strings.Contains(why, "administrator") {
		t.Fatal(action, why)
	}
	s.Issues = nil
	s.Containers = []discovery.Container{{Name: "portainer_agent__stacksmith_previous"}}
	if action, _ := ScheduleChoice(s); action != "" {
		t.Fatal("rollback pending")
	}
	s.Containers = nil
	m := &s.Maintenance
	m.Installed, m.TimerState, m.TimerFileState, m.ServiceState, m.Enabled, m.Active = true, "active", "enabled", "activating", true, true
	for _, tc := range []struct {
		state, file string
		pause       bool
	}{
		{"active", "enabled", true}, {"inactive", "enabled", true}, {"failed", "enabled", false}, {"active", "enabled-runtime", false},
	} {
		m.TimerState, m.TimerFileState, m.Active = tc.state, tc.file, tc.state == "active"
		action, reason := ScheduleChoice(s)
		if (action == "disable") != tc.pause || (pauseState(s) == nil) != tc.pause || reason == "" {
			t.Fatal(action, reason)
		}
	}
}
