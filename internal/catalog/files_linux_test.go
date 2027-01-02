package catalog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOnce(t *testing.T) {
	root, base := fixture(t, strings.Split(sample, "directories:")[0])
	plan := func() (Preparation, error) { return Plan([]string{root}, "demo", base) }
	p, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(p); err != nil {
		t.Fatal(err)
	}
	if err := Verify(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p.Handoff)
	if err != nil {
		t.Fatal(err)
	}
	next, err := plan()
	if err != nil || len(next.Changes) != 0 {
		t.Fatalf("replan: %v %v", next, err)
	}
	if err := Apply(next); err != nil {
		t.Fatal(err)
	}
	if err := Apply(p); err == nil {
		t.Fatal("accepted stale apply")
	}
	again, _ := os.ReadFile(p.Handoff)
	if string(raw) != string(again) {
		t.Fatal("secret changed")
	}
	output, _ := json.Marshal(next)
	if strings.Contains(string(output), strings.SplitN(strings.Split(string(raw), "\n")[0], "=", 2)[1]) {
		t.Fatal("value disclosed")
	}
	if err := os.Chmod(p.Handoff, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := plan(); err == nil {
		t.Fatal("group-readable file accepted")
	}
	if err := os.Chmod(p.Handoff, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p.Handoff, p.Handoff+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := plan(); err == nil {
		t.Fatal("hardlinked file accepted")
	}
	if err := os.Remove(p.Handoff); err != nil {
		t.Fatal(err)
	}
	if _, err := plan(); err == nil {
		t.Fatal("willing to regenerate a missing secret")
	}
}

func TestCheckOnlyReportsVerifiedFiles(t *testing.T) {
	root, base := fixture(t, strings.Split(sample, "directories:")[0])
	roots := []string{root}
	check := func() (Preparation, error) { return Check(roots, "demo", base) }
	p, err := Plan(roots, "demo", base)
	if err != nil || p.FileStatus != FilesMissing {
		t.Fatal(p, err)
	}
	if _, err := check(); !errors.Is(err, ErrMissingFiles) || err.Error() != "managed files missing for demo. Check the host and existing deployment before preparing anything" {
		t.Fatal(err)
	}
	if err := Apply(p); err != nil {
		t.Fatal(err)
	}
	got, err := check()
	if err != nil || got.FileStatus != FilesVerified || got.Handoff != p.Handoff || len(got.Changes) != 0 ||
		!slices.Equal(got.Unchecked, []string{"deployment", "runtimeHealth", "operatorInputs"}) {
		t.Fatal(got, err)
	}
	// Describing a catalogue never infers that the handoff exists.
	proposed, err := Describe(roots, "demo", base)
	if err != nil || proposed.FileStatus != FilesProposed {
		t.Fatal(proposed, err)
	}
	if err := os.WriteFile(p.Handoff, []byte("DEMO_SECRET=PRIVATE_VALUE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := check(); err == nil || !strings.Contains(err.Error(), "does not match") || strings.Contains(err.Error(), "PRIVATE_") {
		t.Fatal(err)
	}
	if err := os.Remove(p.Handoff); err != nil {
		t.Fatal(err)
	}
	if _, err := check(); err == nil || errors.Is(err, ErrMissingFiles) || !strings.Contains(err.Error(), "handoff missing") {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p.Handoff); !os.IsNotExist(err) {
		t.Fatal("check recreated a missing handoff")
	}
}

func TestLinkRefusal(t *testing.T) {
	root, base := fixture(t, sample)
	plan := func() error { _, err := Plan([]string{root}, "demo", base); return err }
	if err := os.Symlink(t.TempDir(), base); err != nil {
		t.Fatal(err)
	}
	if plan() == nil {
		t.Fatal("accepted linked base")
	}
	if err := os.Remove(base); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "demo", "stacksmith.yml")
	if err := os.Rename(manifest, manifest+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(manifest+".old", manifest); err != nil {
		t.Fatal(err)
	}
	if plan() == nil {
		t.Fatal("accepted linked manifest")
	}
}

func TestDirectories(t *testing.T) {
	if os.Geteuid() != 0 && (os.Geteuid() != 1000 || os.Getegid() != 1000) {
		t.Skip("exercise owner assignment as root or 1000:1000")
	}
	root, base := fixture(t, sample)
	p, err := Plan([]string{root}, "demo", base)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(p); err != nil {
		t.Fatal(err)
	}
	if err := checkDirectory(p.Directories[0], 1000, 1000); err != nil {
		t.Fatal(err)
	}
	got, err := Check([]string{root}, "demo", base)
	if err != nil || got.FileStatus != FilesVerified || len(got.DirectoryVariables) != 1 ||
		got.DirectoryVariables[0].Path != p.Directories[0] || got.DirectoryVariables[0].UID != 1000 || got.DirectoryVariables[0].GID != 1000 {
		t.Fatal(got, err)
	}
	if err := os.Chmod(p.Directories[0], 0770); err != nil {
		t.Fatal(err)
	}
	if Verify(p) == nil {
		t.Fatal("unexpected directory mode")
	}
}
