package recovery

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func archiveFixture(t *testing.T, name string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: name, Size: 3, Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestArchive(t *testing.T) {
	valid := archiveFixture(t, "portainer.db")
	var stage bytes.Buffer
	if sum, err := checkArchive(bytes.NewReader(valid), &stage, true); err != nil || !sha.MatchString(sum) || !bytes.Equal(stage.Bytes(), valid) {
		t.Fatalf("readback failed: %v", err)
	}
	for _, bad := range [][]byte{
		valid[:len(valid)-1], []byte("<html>login</html>"), archiveFixture(t, "wrong.db"), archiveFixture(t, "../../portainer.db"),
	} {
		if _, err := checkArchive(bytes.NewReader(bad), io.Discard, true); err == nil {
			t.Fatal("accepted corrupt or wrong archive")
		}
	}
}

func TestRecoverySelection(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		action, target string
		interactive    bool
		problem        string
	}{
		{"backup", "portainer", true, ""},
		{"backup", "paperless@" + id, false, "Omit any snapshot ID"},
		{"backup", "", true, "backup portainer"},
		{"restore", "paperless", true, ""},
		{"restore", "paperless@" + id, true, ""},
		{"restore", "", false, "restore portainer"},
		{"recover", "paperless", true, "64-character Snapshot"},
		{"recover", "paperless", false, ""}, // legacy scripted latest
		{"recover", "paperless@" + id, true, ""},
		{"recover", "paperless@", false, "independent backup receipt"},
		{"recover", "paperless@abc", false, "plan ID"},
		{"recover", "private/value@" + id, true, "APP@SNAPSHOT"},
	} {
		err := ValidateTarget(tc.action, tc.target, tc.interactive)
		if (err == nil) != (tc.problem == "") || err != nil && (!strings.Contains(err.Error(), tc.problem) || strings.Contains(err.Error(), "private/value")) {
			t.Errorf("%s %s: %v", tc.action, tc.target, err)
		}
	}
}

func TestStagingUsesExactlyTheReviewedSettings(t *testing.T) {
	for _, action := range []string{"restore", "recover"} {
		cfg := settings{Repository: "/mnt/approved"}
		target := "demo@" + strings.Repeat("a", 64)
		s := discovery.Snapshot{Host: "cedar"}
		original, err := describe(t.Context(), s, action, target, cfg)
		if err != nil || original.ConfigDigest != plan.Digest(cfg) || original.Source != cfg.Repository {
			t.Fatal(action, err, original)
		}
		for _, changed := range []settings{{Repository: "/mnt/other"}, {Repository: cfg.Repository, Version: "2"}} {
			rebuilt, err := describe(t.Context(), s, action, target, changed)
			if err != nil || plan.Digest(original) == plan.Digest(rebuilt) {
				t.Fatal("changed settings did not invalidate the review", action, err)
			}
		}
	}
}

func TestBackupAndStagingReviews(t *testing.T) {
	if reviewPath("/srv/one  two") != "/srv/one  two" || reviewPath("/srv/unsafe\tpath") != `"/srv/unsafe\tpath"` {
		t.Fatal("review changed a private path or hid an invisible character")
	}
	for _, tc := range []struct{ target, source, scope string }{
		{"portainer", "https://mgmt.example.test", "Back up deployed apps separately"},
		{"paperless", "/srv/export.tar.gz", "Only the prepared export"},
	} {
		c := Change{Target: tc.target, Source: tc.source}
		c.Impact.Downtime = "No service restarts"
		c.describeBackup("/mnt/copies")
		checks := strings.Join(c.Impact.ReviewChecks(), " ")
		if strings.Contains(checks, "running Portainer version") != (tc.target == server) ||
			strings.Contains(checks, "configured app version") != (tc.target != server) {
			t.Fatal(tc.target, checks)
		}
		text := strings.Join(c.Impact.Review(), " ")
		for _, want := range []string{tc.source, tc.scope, "Encrypt and verify", "/mnt/copies", c.Impact.Downtime, "password"} {
			if !strings.Contains(text, want) || c.Impact.Result() != nil {
				t.Fatalf("missing %q or skipped approval: %s", want, text)
			}
		}
	}
	for _, latest := range []bool{true, false} {
		c := Change{Target: server, Snapshot: strings.Repeat("b", 64), Source: "/mnt/copies", latest: latest}
		c.describeStaging()
		checks := strings.Join(c.Impact.ReviewChecks(), " ")
		if strings.Contains(checks, "latest local receipt") != latest || strings.Contains(checks, "if a local receipt matches this snapshot") == latest {
			t.Fatal(latest, checks)
		}
		text := strings.Join(c.Impact.Review(), " ")
		for _, want := range []string{c.Snapshot, c.Source, private + "/" + server, "plaintext", "isolation", "independent receipt"} {
			if !strings.Contains(text, want) || strings.Contains(text, "latest local") != latest || c.Impact.Result() != nil {
				t.Fatalf("unclear staging review: %s", text)
			}
		}
		r := receipt{Snapshot: c.Snapshot, Checksum: "matched"}
		if c.checkStaged("matched", r, nil) != nil || c.checkStaged("wrong", r, nil) == nil {
			t.Fatal("staged archive checksum not checked against matching receipt")
		}
		if (c.checkStaged("matched", receipt{}, os.ErrNotExist) != nil) != latest ||
			(c.checkStaged("matched", receipt{Snapshot: "other"}, nil) != nil) != latest {
			t.Fatal("lost selection from latest.json or required local state for a replacement host")
		}
	}
}

