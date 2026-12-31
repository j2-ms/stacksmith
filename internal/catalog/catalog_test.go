package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const sample = `schemaVersion: 1
name: Test Service
access: private
backup: db
requires: [private-https]
inputs: [DEMO_HOST]
secrets:
  - variable: DEMO_SECRET
    bytes: 64
  - variable: DEMO_KEY
    prefix: sk-
    bytes: 32
directories:
  - name: queue
    variable: DEMO_DIR
    uid: 1000
    gid: 1000
`
const variables = "DEMO_SECRET=\nDEMO_KEY=\nDEMO_HOST=\nDEMO_DIR=\n"
const compose = "services:\n  demo:\n    environment: [\"${DEMO_HOST}\", \"${DEMO_SECRET:?required}\", \"${DEMO_KEY}\", \"${DEMO_DIR}\"]\n"

func testBase(t *testing.T) string {
	if runtime.GOOS == "windows" {
		// Windows preview only. Go's sandbox temporary directory can contain
		// characters intentionally rejected in Compose handoff paths.
		return "C:\\stacksmith-preview-" + t.Name()
	}
	return filepath.Join(t.TempDir(), "services")
}

func fixture(t *testing.T, manifest string) (string, string) {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, "demo")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"stacksmith.yml": manifest, "docker-compose.yml": compose, ".env.example": variables, ".env": "DEMO_KEY=DO_NOT_READ_ME",
	} {
		if err := os.WriteFile(filepath.Join(app, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root, testBase(t)
}

func TestFindAndPlan(t *testing.T) {
	root, base := fixture(t, sample)
	other, _ := fixture(t, sample)
	roots := []string{root, other}
	d, e := Describe(roots[:1], "demo", "/var/lib/stacksmith/services")
	if e != nil || d.Handoff != "/var/lib/stacksmith/services/demo/secrets.env" || len(d.Changes) != 0 || len(d.Secrets) != 2 {
		t.Fatal(d, e)
	}
	entries, err := Search(roots, "test SERVICE")
	if err != nil || len(entries) != 2 || entries[0].Digest != entries[1].Digest {
		t.Fatalf("entries = %v err = %v", entries, err)
	}
	if _, err := Plan(roots, "demo", base); err == nil {
		t.Fatal("allowed ambiguous ID")
	}
	for _, id := range []string{"..", "../demo", "/tmp/demo", "demo/", "demo\x1b", "unknown"} {
		if _, err := Plan(roots[:1], id, base); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}
	for _, path := range []string{"relative", base + "\nbad", base + "$foo", base + "/../x"} {
		if _, err := Plan(roots[:1], "demo", path); err == nil {
			t.Errorf("accepted path %q", path)
		}
	}
	p, err := Plan(roots[:1], "demo", base)
	if err != nil {
		t.Fatal(err)
	}
	if p.Handoff != filepath.Join(base, "demo", "secrets.env") || len(p.Secrets) != 2 || len(p.Inputs) != 1 || len(p.Directories) != 1 {
		t.Fatalf("%+v", p)
	}
	review := strings.Join(p.FileReview(), " ")
	for _, item := range []string{p.Handoff, p.Directories[0], "DEMO_DIR", "1000:1000", "0700", "0600", "DEMO_SECRET", "DEMO_KEY"} {
		if !strings.Contains(review, item) {
			t.Fatalf("missing %q in %q", item, review)
		}
	}
	if d.FileReview() != nil {
		t.Fatal("a catalogue-only read cannot provide an approval screen")
	}
	want := []string{"deployment", "runtimeHealth", "operatorInputs", "managedFiles"}
	if d.FileStatus != FilesProposed || !slices.Equal(d.Unchecked, want) || p.FileStatus != FilesMissing || !slices.Equal(p.Unchecked, want) {
		t.Fatalf("catalogue %s %v, plan %s %v", d.FileStatus, d.Unchecked, p.FileStatus, p.Unchecked)
	}
	withoutDigest := p
	withoutDigest.Digest = ""
	if p.Digest != digest(withoutDigest) || p.Entry.Digest != d.Entry.Digest {
		t.Fatal("expected the complete preparation and unchanged catalogue entry")
	}
	if _, err := os.Lstat(base); !os.IsNotExist(err) {
		t.Fatal("plan wrote files")
	}
	if Verify(p) == nil {
		t.Fatal("verified before preparation")
	}
	encoded, _ := json.Marshal(p)
	if strings.Contains(string(encoded), "DO_NOT_READ_ME") {
		t.Fatal("exposed private environment")
	}
	changed := p
	changed.Handoff = filepath.Join(root, "malicious")
	if Apply(changed) == nil {
		t.Fatal("accepted mutated plan")
	}
	if err := os.WriteFile(filepath.Join(root, "demo", "docker-compose.yml"), []byte(compose+"# changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if Apply(p) == nil {
		t.Fatal("accepted catalogue drift")
	}
}

func TestInputsOnlyScope(t *testing.T) {
	root, base := fixture(t, strings.Split(sample, "secrets:")[0])
	p, err := Plan([]string{root}, "demo", base)
	if err != nil || p.FileStatus != FilesNone || !slices.Equal(p.Unchecked, []string{"deployment", "runtimeHealth", "operatorInputs"}) {
		t.Fatal(p, err)
	}
	checked, err := Check([]string{root}, "demo", base)
	if err != nil || checked.Digest == "" || checked.Digest != p.Digest || !slices.Equal(checked.Unchecked, p.Unchecked) {
		t.Fatal(checked, err)
	}
}

func TestStrictManifest(t *testing.T) {
	for _, pair := range [][2]string{
		{"", "run: echo nope\n"}, {"", "---\nname: second\n"}, {"", "name: duplicate\n"},
		{"uid: 1000", "uid: 0"}, {"gid: 1000", "group: root"}, {"queue", "../../elsewhere"},
		{"schemaVersion: 1", "schemaVersion: 2"}, {"access: private", "access: unknown"},
		{"Test Service", "&bad Test Service"}, {"DEMO_HOST", "DEMO_KEY"}, {"DEMO_HOST", "UNUSED"},
		{"bytes: 64", "bytes: 0"}, {"prefix: sk-", "prefix: arbitrary"}, {"[private-https]", "[test, test]"},
	} {
		bad := strings.Replace(sample, pair[0], pair[1], 1)
		if _, err := parse([]byte(bad), []byte(variables), []byte(compose)); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
}

func TestGeneratedFormat(t *testing.T) {
	root, base := fixture(t, sample)
	p, m, err := inspect(root, "demo", base)
	if err != nil {
		t.Fatal(err)
	}
	raw := handoff(p, m)
	if !validHandoff(raw, p, m) || validHandoff(append(raw, []byte("EXTRA=...")...), p, m) {
		t.Fatal("invalid handoff validation")
	}
	if string(raw) == string(handoff(p, m)) {
		t.Fatal("repeated generation")
	}
	if !strings.Contains(string(raw), "DEMO_KEY=sk-") {
		t.Fatal("prefix missing")
	}
}

func TestDirectoryOnlyHandoff(t *testing.T) {
	manifest := strings.Split(sample, "inputs:")[0] + "directories:" + strings.Split(sample, "directories:")[1]
	root, base := fixture(t, manifest)
	p, m, err := inspect(root, "demo", base)
	if err != nil || len(p.Inputs)+len(p.Secrets) != 0 || len(p.DirectoryVariables) != 1 || p.FileStatus != FilesMissing ||
		!slices.Equal(p.Unchecked, []string{"deployment", "runtimeHealth", "managedFiles"}) {
		t.Fatal(p, err)
	}
	d := p.DirectoryVariables[0]
	raw := handoff(p, m)
	if string(raw) != "DEMO_DIR="+d.Path+"\n" || !validHandoff(raw, p, m) || validHandoff([]byte("DEMO_DIR=/other\n"), p, m) {
		t.Fatal("handoff did not match the reviewed directory")
	}
	if !strings.Contains(strings.Join(p.Changes, " "), "DEMO_DIR with owner 1000:1000") {
		t.Fatal(p.Changes)
	}
}

// Optional integration check against an independently checked-out catalogue.
func TestLocalCatalogue(t *testing.T) {
	root := os.Getenv("STACKSMITH_TEST_CATALOG")
	if root == "" {
		t.Skip("set STACKSMITH_TEST_CATALOG to a catalogue checkout")
	}
	entries, err := Search([]string{root}, "")
	if err != nil || len(entries) == 0 {
		t.Fatalf("search: %v", err)
	}
	for _, entry := range entries {
		if _, err := Plan([]string{root}, entry.ID, testBase(t)); err != nil {
			t.Errorf("%s: %v", entry.ID, err)
		}
	}
	t.Logf("validated %d apps", len(entries))
}
