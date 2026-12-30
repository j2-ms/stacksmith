package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	configPath    = "/etc/stacksmith-maintenance.json"
	scriptPath    = "/usr/local/libexec/stacksmith-maintenance.py"
	stateDir      = "/var/lib/stacksmith-maintenance/"
	TimerName     = "stacksmith-maintenance.timer"
	ServiceName   = "stacksmith-maintenance.service"
	timerFields   = "LoadState,UnitFileState,ActiveState,TimersCalendar,RandomizedDelayUSec,NextElapseUSecRealtime,NextElapseUSecMonotonic"
	serviceFields = "LoadState,ActiveState,Result,ExecMainExitTimestampMonotonic"
)

func observeMaintenance(ctx context.Context, s *Snapshot, p probes) {
	m := &s.Maintenance
	config, err := p.read(configPath)
	if err == nil {
		m.Installed = true
		if !parseSettings(config, m, true) {
			s.issue("maintenance.config-invalid")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.issue("maintenance.config-unreadable")
	}
	script, err := p.read(scriptPath)
	if err == nil && len(script) > 0 {
		m.Installed = true
		sum := sha256.Sum256(script)
		m.ScriptSHA256 = hex.EncodeToString(sum[:])
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.issue("maintenance.script-unreadable")
	}
	observeJournals(s, p.read)
	timer, err := p.run(ctx, "systemctl", "show", "--no-pager", "--all", "--property="+timerFields, TimerName)
	if err != nil || !parseTimer(timer, m) {
		s.issue("maintenance.timer-unknown")
	}
	unit, err := p.run(ctx, "systemctl", "show", "--no-pager", "--all", "--property="+serviceFields, ServiceName)
	if err != nil || !parseService(unit, m) {
		s.issue("maintenance.service-unknown")
	}
	if p.maintenancePaths != nil {
		p.maintenancePaths(s)
	}
	if m.Installed && (!m.ConfigKnown || m.ScriptSHA256 == "" || m.TimerState == "absent" || m.ServiceState == "absent") {
		s.issue("maintenance.partial")
	}
}

var (
	projectPattern = regexp.MustCompile("^[a-z0-9][a-z0-9_-]*$")
	timerPattern   = regexp.MustCompile("OnCalendar=([a-zA-Z0-9_ ./,:*~+-]{1,256});")
	delayPattern   = regexp.MustCompile("^[a-z0-9 .]{1,40}$")
)

func parseConfig(data []byte, m *Maintenance) bool {
	return parseSettings(data, m, false)
}

func parseSettings(data []byte, m *Maintenance, local bool) bool {
	var cfg struct {
		Status string `json:"status_url"`
		Core   *struct {
			Project    string
			Directory  string
			Files      []string
			AutoUpdate bool `json:"portainer_without_backup"`
		}
	}
	if json.Unmarshal(data, &cfg) != nil {
		return false
	}
	u, err := url.Parse(cfg.Status)
	if err != nil || u.Scheme != "https" || u.Path != "/api/status" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.RawPath != "" || u.Hostname() == "" {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); !identifier.MatchString(u.Hostname()) && (err != nil || ip.Zone() != "") {
		return false
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	if c := cfg.Core; c != nil {
		if !projectPattern.MatchString(c.Project) || !strings.HasPrefix(c.Directory, "/") || len(c.Files) == 0 {
			return false
		}
		for _, f := range c.Files {
			if !strings.HasPrefix(f, "/") {
				return false
			}
		}
		m.Core = true
		m.ProjectAccess = "unverified"
		if local && state.CheckPath(c.Directory, false) == nil {
			m.ProjectAccess = "protected"
			for _, path := range c.Files {
				fi, e := os.Lstat(path)
				if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0022 != 0 || !rootOwned(fi) || state.CheckPath(filepath.Dir(path), false) != nil {
					m.ProjectAccess = "unverified"
				}
			}
		}
		m.PortainerAutoUpdate = c.AutoUpdate
		m.Project = c.Project
	}
	m.ConfigKnown = true
	m.StatusURL = "https://" + u.Host + "/api/status"
	return true
}

func properties(out []byte) map[string]string {
	props := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if _, duplicate := props[k]; !ok || duplicate && k != "TimersCalendar" {
			return nil
		}
		props[k] = v
	}
	return props
}

// Use the actual next elapse, including jitter. TimersCalendar also contains
// a per-rule estimate which may remain populated after the timer is stopped.
// --all preserves an explicit empty value. Missing evidence stays unknown.
func nextRun(props map[string]string) (string, bool) {
	stamp, present := props["NextElapseUSecRealtime"]
	if !present || !slices.Contains([]string{"0", "infinity"}, props["NextElapseUSecMonotonic"]) {
		return "", false
	}
	if stamp == "" {
		return "", true
	}
	const layout = "Mon 2006-01-02 15:04:05 UTC"
	when, err := time.Parse(layout, stamp)
	if err != nil || when.Format(layout) != stamp {
		return "", false
	}
	return when.Format(time.RFC3339), true
}

func parseTimer(data []byte, m *Maintenance) bool {
	props := properties(data)
	switch props["LoadState"] {
	case "not-found":
		if props["ActiveState"] != "inactive" || props["UnitFileState"] != "" || props["TimersCalendar"] != "" ||
			props["NextElapseUSecRealtime"] != "" || !slices.Contains([]string{"", "0", "infinity"}, props["NextElapseUSecMonotonic"]) {
			return false
		}
		m.TimerKnown = true
		m.TimerState = "absent"
		m.NextRunKnown = true
		return true
	case "loaded":
		m.Installed = true
	default:
		return false
	}
	if !slices.Contains([]string{"active", "inactive", "failed"}, props["ActiveState"]) ||
		!slices.Contains([]string{"enabled", "disabled", "enabled-runtime"}, props["UnitFileState"]) {
		return false
	}
	m.TimerKnown = true
	m.TimerFileState, m.TimerState = props["UnitFileState"], props["ActiveState"]
	m.Enabled = strings.HasPrefix(m.TimerFileState, "enabled")
	m.Active = m.TimerState == "active"
	m.NextRun, m.NextRunKnown = nextRun(props)
	if !m.Active && m.NextRun != "" {
		// A stopped timer cannot have a waiting job. Do not certify
		// either a next run or a safe shutdown from conflicting evidence.
		m.NextRun, m.NextRunKnown = "", false
	}
	var schedules []string
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "TimersCalendar=") {
			continue
		}
		for _, match := range timerPattern.FindAllStringSubmatch(line, -1) {
			schedules = append(schedules, strings.TrimSpace(match[1]))
		}
	}
	sort.Strings(schedules)
	m.Schedule = strings.Join(schedules, ", ")
	if delay := props["RandomizedDelayUSec"]; delayPattern.MatchString(delay) {
		m.RandomDelay = delay
	}
	return m.Schedule != "" && m.NextRunKnown
}

