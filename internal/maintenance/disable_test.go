package maintenance

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestRecognizeTimerInstallation(t *testing.T) {
	for _, role := range []string{"agent", "server", "combined"} {
		s, data := example(t, role, true)
		m := s.Maintenance
		m.Core = role != "agent"
		core := script(role != "server", "", "")
		if timerOwner(m, data, core) != coreJob {
			t.Fatalf("unrecognized Core %s", role)
		}
		modified := bytes.Replace(data, []byte("false"), []byte("true"), 1)
		if m.Core && timerOwner(m, modified, core) != absent {
			t.Fatal("modified Core configuration treated as an original")
		}
		if timerOwner(m, data, lf(legacy)) != absent {
			t.Fatal("implementation changed after discovery")
		}
		m.ScriptSHA256 = sum(lf(legacy))
		if timerOwner(m, modified, lf(legacy)) != legacyJob {
			t.Fatalf("unrecognized legacy %s", role)
		}
		unknown := bytes.Replace(data, []byte("{"), []byte(`{"other":true,`), 1)
		if timerOwner(m, unknown, lf(legacy)) != absent || timerOwner(m, []byte("{}"), lf(legacy)) != absent {
			t.Fatal("unrecognized installation accepted")
		}
		edited := append(slices.Clone(lf(legacy)), '\n')
		if timerOwner(m, data, edited) != absent {
			t.Fatal("script edit after discovery accepted")
		}
		m.ScriptSHA256 = sum(edited)
		if timerOwner(m, data, edited) != absent {
			t.Fatal("modified script accepted")
		}
	}
}

func TestLegacyConfigRequiresExactKeys(t *testing.T) {
	const cfg = `{"status_url":"https://host/api/status","core":{"project":"app","directory":"/srv/app","files":["/srv/app/compose.yml"]}}`
	if _, valid := parseConfig([]byte(cfg)); !valid {
		t.Fatal("legacy configuration with optional policy omitted refused")
	}
	for _, change := range []struct{ from, to string }{
		{"status_url", "STATUS_URL"},
		{`"core"`, `"Core"`},
		{`"project"`, `"PROJECT"`},
		{`"files"`, `"files":[],"files"`},
		{`"core"`, `"status_url":"https://host/api/status","core"`},
		{`"core"`, `"unknown":true,"core"`},
		{`"project"`, `"portainer_without_backup":null,"project"`},
		{`"project"`, `"portainer_without_backup":false,"portainer_without_backup":true,"project"`},
		{`"core":`, `"core":null,"core":`},
	} {
		if _, valid := parseConfig([]byte(strings.Replace(cfg, change.from, change.to, 1))); valid {
			t.Fatalf("accepted %q", change.to)
		}
	}
	for _, value := range []string{"null", "{}", `{"project":"app"}`} {
		if _, valid := parseConfig([]byte(`{"status_url":"https://host/api/status","core":` + value + "}")); valid {
			t.Fatalf("accepted incomplete core %q", value)
		}
	}
}

func TestEffectiveTimerIdentity(t *testing.T) {
	m := discovery.Maintenance{TimerState: "active", TimerFileState: "enabled", Enabled: true, ServiceState: "failed"}
	want := unitProperties(unitPath+"timer", legacyJob, &m)
	const actual = `Id=stacksmith-maintenance.timer
Names=stacksmith-maintenance.timer
FragmentPath=/etc/systemd/system/stacksmith-maintenance.timer
NeedDaemonReload=no
DropInPaths=
UnitFileState=enabled
ActiveState=active
LoadState=loaded
Unit=stacksmith-maintenance.service
WantedBy=timers.target
RequiredBy=
RequisiteOf=
BoundBy=
UpheldBy=
ConsistsOf=
PropagatesStopTo=
TriggeredBy=
Job=`
	if !matchProperties(actual, want) {
		t.Fatal("clean timer refused")
	}
	for _, change := range []struct{ from, to string }{
		{"DropInPaths=", "DropInPaths=/etc/override.conf"},
		{"DropInPaths=\n", ""},
		{"NeedDaemonReload=no", "NeedDaemonReload=yes"},
		{"system/stacksmith-maintenance.timer", "system/stacksmith-maintenance.timer.copy"},
		{"Names=", "Names=extra.timer "},
		{"Unit=stacksmith-maintenance.service", "Unit=unrelated.service"},
		{"PropagatesStopTo=", "PropagatesStopTo=unrelated.service"},
		{"RequiredBy=", "RequiredBy=unrelated.service"},
		{"UnitFileState=enabled", "UnitFileState=disabled"},
		{"Job=", "Job=123"},
		{"Job=", "Job=\nLoadState=loaded"},
	} {
		if matchProperties(strings.Replace(actual, change.from, change.to, 1), want) {
			t.Fatalf("accepted %q", change.to)
		}
	}
}

