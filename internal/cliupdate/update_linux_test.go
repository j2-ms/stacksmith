package cliupdate

import (
	"os"
	"path/filepath"
	"testing"
)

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
	if !unitAbsent(t.Context(), "stacksmith-test-absent.service") {
		t.Fatal("cannot establish absence of the fixture unit")
	}
	if unitAbsent(t.Context(), "systemd-journald.service") {
		t.Fatal("accepted an installed unit")
	}
}