func TestPortainerRequest(t *testing.T) {
	data := archiveFixture(t, "portainer.db")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/status":
			if r.Header.Get("X-API-Key") != "" {
				t.Error("status received administrator key")
			}
			io.WriteString(w, `{"Version":"2.33.1","InstanceID":"portainer-local"}`)
		case "/api/backup":
			if r.Method != "POST" || r.Header.Get("X-API-Key") != "fixture" {
				http.Error(w, "denied", 403)
				return
			}
			w.Header().Set("Content-Disposition", "attachment; filename=portainer-backup_demo.tar.gz")
			w.Write(data)
		default:
			t.Error("unexpected request")
		}
	}))
	defer srv.Close()
	a := administration{Origin: srv.URL, Server: Server{Version: "2.33.1", InstanceID: "portainer-local"}}
	if _, err := a.requestArchive(t.Context(), srv.Client(), "wrong"); err == nil {
		t.Fatal("accepted missing credentials")
	}
	body, err := a.requestArchive(t.Context(), srv.Client(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if _, err := checkArchive(body, io.Discard, true); err != nil {
		t.Fatal("backup not returned")
	}
}

func TestBackupGate(t *testing.T) {
	r := receipt{Target: "portainer", Host: "atlas", ImageID: "image", ContainerID: "active", Source: "https://server", Created: time.Now()}
	s := discovery.Snapshot{Host: "atlas", Docker: true, Containers: []discovery.Container{{Name: "stacksmith_portainer", State: "running", Kind: "portainer", ID: "active", ImageID: "image"}}}
	if !matching(r, s, "image", r.Source, r.Created) {
		t.Fatal("rejected matching receipt")
	}
	if matching(r, s, "image", r.Source, r.Created.Add(24*time.Hour)) || matching(r, s, "image", r.Source, r.Created.Add(-time.Minute)) || matching(r, s, "other", r.Source, r.Created) || matching(r, s, "image", "another", r.Created) {
		t.Fatal("wrong backup accepted")
	}
	s.Containers[0].ID = "different"
	if matching(r, s, "image", r.Source, r.Created) {
		t.Fatal("accepted backup from replaced container")
	}
	for _, url := range []string{"http://example.com", "https://key@example.com", "https://example.com/?key=secret"} {
		if _, err := (settings{Server: url}).source(server); err == nil {
			t.Errorf("accepted URL %s", url)
		}
	}
}

func fixtureRepository(t *testing.T) (context.Context, repository) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/restic"); err != nil {
		t.Skip("install restic for encrypted repository smoke test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	dir := t.TempDir()
	repo := repository{root: filepath.Join(dir, "repository"), target: server, password: filepath.Join(dir, "password")}
	random := make([]byte, 32)
	rand.Read(random)
	if err := os.WriteFile(repo.password, []byte(hex.EncodeToString(random)), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := repo.restic(ctx, "init").CombinedOutput(); err != nil {
		t.Fatalf("init %s: %v", out, err)
	}
	return ctx, repo
}

func TestRestic(t *testing.T) {
	ctx, repo := fixtureRepository(t)
	data := archiveFixture(t, "portainer.db")
	var recorded receipt
	record := func(r receipt) error { recorded = r; return nil }
	r, err := repo.save(ctx, receipt{Target: server, Version: "2.33.1", RepoDigest: "sha256:" + strings.Repeat("a", 64)}, bytes.NewReader(data), record)
	if err != nil || recorded != r {
		t.Fatal("missing attempt before successful readback", err)
	}
	var restored bytes.Buffer
	if sum, err := repo.verify(ctx, r.Snapshot, &restored); err != nil || sum != r.Checksum || !bytes.Equal(data, restored.Bytes()) {
		t.Fatalf("restore failed: %v", err)
	}
	if _, err := repo.save(ctx, receipt{Target: server}, bytes.NewReader(archiveFixture(t, "irrelevant")), record); err == nil || recorded == r || !sha.MatchString(recorded.Snapshot) {
		t.Fatal("incorrect payload must leave an attempt without passing verification")
	}
	if err := os.WriteFile(repo.password, []byte("incorrect"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.verify(ctx, r.Snapshot, io.Discard); err == nil {
		t.Fatal("bad password accepted")
	}
}
