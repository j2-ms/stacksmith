package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
)

func TestWorkChecksTheOriginalLocalCatalogueOnly(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "notes")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(app, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", "${CONTACT} ${NOTES_DIR}")
	write(".env.example", "CONTACT=\nNOTES_DIR=\n")
	const descriptor = "schemaVersion: 1\nname: Notes\nbackup: db\naccess: private\ninputs: [CONTACT]\n"
	write("stacksmith.yml", descriptor)
	item := WorkItem{Action: "prepare", Target: "notes", Status: "applied", Host: "cedar", Catalogs: []string{root}}
	check := func(status string) {
		t.Helper()
		d, err := catalog.Describe(item.Catalogs, item.Target, ServiceBase)
		if err != nil {
			t.Fatal(err)
		}
		item.Source.CatalogDigest = d.Entry.Digest
		before, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		item.checkSource("cedar")
		if item.MatchedCatalog == nil || item.MatchedCatalog.FileStatus != status ||
			!slices.Equal(item.MatchedCatalog.Inputs, []string{"CONTACT"}) {
			t.Fatal("missing declaration from the original checkout")
		}
		if after, err := json.Marshal(item); err != nil || !slices.Equal(before, after) {
			t.Fatal("local checks changed the work document")
		}
	}
	check(catalog.FilesNone)
	for _, host := range []string{"", "birch"} {
		item.checkSource(host)
		if item.MatchedCatalog != nil {
			t.Fatal("used the checkout from another host")
		}
	}
	item.Status = "uncertain"
	item.checkSource("cedar")
	if item.MatchedCatalog != nil {
		t.Fatal("assumed the preparation finished")
	}
	item.Status = "applied"
	write("stacksmith.yml", descriptor+"directories:\n  - {name: files, variable: NOTES_DIR, uid: 1000, gid: 1000}\n")
	item.checkSource("cedar")
	if item.MatchedCatalog != nil {
		t.Fatal("used a changed checkout")
	}
	check(catalog.FilesProposed)
	item.Catalogs = []string{filepath.Join(root, "missing")}
	item.checkSource("cedar")
	if item.MatchedCatalog != nil {
		t.Fatal("reused outdated evidence after losing the checkout")
	}
}