func TestDisableOnlyTheTimer(t *testing.T) {
	if !errors.Is(pauseState(discovery.Snapshot{}), ErrNoTimer) {
		t.Fatal("expected an unidentified timer")
	}
	s := discovery.Snapshot{OS: "linux", Role: "unknown", Maintenance: discovery.Maintenance{
		Installed: true, TimerKnown: true, NextRunKnown: true, ServiceState: "activating", ServiceResult: "exit-code",
		Pending: []string{"agent"},
	}, Issues: []string{"maintenance.journal-unreadable"}}
	for _, tc := range []struct {
		file, active string
		want         []string
		scope        string
	}{
		{"enabled", "active", []string{"disable", "--now", "--job-mode=fail", discovery.TimerName}, "Stop the active timer. Disable it at boot."},
		{"enabled", "inactive", []string{"disable", "--now", "--job-mode=fail", discovery.TimerName}, "It is already inactive."},
		{"disabled", "active", []string{"stop", "--job-mode=fail", discovery.TimerName}, "It is already disabled at boot."},
		{"disabled", "inactive", nil, "No next run. The timer stays off at boot."},
	} {
		m := &s.Maintenance
		m.TimerState, m.TimerFileState = tc.active, tc.file
		m.Active, m.Enabled = tc.active == "active", tc.file == "enabled"
		if args := disableArgs(*m); !slices.Equal(args, tc.want) {
			t.Fatalf("systemctl %v, want %v", args, tc.want)
		}
		for _, owner := range []installation{legacyJob, coreJob} {
			i := disableImpact(s, owner)
			if (len(i.Changes) == 0) != m.Disabled() || len(i.Restarts) != 0 {
				t.Fatal(i)
			}
			brief := strings.Join(i.Review(), " ")
			for _, want := range []string{"service is activating", "Pending recovery remains for agent", "journal unreadable", "Last service failure retained"} {
				if !strings.Contains(strings.Join(i.Preserves, " "), want) {
					t.Fatalf("missing saved evidence %q: %+v", want, i)
				}
			}
			for _, want := range []string{"service is activating", "still change workloads", "last run failed", "Recovery pending for agent",
				"Keep the journal and rollback containers", "Cannot read the maintenance journal", "Recovery status remains unknown"} {
				if strings.Count(brief, want) != 1 {
					t.Fatalf("expected %q once in %s", want, brief)
				}
			}
			if !strings.Contains(brief, tc.scope) || strings.Contains(brief, "Any update in progress") || strings.Contains(brief, "No other schedules change.") == m.Disabled() ||
				!strings.Contains(brief, "missed run") || strings.Contains(brief, "legacy owner") != (owner == legacyJob) ||
				!m.Disabled() && (!strings.Contains(brief, "timer: "+discovery.TimerName) ||
					strings.Contains(brief, "Legacy timer:") != (owner == legacyJob)) ||
				(len(i.Result()) != 0) != m.Disabled() {
				t.Fatal("incorrect pause review", brief)
			}
			checks := strings.Join(i.ReviewChecks(), " ")
			if strings.Contains(checks, discovery.TimerName) || !strings.Contains(checks, "boot link") ||
				strings.Contains(checks, "Verified the timer owner") != m.Disabled() {
				t.Fatal("missing or repeated timer verification", checks)
			}
			if !strings.Contains(i.Recovery, "missed run") || !strings.Contains(i.Verification[0], string(owner)+" "+discovery.TimerName) {
				t.Fatal(i)
			}
		}
	}
	for _, change := range []func(*discovery.Maintenance){
		func(m *discovery.Maintenance) { m.Active = true; m.TimerState = "active" },
		func(m *discovery.Maintenance) { m.TimerFileState = "enabled-runtime" },
		func(m *discovery.Maintenance) { m.TimerState = "failed" },
		func(m *discovery.Maintenance) { m.NextRunKnown = false },
		func(m *discovery.Maintenance) { m.NextRun = "2026-12-30T04:00:00Z" },
	} {
		current := s.Maintenance
		change(&current)
		if current.Disabled() {
			t.Fatalf("incomplete shutdown confirmed: %+v", current)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Plan(ctx, s, "disable"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