func parseService(data []byte, m *Maintenance) bool {
	props := properties(data)
	active := props["ActiveState"]
	if props["LoadState"] == "not-found" && active == "inactive" {
		m.ServiceState = "absent"
		return true
	}
	// A failed service can stay resident after its unit has been retired.
	// Retain its failure evidence without classifying it as a live job.
	if props["LoadState"] == "not-found" && active == "failed" {
		m.ServiceState = "absent"
	} else if props["LoadState"] == "loaded" {
		m.Installed = true
		if !slices.Contains([]string{"active", "activating", "deactivating", "reloading", "inactive", "failed"}, active) {
			return false
		}
		m.ServiceState = active
	} else {
		return false
	}
	result := props["Result"]
	if !identifier.MatchString(result) || active == "failed" && result == "success" {
		return false
	}
	// systemd initializes Result to success even before the first run.
	exitTime, _ := strconv.ParseUint(props["ExecMainExitTimestampMonotonic"], 10, 64)
	if result != "success" || exitTime > 0 && active == "inactive" {
		m.ServiceResult = result
	}
	return true
}

// MaintenanceJournals reports component names only. A pending transaction
// and an unreadable journal are different removal blockers.
func MaintenanceJournals() (pending, unreadable []string) {
	pending, unreadable, _ = checkJournals(readFile)
	return pending, unreadable
}

func observeJournals(s *Snapshot, read func(string) ([]byte, error)) {
	pending, unreadable, history := checkJournals(read)
	s.Maintenance.Pending = append(s.Maintenance.Pending, pending...)
	s.Maintenance.History = history
	if len(unreadable) > 0 {
		s.issue("maintenance.journal-unreadable")
	}
}

func checkJournals(read func(string) ([]byte, error)) (pending, unreadable, history []string) {
	for _, comp := range []string{"agent", "portainer", "traefik"} {
		// The updater fsyncs .new before replacing .json. If interrupted,
		// even a readable old record cannot establish the outcome.
		_, staging := read(stateDir + comp + ".new")
		uncertain := !errors.Is(staging, fs.ErrNotExist)
		data, err := read(stateDir + comp + ".json")
		if !errors.Is(err, fs.ErrNotExist) {
			var record map[string]json.RawMessage
			switch {
			case err != nil || json.Unmarshal(data, &record) != nil || record == nil:
				uncertain = true
			case record["pending"] != nil:
				pending = append(pending, comp)
			case !completedRecord(comp, data):
				uncertain = true
			case !uncertain:
				history = append(history, comp)
			}
		}
		if uncertain {
			unreadable = append(unreadable, comp)
		}
	}
	return pending, unreadable, history
}

