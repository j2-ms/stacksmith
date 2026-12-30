package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

const waitingTimer = `LoadState=loaded
ActiveState=active
UnitFileState=enabled
TimersCalendar={ OnCalendar=*-*-* 04:00:00 UTC ; next_elapse=PRIVATE }
RandomizedDelayUSec=15min
NextElapseUSecRealtime=Wed 2026-12-30 04:07:36 UTC
NextElapseUSecMonotonic=infinity`

const failedService = "LoadState=loaded\nActiveState=failed\nResult=exit-code"
const noUnit = "LoadState=not-found\nActiveState=inactive"

func TestObservedScheduleIsNotANextRun(t *testing.T) {
	const at = "Wed 2026-12-30 04:07:36 UTC"
	for _, tc := range []struct {
		name, from, to string
		ok, known      bool
		next           string
	}{
		{"waiting", at, at, true, true, "2026-12-30T04:07:36Z"},
		{"service in progress", at, "", true, true, ""},
		{"missing", "NextElapseUSecRealtime=" + at + "\n", "", false, false, ""},
		{"inactive with next run", "ActiveState=active", "ActiveState=inactive", false, false, ""},
		{"monotonic only", "infinity", "11min", false, false, ""},
		{"unknown timezone", "07:36 UTC", "07:36", false, false, ""},
		{"untrusted", at, "PRIVATE", false, false, ""},
		{"ambiguous", at, at + "\nNextElapseUSecRealtime=", false, false, ""},
		{"runtime only", "UnitFileState=enabled", "UnitFileState=enabled-runtime", true, true, "2026-12-30T04:07:36Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m Maintenance
			data := strings.Replace(waitingTimer, tc.from, tc.to, 1)
			if parseTimer([]byte(data), &m) != tc.ok || m.NextRunKnown != tc.known || m.NextRun != tc.next || m.Disabled() {
				t.Fatalf("unexpected timer: %+v", m)
			}
			if tc.ok && (m.Schedule != "*-*-* 04:00:00 UTC" || !m.Enabled || !m.Active || m.RandomDelay != "15min") {
				t.Fatal(m)
			}
		})
	}
	for _, row := range []string{
		"LoadState=not-found", noUnit + "\nUnitFileState=enabled", "LoadState=not-found\nActiveState=active",
		noUnit + "\nNextElapseUSecRealtime=" + at, noUnit + "\nNextElapseUSecMonotonic=5min", noUnit + "\nTimersCalendar=daily",
	} {
		if parseTimer([]byte(row), new(Maintenance)) {
			t.Fatalf("incomplete absence accepted: %q", row)
		}
	}
}

func observedMaintenance(t *testing.T, files map[string]string, timer, service string) Snapshot {
	t.Helper()
	s := Snapshot{Host: "worker", OS: "linux", Docker: true}
	observeMaintenance(t.Context(), &s, probes{
		run: func(_ context.Context, cmd string, args ...string) ([]byte, error) {
			if cmd != "systemctl" || len(args) != 5 || args[0] != "show" || args[2] != "--all" {
				t.Fatalf("unexpected command %s %v", cmd, args)
			}
			switch args[4] {
			case TimerName:
				return []byte(timer), nil
			case ServiceName:
				return []byte(service), nil
			}
			t.Fatalf("unexpected unit %s", args[4])
			return nil, nil
		},
		read: func(path string) ([]byte, error) {
			value, ok := files[path]
			if !ok {
				return nil, fs.ErrNotExist
			}
			if value == "denied" {
				return nil, fs.ErrPermission
			}
			return []byte(value), nil
		},
	})
	if data, err := json.Marshal([]any{s, Diagnose(s)}); err != nil || strings.Contains(string(data), "PRIVATE") {
		t.Fatal("private data in observed maintenance or findings")
	}
	return s
}

