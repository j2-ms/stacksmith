package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestFirstBackupExplainsProvisioningAndMissingMount(t *testing.T) {
	path := "/etc/stacksmith/recovery/fixture.json"
	msg := MissingSettingsFor("fixture").Error()
	for _, clue := range []string{path, "check the mount", "original settings and password", "Do not initialize", "new repository only", ProvisionGuide} {
		if !strings.Contains(msg, clue) {
			t.Fatalf("missing %q in %s", clue, msg)
		}
	}
}

// Only synthetic records and disposable unprivileged files. A lookup of
// latest.json would incorrectly select another generation.
type localEvidence struct {
	records  map[string]any
	archives map[string]string
}

func (f localEvidence) inspect(t *testing.T, a attempt, selected string, impact plan.Impact) Evidence {
	t.Helper()
	return inspectEvidence(t.Context(), a.Host, a.Operation, plan.Request{Action: a.Action, Target: selected}, impact,
		func(path string, into any) error {
			if strings.HasSuffix(path, "/latest.json") {
				t.Fatal("consulted latest.json after the operation")
			}
			v, ok := f.records[path]
			if !ok {
				return os.ErrNotExist
			}
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return decodePrivate(b, into)
		}, func(path string) (*os.File, error) {
			name, ok := f.archives[path]
			if !ok {
				return nil, os.ErrNotExist
			}
			return os.Open(name)
		})
}

func TestBackupAttemptFindsOnlyItsOwnReceipt(t *testing.T) {
	r := receipt{Target: "fixture", Host: "cedar", Created: time.Now().UTC(), Source: "/private/export",
		ContainerID: strings.Repeat("1", 64), ImageID: strings.Repeat("2", 64), RepoDigest: strings.Repeat("3", 64),
		Version: "v1", Snapshot: strings.Repeat("a", 64), Checksum: strings.Repeat("b", 64)}
	a := attempt{Operation: strings.Repeat("c", 64), Host: r.Host, Target: r.Target, Action: "backup",
		Snapshot: r.Snapshot, ReceiptDigest: plan.Digest(r)}
	index, path := attemptPath(a.Target, a.Operation), private+"/"+a.Target+"/"+r.Snapshot+".json"
	f := localEvidence{records: map[string]any{index: a, path: r}}
	check := func() Evidence { return f.inspect(t, a, a.Target, plan.Impact{}) }
	if got := check(); got.State != SavedReceipt || got.Receipt != path || got.Checksum != r.Checksum || got.Snapshot != r.Snapshot || got.Archive != "" {
		t.Fatal("lost original backup", got)
	}
	// The capture returned a snapshot ID, but verification or receipt
	// publication stopped before a matching receipt was durably available.
	delete(f.records, path)
	if got := check(); got.State != Unknown || got.Problem == "" || got.Snapshot != r.Snapshot || got.Receipt != path || got.Checksum != "" {
		t.Fatal("missing receipt treated as verification", got)
	}
	changed := r
	changed.Source = "/different/export"
	f.records[path] = changed
	if got := check(); got.State != Unknown || got.Problem == "" || got.Checksum != "" {
		t.Fatal("accepted a different receipt for the same snapshot", got)
	}
	f.records[path] = r
	delete(f.records, index)
	if got := check(); got.State != Unknown || got.Receipt != "" || got.Snapshot != "" {
		t.Fatal("guessed a backup from an older record", got)
	}
}

