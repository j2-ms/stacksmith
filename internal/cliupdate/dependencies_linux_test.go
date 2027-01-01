package cliupdate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestScheduledCallerDetection(t *testing.T) {
	for _, tc := range []struct {
		line          string
		cli, services bool
	}{
		{"@daily root /usr/local/bin/stacksmith status", true, false},
		{"ExecStart=/bin/sh -c 'stacksmith doctor'", true, false},
		{"ExecStart=/path/stacksmith-recover", false, false},
		{"   # stacksmith update", false, false},
		{"; comment /run/stacksmith/docker.sock", false, false},
		{"RequiresMountsFor=/run/stacksmith-observer/health.json", false, true},
		{"*/5 * * * * root docker restart portainer_agent", false, true},
		{"ExecStart=/usr/local/libexec/stacksmith-maintenance.py", false, true},
	} {
		if mentionsInstallation([]byte(tc.line), true, false) != tc.cli ||
			mentionsInstallation([]byte(tc.line), false, true) != tc.services {
			t.Fatal(tc)
		}
	}
}

func TestSchedulerMayDependOnCLI(t *testing.T) {
	units := t.TempDir()
	unit := filepath.Join(units, "stacksmith-maintenance.service")
	for _, tc := range []struct {
		command string
		caller  bool
	}{
		{"/usr/bin/python3 /usr/local/libexec/stacksmith-maintenance.py", false},
		{"/usr/local/bin/stacksmith maintenance update", true},
	} {
		if err := os.WriteFile(unit, []byte("[Service]\nExecStart="+tc.command+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		err := jobDirectory(units, true, true, false)
		if errors.Is(err, errCaller) != tc.caller || !tc.caller && err != nil {
			t.Fatal("incorrect CLI dependency", tc.command, err)
		}
		// During service retirement, the dedicated owner and effective
		// unit checks decide whether the scheduler itself is removable.
		if err := jobDirectory(units, true, true, true); err != nil {
			t.Fatal("scheduler classified as an external caller", err)
		}
	}
}

func TestLinkedJobNeedsEvidence(t *testing.T) {
	for _, systemd := range []bool{true, false} {
		dir := t.TempDir()
		if err := os.Symlink("missing", filepath.Join(dir, "example.service")); err != nil {
			t.Fatal(err)
		}
		if err := jobDirectory(dir, systemd, true, false); !errors.Is(err, errJob) {
			t.Fatal("missing linked job treated as safe", err)
		}
	}
}

func TestUnitJobScanIgnoresActivationLinks(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"multi-user.target.wants", "default.target", "network-online.target.requires", "other.socket"} {
		if err := os.Symlink("not-a-job", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := jobDirectory(dir, true, true, false); err != nil {
		t.Fatal("non-service link treated as a job", err)
	}
}