var historyImage = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// The caller has already checked for a complete JSON object and any pending
// key. Only Agent and Traefik can roll back without prior image history and
// leave an empty object. Failed Portainer migrations require manual recovery.
func completedRecord(component string, data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	_, _ = d.Token()
	var previous string
	var retired []string
	for d.More() {
		key, _ := d.Token()
		switch key {
		case "previous_image":
			if previous != "" || d.Decode(&previous) != nil || !historyImage.MatchString(previous) {
				return false
			}
		case "retired_images":
			if retired != nil || d.Decode(&retired) != nil || retired == nil {
				return false
			}
			for _, image := range retired {
				if !historyImage.MatchString(image) {
					return false
				}
			}
		default:
			return false
		}
	}
	if previous == "" && retired == nil {
		return component == "agent" || component == "traefik"
	}
	return previous != "" && retired != nil
}

// A unit may still be on disk after a partial uninstall or before a daemon
// reload. Do not promote a stale manager report to evidence of retirement.
func checkMaintenancePaths(s *Snapshot) {
	m := &s.Maintenance
	for _, entry := range []struct{ name, state string }{{TimerName, m.TimerState}, {ServiceName, m.ServiceState}} {
		if entry.state != "absent" {
			continue
		}
		for _, dir := range []string{"/etc/systemd/system/", "/run/systemd/system/"} {
			for _, path := range []string{dir + entry.name, dir + entry.name + ".d", dir + "timers.target.wants/" + entry.name} {
				if _, err := os.Lstat(path); err == nil {
					m.Installed = true
				} else if !errors.Is(err, fs.ErrNotExist) {
					s.issue("maintenance.partial")
				}
			}
		}
	}
	if err := state.CheckPrivateDir(strings.TrimSuffix(stateDir, "/")); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			s.issue("maintenance.journal-unreadable")
		} else if !m.Installed && !maintenanceLockIdle() {
			s.issue("maintenance.lock-unavailable")
		}
	}
}

func (m Maintenance) ServiceRunning() bool {
	return m.ServiceState != "" && m.ServiceState != "absent" && m.ServiceState != "inactive" && m.ServiceState != "failed"
}

func (m Maintenance) Disabled() bool {
	return m.TimerKnown && !m.Enabled && !m.Active && m.TimerFileState == "disabled" && m.TimerState == "inactive" && m.NextRunKnown && m.NextRun == ""
}

var ErrMaintenanceUnchecked = errors.New("maintenance evidence incomplete")

// MaintenanceBlocker is shared by early readiness and bootstrap. Completed
// records never transfer ownership and are never input to a new updater.
func (s Snapshot) MaintenanceBlocker() error {
	m := s.Maintenance
	switch {
	case len(m.Pending) > 0 || slices.ContainsFunc(s.Containers, func(c Container) bool { return c.Name == "portainer_agent__stacksmith_previous" }):
		return errors.New("maintenance recovery required. Preserve the transaction journal, rollback containers and original images")
	case m.ServiceRunning():
		return errors.New("maintenance service running. Let it finish, then check status and recovery before setup")
	case hasIssue(s, "maintenance.journal-unreadable"):
		return fmt.Errorf("%w. Check the private maintenance journal and interrupted writes before recovery", ErrMaintenanceUnchecked)
	case hasIssue(s, "maintenance.lock-unavailable"):
		return fmt.Errorf("%w. Maintenance lock busy or unavailable. Check for a running updater", ErrMaintenanceUnchecked)
	case hasIssue(s, "maintenance.partial"):
		return fmt.Errorf("%w. Inspect remaining maintenance units, script and configuration with their owner before completing retirement", ErrMaintenanceUnchecked)
	case !m.TimerKnown || m.TimerState == "" || m.ServiceState == "" || hasIssue(s, "remote.journals-unverified") ||
		slices.ContainsFunc(s.Issues, func(id string) bool { return strings.HasPrefix(id, "maintenance.") }):
		return fmt.Errorf("%w. Check systemd and private files with authorized status on the host", ErrMaintenanceUnchecked)
	case m.Disabled():
		return errors.New("maintenance is disabled but still installed. Review the maintenance retirement guide before a fresh bootstrap")
	case m.Installed || m.TimerState != "absent" || m.ServiceState != "absent":
		return errors.New("maintenance is installed. Review maintenance disable --plan and retire the updater separately before a fresh bootstrap")
	}
	return nil
}
