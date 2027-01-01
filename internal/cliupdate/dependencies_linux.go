package cliupdate

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

var (
	callsCLI      = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])stacksmith([[:space:]"';&|]|$)`)
	callsServices = regexp.MustCompile(`stacksmith-maintenance\.py|/run/stacksmith(-observer)?/|stacksmith_(portainer|traefik|agent|management)|portainer_agent`)
)

// These local definitions supplement the handoff question. They cannot
// rule out remote jobs, wrappers, aliases, private user scripts or callers
// scheduled by another machine. Never print the contents of a job.
func mentionsInstallation(data []byte, cli, services bool) bool {
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' || line[0] == ';' {
			continue
		}
		if cli && callsCLI.Match(line) || services && callsServices.Match(line) {
			return true
		}
	}
	return false
}

func checkJob(path string, cli, services bool) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("cannot inspect the local job")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return errors.New("local job changed")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("cannot read the complete local job")
	}
	if mentionsInstallation(data, cli, services) {
		return errCaller
	}
	return nil
}

var errCaller = errors.New("local caller found")

func jobDirectory(dir string, systemd, cli, services bool) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		if systemd && entry.IsDir() && strings.HasSuffix(name, ".service.d") {
			if err := jobDirectory(path, false, cli, services); err != nil {
				return err
			}
			continue
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || systemd && (!strings.HasSuffix(name, ".service") ||
			slices.Contains([]string{"stacksmith-filter.service", "stacksmith-maintenance.service", "stacksmith-observer.service"}, name)) {
			continue
		}
		if err := checkJob(path, cli, services); err != nil {
			return err
		}
	}
	return nil
}

func CheckJobs(cli, services bool) RemovalChecks {
	var checks RemovalChecks
	add := func(kind string, err error) {
		if errors.Is(err, errCaller) {
			checks.Blockers = append(checks.Blockers, "a local "+kind+" job references Stacksmith. Hand it off before removal")
		} else if err != nil {
			checks.Unavailable = append(checks.Unavailable, "cannot check local "+kind+" jobs. Have their owner inspect scheduled callers")
		}
	}
	add("cron", checkJob("/etc/crontab", cli, services))
	for _, dir := range []string{"/etc/cron.d", "/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly", "/var/spool/cron", "/var/spool/cron/crontabs"} {
		add("cron", jobDirectory(dir, false, cli, services))
	}
	for _, dir := range []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system"} {
		add("systemd", jobDirectory(dir, true, cli, services))
	}
	return checks
}