func TestMaintenanceBootstrapStates(t *testing.T) {
	installed := map[string]string{configPath: `{"status_url":"https://management.example.invalid/api/status"}`, scriptPath: "PRIVATE"}
	disabled := strings.NewReplacer("State=active", "State=inactive", "State=enabled", "State=disabled", "Wed 2026-12-30 04:07:36 UTC", "").Replace(waitingTimer)
	for _, tc := range []struct {
		name        string
		files       map[string]string
		timer, unit string
		installed   bool
		want        string
		unchecked   bool
	}{
		{"new", nil, noUnit, noUnit, false, "", false},
		{"installed", installed, waitingTimer, failedService, true, "maintenance disable --plan", false},
		{"disabled", installed, disabled, failedService, true, "disabled but still installed", false},
		{"timer moved first", installed, noUnit, failedService, true, "remaining maintenance units", true},
		{"unit removed first", installed, noUnit, noUnit, true, "remaining maintenance units", true},
		{"configuration still present", map[string]string{configPath: installed[configPath]}, noUnit, noUnit, true, "remaining maintenance units", true},
		{"reload interrupted", nil, disabled, failedService, true, "remaining maintenance units", true},
		{"script only", map[string]string{scriptPath: "PRIVATE"}, noUnit, noUnit, true, "remaining maintenance units", true},
		{"timer only", nil, disabled, noUnit, true, "remaining maintenance units", true},
		{"running", installed, disabled, "LoadState=loaded\nActiveState=activating\nResult=success", true, "service running", false},
		{"unreadable configuration", map[string]string{configPath: "denied"}, noUnit, noUnit, false, "incomplete", true},
		{"missing unit evidence", nil, noUnit, "LoadState=not-found", false, "incomplete", true},
		{"stale timer", nil, "LoadState=not-found\nActiveState=active", noUnit, false, "incomplete", true},
		{"retired but scheduled", nil, noUnit + "\nNextElapseUSecRealtime=Wed 2026-12-30 04:07:36 UTC", noUnit, false, "incomplete", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := observedMaintenance(t, tc.files, tc.timer, tc.unit)
			err := s.MaintenanceBlocker()
			if s.Maintenance.Installed != tc.installed || errors.Is(err, ErrMaintenanceUnchecked) != tc.unchecked ||
				(err == nil) != (tc.want == "") || err != nil && (!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "adopt")) {
				t.Fatalf("snapshot %+v blocker %v", s, err)
			}
			if tc.name == "running" && s.Maintenance.ServiceResult != "" {
				t.Fatal("systemd's default success is not evidence that the new job succeeded")
			}
			if tc.unit == failedService {
				if s.Maintenance.ServiceResult != "exit-code" || s.Maintenance.Disabled() != (tc.timer == disabled) {
					t.Fatal(s.Maintenance)
				}
				assertStatus(t, s, "maintenance.service-result", "failed")
			}
		})
	}
}

func TestMaintenanceHistoryAndRecovery(t *testing.T) {
	const path = stateDir + "agent.json"
	id := "sha256:" + strings.Repeat("a", 64)
	completed := `{"previous_image":"` + id + `","retired_images":[]}`
	for _, record := range []struct{ component, data string }{
		{"agent", completed}, {"portainer", completed}, {"traefik", completed},
		{"agent", "{}"}, {"traefik", "{}"},
	} {
		for _, service := range []string{noUnit, "LoadState=not-found\nActiveState=failed\nResult=exit-code"} {
			s := observedMaintenance(t, map[string]string{stateDir + record.component + ".json": record.data}, noUnit, service)
			if err := s.MaintenanceBlocker(); err != nil || s.Maintenance.Installed ||
				!slices.Equal(s.Maintenance.History, []string{record.component}) || len(s.Maintenance.Pending) != 0 {
				t.Fatal(s, err)
			}
			if service != noUnit {
				assertStatus(t, s, "maintenance.service-result", "failed")
			}
			s.Containers = []Container{{Name: "portainer_agent__stacksmith_previous"}}
			if err := s.MaintenanceBlocker(); err == nil || !strings.Contains(err.Error(), "recovery") {
				t.Fatal("rollback container ignored")
			}
		}
	}
	incomplete := observedMaintenance(t, map[string]string{stateDir + "portainer.json": "{ }"}, noUnit, noUnit)
	if !errors.Is(incomplete.MaintenanceBlocker(), ErrMaintenanceUnchecked) || len(incomplete.Maintenance.History) > 0 {
		t.Fatalf("an empty Portainer record cannot establish recovery: %+v", incomplete)
	}
	assertStatus(t, incomplete, "maintenance.journal-unreadable", "unverified")
	for _, data := range []string{`{"pending":{"token":"PRIVATE"}}`, `{"pending":null}`, `{"pending":{}}`} {
		s := observedMaintenance(t, map[string]string{path: data}, noUnit, noUnit)
		if err := s.MaintenanceBlocker(); err == nil || !strings.Contains(err.Error(), "recovery") || len(s.Maintenance.History) > 0 {
			t.Fatal(s, err)
		}
		assertStatus(t, s, "maintenance.pending", "failed")
	}
	for _, data := range []string{"denied", "null", "[]", "{", `{"PRIVATE":true}`, `{"retired_images":[null]}`,
		`{"previous_image":123,"retired_images":[]}`, `{"previous_image":"PRIVATE","retired_images":[]}`,
		strings.Replace(completed, "[]", "null", 1), strings.Replace(completed, "[]", `["PRIVATE"]`, 1),
		strings.Replace(completed, "[]", `[],"retired_images":[]`, 1)} {
		s := observedMaintenance(t, map[string]string{path: data}, noUnit, noUnit)
		if !errors.Is(s.MaintenanceBlocker(), ErrMaintenanceUnchecked) || len(s.Maintenance.History) > 0 {
			t.Fatalf("ignored an unrecognized or unreadable journal: %+v", s)
		}
		assertStatus(t, s, "maintenance.journal-unreadable", "unverified")
	}
	s := observedMaintenance(t, map[string]string{path: completed, stateDir + "agent.new": "PRIVATE"}, noUnit, noUnit)
	if !errors.Is(s.MaintenanceBlocker(), ErrMaintenanceUnchecked) || len(s.Maintenance.History) > 0 {
		t.Fatalf("ignored an interrupted write: %+v", s)
	}
}