func TestTwoStagingAttemptsForOneSnapshot(t *testing.T) {
	snapshot := strings.Repeat("a", 64)
	c := Change{Target: "fixture", Snapshot: snapshot, Source: "/mnt/repository", latest: true}
	c.describeStaging()
	dir := private + "/" + c.Target + "/"
	first := attempt{Operation: strings.Repeat("1", 64), Host: "cedar", Target: c.Target,
		Action: "restore", Snapshot: snapshot, Stage: "restore-" + snapshot[:12] + "-7352"}
	second := first
	second.Operation, second.Stage = strings.Repeat("2", 64), "restore-"+snapshot[:12]+"-4561"
	firstDir, secondDir := dir+first.Stage+"/", dir+second.Stage+"/"
	archive := archiveFixture(t, "fixture.db")
	sum := fmt.Sprintf("%x", sha256.Sum256(archive))
	v := verification{SHA256: sum, Snapshot: snapshot, Target: c.Target}
	saved, interrupted := filepath.Join(t.TempDir(), "complete"), filepath.Join(t.TempDir(), "interrupted")
	write := func(file string, b []byte) {
		t.Helper()
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(saved, archive)
	write(interrupted, archive[:len(archive)/2])
	// Both directory names match the same snapshot prefix. A newer
	// receipt even shares that prefix. Neither can supply the other marker.
	other := snapshot[:12] + strings.Repeat("b", 52)
	index := attemptPath(second.Target, second.Operation)
	marker := secondDir + "VERIFIED.json"
	file := secondDir + "fixture.tar.gz"
	f := localEvidence{records: map[string]any{
		attemptPath(first.Target, first.Operation): first, index: second,
		firstDir + "VERIFIED.json": v, dir + "latest.json": receipt{Snapshot: other},
	}, archives: map[string]string{firstDir + "fixture.tar.gz": saved, file: interrupted}}
	check := func() Evidence { return f.inspect(t, second, c.Target, c.Impact) }
	if got := f.inspect(t, first, c.Target, c.Impact); got.State != CompleteArchive || got.Archive != firstDir+"fixture.tar.gz" {
		t.Fatal("could not locate the original attempt", got)
	}
	if got := check(); got.State != IncompletePlaintext || got.Archive != file || got.Receipt != marker || got.Snapshot != snapshot || got.Checksum != "" {
		t.Fatal("incorrect association for the interrupted attempt", got)
	}
	f.records[marker] = v
	if got := check(); got.State != Unknown || got.Checksum != "" || got.Problem == "" {
		t.Fatal("accepted a partial archive with a matching marker", got)
	}
	write(interrupted, archive)
	if got := check(); got.State != CompleteArchive || got.Receipt != marker || got.Archive != file || got.Checksum != sum {
		t.Fatal("lost the attempt after verification", got)
	}
	for _, wrong := range []any{
		verification{SHA256: sum, Snapshot: other, Target: c.Target},
		verification{SHA256: sum, Snapshot: snapshot, Target: "another"},
		verification{SHA256: strings.Repeat("d", 64), Snapshot: snapshot, Target: c.Target},
		map[string]string{"snapshot": snapshot, "sha256": sum, "target": c.Target, "Target": c.Target},
	} {
		f.records[marker] = wrong
		if got := check(); got.State != Unknown || got.Checksum != "" || got.Problem == "" {
			t.Fatal("accepted a mismatched verification record", got)
		}
	}
	f.records[marker] = v
	delete(f.records, index)
	if got := check(); got.State != Unknown || got.Archive != "" || got.Receipt != "" || got.Snapshot != snapshot {
		t.Fatal("legacy staging guessed files or lost the reviewed snapshot", got)
	}
	second.Action = "recover"
	f.records[index] = second
	if got := f.inspect(t, second, c.Target+"@"+snapshot, c.Impact); got.State != CompleteArchive || got.Archive != file {
		t.Fatal("replacement-host attempt lost", got)
	}
	if got := f.inspect(t, second, c.Target+"@"+other, c.Impact); got.State != Unknown || got.Archive != "" {
		t.Fatal("replacement-host snapshot changed", got)
	}
	delete(f.archives, file)
	if got := check(); got.State != Unknown || got.Archive != file || got.Checksum != "" {
		t.Fatal("missing archive reported complete", got)
	}
}

func TestOnlyExactPrivateAttemptLinksAreUsable(t *testing.T) {
	snap := strings.Repeat("a", 64)
	a := attempt{Host: "cedar", Action: "restore", Target: "fixture", Operation: strings.Repeat("b", 64),
		Snapshot: snap, Stage: "restore-" + snap[:12] + "-456"}
	for _, change := range []func(*attempt){
		func(b *attempt) { b.Operation = strings.Repeat("c", 64) },
		func(b *attempt) { b.Target = "another" },
		func(b *attempt) { b.Host = "another" },
		func(b *attempt) { b.Action = "recover" },
		func(b *attempt) { b.Snapshot = snap[:12] + strings.Repeat("c", 52) },
		func(b *attempt) { b.Stage = "../fixture/" + a.Stage },
		func(b *attempt) { b.Stage = "restore-" + strings.Repeat("c", 12) + "-456" },
		func(b *attempt) { b.ReceiptDigest = snap },
	} {
		b := a
		change(&b)
		f := localEvidence{records: map[string]any{attemptPath(a.Target, a.Operation): b}}
		if got := f.inspect(t, a, a.Target, plan.Impact{Changes: []string{snap}}); got.State != Unknown || got.Problem == "" || got.Archive != "" || got.Receipt != "" {
			t.Fatal("trusted a foreign or malformed link", b, got)
		}
	}
	for _, changes := range [][]string{nil, {snap, strings.Repeat("d", 64)}, {snap[:12]}} {
		f := localEvidence{records: map[string]any{attemptPath(a.Target, a.Operation): a}}
		if got := f.inspect(t, a, a.Target, plan.Impact{Changes: changes}); got.State != Unknown || got.Snapshot != "" || got.Archive != "" {
			t.Fatal("guessed a selection from an ambiguous plan", got)
		}
	}
}
