package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
)

const demoDescriptor = "schemaVersion: 1\nname: Demo\naccess: private\nbackup: demo\n"
const demoDirectory = "directories:\n  - {name: storage, variable: DEMO_DIR, uid: 1000, gid: 1001}\n"
const demoInputs = "inputs: [DEMO_USER]\n"
const demoSecret = "secrets:\n  - {variable: DEMO_TOKEN, bytes: 32}\n"

func appCatalogue(t *testing.T, declarations string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"stacksmith.yml":     demoDescriptor + declarations,
		".env":               "DEMO_TOKEN=PRIVATE_VALUE",
		".env.example":       "DEMO_USER=PRIVATE_USER\nDEMO_DIR=\nDEMO_TOKEN=PRIVATE_TEMPLATE\n",
		"docker-compose.yml": "services:\n  demo:\n    environment: [\"${DEMO_DIR}\", \"${DEMO_USER}\", \"${DEMO_TOKEN}\"]\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDesktopVerificationNeedsTheHost(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux checks managed files on the host")
	}
	root := appCatalogue(t, demoDirectory)
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"verify", "demo", "--catalog", root, "--json"}, &out, &diag); code != 1 ||
		diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "--host NAME") || strings.Contains(out.String(), "PRIVATE_") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestCatalogueScope(t *testing.T) {
	const path = "/var/lib/stacksmith/services/demo/storage"
	for _, tc := range []struct {
		name, declarations, scope string
		want                      []string
	}{
		{"directory", demoDirectory, "proposed", []string{"DEMO_DIR", "owner 1000:1001", path}},
		{"inputs", demoInputs, "none", []string{"Operator inputs", "DEMO_USER"}},
		{"mixed", demoDirectory + demoInputs + demoSecret, "proposed", []string{"DEMO_DIR", "DEMO_USER", "Generated secret names", "DEMO_TOKEN", path}},
		{"empty", "", "none", []string{"No variables declared"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := appCatalogue(t, tc.declarations)
			commands := [][]string{{"secrets", "list", "demo"}}
			if tc.scope == "none" {
				commands = append(commands, []string{"verify", "demo"})
			}
			for _, cmd := range commands {
				args := append(cmd, "--catalog", root)
				var out, diag bytes.Buffer
				if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 {
					t.Fatal(code, diag.String())
				}
				s := strings.Join(strings.Fields(out.String()), " ")
				if strings.Contains(s, "PRIVATE_") || strings.Contains(s, "verified") ||
					!strings.Contains(s, "Deployment and runtime health unchecked") ||
					tc.declarations != "" && strings.Contains(s, "No variables declared") {
					t.Fatal(s)
				}
				for _, want := range tc.want {
					if !strings.Contains(s, want) {
						t.Fatalf("missing %s in %s", want, s)
					}
				}
				if tc.scope == "none" && (!strings.Contains(s, "No managed files") || strings.Contains(s, "handoff")) ||
					tc.scope == "proposed" && (!strings.Contains(s, "Proposed private handoff") || !strings.Contains(s, "Host files unchecked")) {
					t.Fatal(s)
				}
				out.Reset()
				var p catalog.Preparation
				if code := execute(t.Context(), append(args, "--json"), &out, &diag); code != 0 || diag.Len() != 0 ||
					strings.Contains(out.String(), "PRIVATE_") || json.Unmarshal(out.Bytes(), &p) != nil ||
					p.FileStatus != tc.scope || !slices.Contains(p.Unchecked, "deployment") || !slices.Contains(p.Unchecked, "runtimeHealth") {
					t.Fatal(code, out.String(), diag.String())
				}
				if tc.scope == "proposed" && (len(p.DirectoryVariables) != 1 || p.DirectoryVariables[0].Variable != "DEMO_DIR" ||
					p.DirectoryVariables[0].Path != path || p.DirectoryVariables[0].UID != 1000 || p.DirectoryVariables[0].GID != 1001 ||
					!slices.Contains(p.Unchecked, "managedFiles")) {
					t.Fatal(p)
				}
			}
		})
	}
}
