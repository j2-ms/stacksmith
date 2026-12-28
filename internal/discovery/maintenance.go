package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/j2-ms/stacksmith/internal/state"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	configPath = "/etc/stacksmith-maintenance.json"
	scriptPath = "/usr/local/libexec/stacksmith-maintenance.py"
	stateDir   = "/var/lib/stacksmith-maintenance/"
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
	timer, err := p.run(ctx, "systemctl", "show", "--no-pager", "--property=LoadState,UnitFileState,ActiveState,TimersCalendar,RandomizedDelayUSec", "stacksmith-maintenance.timer")
	if err != nil || !parseTimer(timer, m) {
		s.issue("maintenance.timer-unknown")
	}
	unit, err := p.run(ctx, "systemctl", "show", "--no-pager", "--property=LoadState,Result", "stacksmith-maintenance.service")
	props := properties(unit)
	switch {
	case err != nil:
		s.issue("maintenance.service-unknown")
	case props["LoadState"] == "loaded":
		m.Installed = true
		if result := props["Result"]; identifier.MatchString(result) {
			m.ServiceResult = result
		}
	case props["LoadState"] != "not-found" || m.Installed:
		s.issue("maintenance.service-unknown")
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
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			props[k] = v
		}
	}
	return props
}

// Ignore next-elapse timestamps. The same schedule must survive a fresh plan.
func parseTimer(data []byte, m *Maintenance) bool {
	props := properties(data)
	switch props["LoadState"] {
	case "not-found":
		m.TimerKnown = true
		return true
	case "loaded":
		m.Installed = true
	default:
		return false
	}
	if props["ActiveState"] == "" || props["UnitFileState"] == "" {
		return false
	}
	m.TimerKnown = true
	m.Enabled = strings.HasPrefix(props["UnitFileState"], "enabled")
	m.Active = props["ActiveState"] == "active"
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
	return m.Schedule != ""
}

// MaintenanceJournals reports component names only. A pending transaction
// and an unreadable journal are different removal blockers.
func MaintenanceJournals() (pending, unreadable []string) {
	pending, unreadable, _ = checkJournals(readFile)
	return pending, unreadable
}

func observeJournals(s *Snapshot, read func(string) ([]byte, error)) {
	pending, unreadable, installed := checkJournals(read)
	s.Maintenance.Installed = s.Maintenance.Installed || installed
	s.Maintenance.Pending = append(s.Maintenance.Pending, pending...)
	if len(unreadable) > 0 {
		s.issue("maintenance.journal-unreadable")
	}
}

func checkJournals(read func(string) ([]byte, error)) (pending, unreadable []string, installed bool) {
	for _, comp := range []string{"agent", "portainer", "traefik"} {
		data, err := read(stateDir + comp + ".json")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var state map[string]json.RawMessage
		if err != nil || json.Unmarshal(data, &state) != nil || state == nil {
			unreadable = append(unreadable, comp)
			continue
		}
		installed = true
		if _, ok := state["pending"]; ok {
			pending = append(pending, comp)
		}
	}
	return pending, unreadable, installed
}
