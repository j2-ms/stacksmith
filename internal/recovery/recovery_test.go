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
	r, err := repo.save(ctx, receipt{Target: server, Version: "2.33.1", RepoDigest: "sha256:" + strings.Repeat("a", 64)}, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var restored bytes.Buffer
	if sum, err := repo.verify(ctx, r.Snapshot, &restored); err != nil || sum != r.Checksum || !bytes.Equal(data, restored.Bytes()) {
		t.Fatalf("restore failed: %v", err)
	}
	if _, err := repo.save(ctx, receipt{Target: server}, bytes.NewReader(archiveFixture(t, "irrelevant"))); err == nil {
		t.Fatal("approved incorrect payload")
	}
	if err := os.WriteFile(repo.password, []byte("incorrect"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.verify(ctx, r.Snapshot, io.Discard); err == nil {
		t.Fatal("bad password accepted")
	}
}
