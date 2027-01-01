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

	"github.com/j2-ms/stacksmith/internal/state"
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

var (
	errCaller = errors.New("local caller found")
	errJob    = errors.New("cannot inspect the local job")
)

// A systemd alias or a linked cron script can point outside the directories
// we enumerate. Resolve names only. Never open a device, a proc entry or a
// target writable by other accounts. A mask has no program to inspect.
func linkedJob(path string, link os.FileInfo) (string, os.FileInfo, error) {
	if link.Sys().(*syscall.Stat_t).Uid != 0 || state.CheckPath(filepath.Dir(path), false) != nil {
		return "", nil, errJob
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, errJob
	}
	if target == "/dev/null" {
		return "", nil, nil
	}
	roots := []string{"/etc/", "/usr/", "/lib/", "/opt/", "/srv/", "/run/systemd/"}
	if !slices.ContainsFunc(roots, func(prefix string) bool { return strings.HasPrefix(target, prefix) }) ||
		state.CheckPath(filepath.Dir(target), false) != nil {
		return "", nil, errJob
	}
	fi, err := os.Lstat(target)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0022 != 0 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return "", nil, errJob
	}
	return target, fi, nil
}

func checkJob(path string, cli, services bool) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	source := path
	if err == nil && fi.Mode()&os.ModeSymlink != 0 {
		path, fi, err = linkedJob(path, fi)
		if err != nil || path == "" {
			return err
		}
		if cli && path == binary {
			return errCaller
		}
	}
	if err != nil || !fi.Mode().IsRegular() {
		return errJob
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
	if source != path {
		now, err := filepath.EvalSymlinks(source)
		if err != nil || now != path {
			return errJob
		}
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(fi, current) || fi.Sys().(*syscall.Stat_t).Ctim != current.Sys().(*syscall.Stat_t).Ctim {
		return errJob
	}
	if mentionsInstallation(data, cli, services) {
		return errCaller
	}
	return nil
}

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
		// Filter and observer units always block CLI removal. A verified
		// service retirement checks all three units separately. An
		// independently customized scheduler can itself call the CLI.
		if entry.IsDir() || systemd && (!strings.HasSuffix(name, ".service") ||
			name == "stacksmith-filter.service" || name == "stacksmith-observer.service" ||
			services && name == "stacksmith-maintenance.service") {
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
