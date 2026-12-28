package cliupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCanceledUpdateStopsBeforeRename(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := (Change{}).Apply(ctx)
	if !errors.Is(err, ErrBeforeChange) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBackupAfterInterruptedPublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stacksmith")
	backup := path + ".previous"
	if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	expected, err := fileDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	// The backup is durable but the process died before rename.
	for range 2 {
		if err := preserve(path, backup, expected); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path+".next", []byte("new"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
	expected, err = fileDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := preserve(path, backup, expected); err == nil {
		t.Fatal("overwrote another backup")
	}
	if b, err := os.ReadFile(backup); err != nil || string(b) != "old" {
		t.Fatal("lost rollback binary", err)
	}
	if err := os.Symlink(path, backup+".link"); err != nil {
		t.Fatal(err)
	}
	if err := preserve(path, backup+".link", expected); err == nil {
		t.Fatal("followed backup symlink")
	}
}

// Run only on the disposable systemd runner. A missing service and a failed
// systemctl call must lead to different removal decisions.
func TestUnitAbsenceOnSystemd(t *testing.T) {
	if os.Getenv("STACKSMITH_TEST_SYSTEMD") != "1" {
		t.Skip("needs the isolated Linux runner")
	}
	if present, known := unitStatus(t.Context(), "stacksmith-test-absent.service"); present || !known {
		t.Fatal("cannot establish absence of the fixture unit")
	}
	if present, known := unitStatus(t.Context(), "systemd-journald.service"); !present || !known {
		t.Fatal("accepted an installed unit")
	}
}

func TestUnitEvidence(t *testing.T) {
	for _, tc := range []struct {
		output         string
		present, known bool
	}{
		{"LoadState=not-found\nActiveState=inactive\nUnitFileState=\n", false, true},
		{"LoadState=loaded\nActiveState=inactive\nUnitFileState=static\n", true, true},
		{"LoadState=loaded\nActiveState=active\n", true, true},
		{"LoadState=not-found\n", false, false},
		{"ActiveState=inactive\n", false, false},
		{"LoadState=not-found\nActiveState=inactive\nprivate-data\n", false, false},
		{"", false, false},
	} {
		if present, known := parseUnit([]byte(tc.output)); present != tc.present || known != tc.known {
			t.Errorf("unit evidence %q = %v/%v", tc.output, present, known)
		}
	}
}
