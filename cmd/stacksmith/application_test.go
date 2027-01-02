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
	"github.com/j2-ms/stacksmith/internal/control"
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
	out.Reset()
	if code := execute(t.Context(), []string{"verify", "demo", "--catalog", root}, &out, &diag); code != 1 ||
		out.Len() != 0 || !strings.Contains(diag.String(), "--host NAME") || !strings.Contains(diag.String(), "\nsudo stacksmith verify demo\n") ||
		strings.Contains(diag.String(), root) {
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
		{"inputs", demoInputs, "none", []string{"Supply privately in Portainer", "DEMO_USER"}},
		{"mixed", demoDirectory + demoInputs + demoSecret, "proposed", []string{"DEMO_DIR", "DEMO_USER", "Stacksmith generates", "DEMO_TOKEN", path}},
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
					!strings.Contains(strings.ToLower(s), "deployment and runtime health unchecked") ||
					tc.declarations != "" && strings.Contains(s, "No variables declared") {
					t.Fatal(s)
				}
				for _, want := range tc.want {
					if !strings.Contains(s, want) {
						t.Fatalf("missing %s in %s", want, s)
					}
				}
				if tc.scope == "none" && (!strings.Contains(s, "No managed files") || strings.Contains(s, "settings file")) ||
					tc.scope == "proposed" && (strings.Contains(s, "Proposed private settings file") || !strings.Contains(s, "Host files, deployment and runtime health unchecked") ||
						!strings.Contains(out.String(), "\nstacksmith resume\n") || !strings.Contains(s, "Keep existing credentials and volumes") ||
						strings.Contains(s, "--plan") || strings.Contains(s, "sudo ")) {
					t.Fatal(s)
				}
				out.Reset()
				var p catalog.Preparation
				if code := execute(t.Context(), append(args, "--json"), &out, &diag); code != 0 || diag.Len() != 0 ||
					strings.Contains(out.String(), "PRIVATE_") || json.Unmarshal(out.Bytes(), &p) != nil ||
					p.FileStatus != tc.scope || !slices.Contains(p.Unchecked, "deployment") || !slices.Contains(p.Unchecked, "runtimeHealth") {
					t.Fatal(code, out.String(), diag.String())
				}
				out.Reset()
				if code := execute(t.Context(), append(args, "--verbose"), &out, &diag); code != 0 ||
					strings.Contains(s, p.Entry.Digest) || strings.Count(out.String(), p.Entry.Digest) != 1 ||
					strings.Contains(out.String(), "Proposed private settings file") != (tc.scope == "proposed") ||
					strings.Contains(out.String(), "PRIVATE_") || diag.Len() != 0 {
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

func TestCatalogueFollowUpKeepsTheChosenSource(t *testing.T) {
	root := appCatalogue(t, demoInputs)
	empty := t.TempDir()
	quoted := quoteArg(root, runtime.GOOS == "windows")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"catalog", "list", "--catalog", root}, 0, "stacksmith secrets list demo --catalog " + quoted},
		{[]string{"catalog", "search", "DEMO", "--catalog", empty, "--catalog", root}, 0, "stacksmith secrets list demo --catalog " + quoted},
		{[]string{"catalog", "search", "absent", "--catalog", root}, 0, "stacksmith catalog list --catalog " + quoted},
		{[]string{"catalog", "list", "--catalog", empty}, 0, "APP/stacksmith.yml"},
		{[]string{"catalog", "list", "--catalog", filepath.Join(empty, "absent")}, 1, "Catalogue folder not found"},
		{[]string{"secrets", "list", "dem", "--catalog", root}, 1, "stacksmith catalog list --catalog " + quoted},
		{[]string{"verify", "PRIVATE_INPUT", "--catalog", root}, 1, "stacksmith catalog list --catalog " + quoted},
		{[]string{"secrets", "list", "PRIVATE_INPUT", "--catalog", "PRIVATE_PATH"}, 1, "Choose an absolute path"},
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), tc.args, &out, &diag)
		result := out.String() + diag.String()
		if code != tc.code || (code == 0) != (diag.Len() == 0) || code != 0 && out.Len() != 0 ||
			!strings.Contains(result, tc.want) || strings.Contains(result, "PRIVATE_") || strings.Contains(result, "secrets list --help") {
			t.Fatalf("%v: exit %d, output %q", tc.args, code, result)
		}
	}
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"secrets", "list", "demo", "--catalog", root, "--catalog", root}, &out, &diag); code != 1 ||
		out.Len() != 0 || !strings.Contains(diag.String(), "path is repeated") || strings.Count(diag.String(), quoted) != 1 {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestCatalogueRepeatedPathKeepsDistinctSourcesAndJSON(t *testing.T) {
	root, other := appCatalogue(t, demoInputs), appCatalogue(t, demoSecret)
	quote := func(s string) string { return quoteArg(s, runtime.GOOS == "windows") }
	for _, tc := range []struct {
		query, roots []string
		visible      int
	}{
		{[]string{"list"}, []string{root, root}, 1},
		{[]string{"search", "DeMo"}, []string{root, other, root}, 2},
	} {
		args := withRoots(append([]string{"catalog"}, tc.query...), tc.roots)
		var out, diag bytes.Buffer
		for _, flags := range [][]string{nil, {"--verbose", "--ascii"}} {
			out.Reset()
			code := execute(t.Context(), append(args, flags...), &out, &diag)
			got := out.String()
			if code != 0 || diag.Len() != 0 || !strings.Contains(got, "path is repeated") ||
				strings.Contains(got, "stacksmith catalog") || strings.Contains(got, "PRIVATE_") ||
				strings.Count(got, "demo (private)") != tc.visible ||
				strings.Count(got, "stacksmith secrets list demo --catalog "+quote(root)+"\n") != 1 ||
				strings.Count(got, "stacksmith secrets list demo --catalog "+quote(other)+"\n") != tc.visible-1 ||
				strings.Contains(got, "choose one") != (tc.visible == 2) {
				t.Fatal(args, code, got, diag.String())
			}
		}
		out.Reset()
		var entries []catalog.Entry
		if code := execute(t.Context(), append(args, "--json"), &out, &diag); code != 0 ||
			diag.Len() != 0 || json.Unmarshal(out.Bytes(), &entries) != nil || len(entries) != len(tc.roots) {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}

func TestRemoteSearchRefusesUnsendableTermsBeforeReadingTheInventory(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	const list = "stacksmith catalog list --host lab --inventory 'team hosts.yml' --catalog /apps --catalog /other"
	for _, term := range []string{"private phrase", "private*", "private\nword", "https://private", strings.Repeat("a", 1001)} {
		for _, mode := range []string{"", "--verbose", "--help", "--help --verbose", "--json", "--json --verbose"} {
			args := []string{"catalog", "search", term, "--host", "lab", "--inventory", "team hosts.yml", "--catalog", "/apps", "--catalog", "/other"}
			args = append(args, strings.Fields(mode)...)
			var out, diag bytes.Buffer
			code := execute(t.Context(), args, &out, &diag)
			if code != 1 || strings.Contains(out.String()+diag.String(), "private") {
				t.Fatal(mode, code, out.String(), diag.String())
			}
			if strings.Contains(mode, "--json") {
				if diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "unsupported remote argument") {
					t.Fatal(mode, out.String(), diag.String())
				}
				continue
			}
			got := diag.String()
			if out.Len() > 0 || !strings.Contains(got, "one word or an app ID") ||
				strings.Contains(got, "1,000") != strings.Contains(mode, "--verbose") ||
				!strings.Contains(got, "\n"+list+"\n") || strings.Contains(got, "--help") {
				t.Fatal(mode, got)
			}
		}
	}
	if _, err := parse([]string{"catalog", "search", "Page Scanner"}); err != nil {
		t.Fatal("local search accepts spaces", err)
	}
}

func TestCatalogueRepeatedRemotePathKeepsOnlyOperatorArguments(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true, executable: func() string { return "./local" }}
		o := options{args: []string{"catalog", "search", "Page Scanner"}, host: "lab", inventory: "team hosts.yml", roots: []string{"/apps", "/apps"}}
		entry := catalog.Entry{ID: "peer", Name: "Page Scanner", Root: "/peer"}
		p.catalogue([]catalog.Entry{entry, entry}, o, "")
		const scope = " --host lab --inventory 'team hosts.yml' --catalog /apps\n"
		if strings.Contains(out.String(), "./local catalog") ||
			strings.Count(out.String(), "\n./local secrets list APP"+scope) != 1 ||
			strings.Contains(out.String(), "--catalog /peer") || strings.Contains(out.String(), "list peer") ||
			strings.Contains(out.String(), "choose one") || len(o.roots) != 2 {
			t.Fatal(out.String())
		}
		out.Reset()
		p.catalogue(nil, o, "")
		if strings.Count(out.String(), "\n./local catalog list"+scope) != 1 {
			t.Fatal(out.String())
		}
		out.Reset()
		o.inventory = "https://private"
		p.catalogue([]catalog.Entry{entry, entry}, o, "")
		p.catalogue(nil, o, "")
		if strings.Contains(out.String(), "./local") || strings.Contains(out.String(), "private") {
			t.Fatal(out.String())
		}
	}
}

func TestAppFolderSuggestsTheParentWithoutSearchingIt(t *testing.T) {
	root := appCatalogue(t, demoInputs)
	app := filepath.Join(root, "demo")
	t.Chdir(app)
	parent := quoteArg(root, runtime.GOOS == "windows")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"catalog", "list"}, "catalog list --catalog " + parent},
		{[]string{"catalog", "search", "Demo App", "--catalog", app, "--verbose"}, "catalog search 'Demo App' --catalog " + parent + " --verbose"},
		{[]string{"catalog", "search", "Demo App", "--catalog", app, "--catalog", app, "--ascii"}, "catalog search 'Demo App' --catalog " + parent + " --ascii"},
		{[]string{"secrets", "list", "demo", "--catalog", app, "--ascii"}, "secrets list demo --catalog " + parent + " --ascii"},
		{[]string{"verify", "demo", "--catalog", app, "--verbose"}, "secrets list demo --catalog " + parent + " --verbose"},
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), tc.args, &out, &diag)
		got := out.String() + diag.String()
		if (code == 0) != (tc.args[0] == "catalog") || !strings.Contains(got, tc.want+"\n") ||
			!strings.Contains(got, "reviewed catalogue") || strings.Contains(got, "DEMO_USER") || strings.Contains(got, "Try another name") || strings.Contains(got, "sudo ") {
			t.Fatal(tc.args, code, got)
		}
	}
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"catalog", "list", "--json"}, &out, &diag); code != 0 || diag.Len() != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(code, out.String(), diag.String())
	}
	p := printer{out: &out, width: 44}
	for _, o := range []options{{host: "remote"}, {all: true}, {roots: []string{app, root}}} {
		o.args = []string{"catalog", "list"}
		if p.suggestCatalogueParent(o) {
			t.Fatal("suggested the local parent outside the selected scope", o)
		}
	}
}

func TestApplicationCheckingExistingFiles(t *testing.T) {
	root := appCatalogue(t, demoDirectory+demoInputs+demoSecret)
	app, err := catalog.Describe([]string{root}, "demo", catalog.ServiceBase)
	if err != nil {
		t.Fatal(err)
	}
	app.FileStatus = catalog.FilesVerified
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			p.preparation(app, options{args: []string{"verify", "demo"}, verbose: verbose})
			plain := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{"Verified private settings file (0600)", app.Handoff, "DEMO_DIR", "owner 1000:1001 (0700)",
				app.Directories[0], "DEMO_TOKEN", "Inputs unchecked", "DEMO_USER", root, "Deployment and runtime health unchecked."} {
				if strings.Count(plain, want) != 1 {
					t.Fatalf("want %q once in %q", want, out.String())
				}
			}
			for _, unwanted := range []string{"For a new app", "loader", "Supply privately", "prepare ", "Generate", "PRIVATE_"} {
				if strings.Contains(plain, unwanted) {
					t.Fatal(unwanted, out.String())
				}
			}
			if strings.Contains(out.String(), app.Entry.Digest) != verbose || strings.Contains(out.String(), app.Entry.ComposePath) != verbose {
				t.Fatal(width, verbose, out.String())
			}
		}
	}
}

func TestApplicationMissingFilesAndExistingDeployment(t *testing.T) {
	const root = "/srv/reviewed apps"
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			var diag bytes.Buffer
			p := printer{out: &diag, width: width, ascii: true}
			o := options{args: []string{"plan", "prepare", "demo"}, roots: []string{root}, verbose: verbose}
			p.failure(o, control.ErrExistingApplication)
			plain := strings.Join(strings.Fields(diag.String()), " ")
			if !strings.Contains(plain, "No files created.") || !strings.Contains(plain, "credentials and volumes") ||
				!strings.Contains(diag.String(), "\nsudo stacksmith verify demo --catalog '/srv/reviewed apps'\n") ||
				strings.Contains(plain, "baseline only") != verbose || strings.Contains(plain, "apply --plan") {
				t.Fatal(diag.String())
			}
			diag.Reset()
			o.args = []string{"verify", "demo"}
			p.failure(o, catalog.ErrMissingFiles)
			plain = strings.Join(strings.Fields(diag.String()), " ")
			if !strings.Contains(plain, "Managed files missing for demo") || !strings.Contains(plain, "credentials and volumes") ||
				!strings.Contains(diag.String(), "\n"+catalog.ServiceBase+"/demo\n") ||
				!strings.Contains(diag.String(), "\nstacksmith resume\n") || !strings.Contains(plain, "type view NUMBER") ||
				strings.Contains(plain, "prepare ") || strings.Contains(plain, "apply --plan") {
				t.Fatal(diag.String())
			}
			o.host = "cedar"
			if p.applicationError(o, catalog.ErrMissingFiles) || p.applicationError(o, control.ErrExistingApplication) {
				t.Fatal("printed local recovery for a remote request")
			}
		}
	}
}

func TestApplicationVariablesStayCopyable(t *testing.T) {
	name := "DEMO_" + strings.Repeat("APPLICATION_", 6)
	app := catalog.Preparation{
		Entry:              catalog.Entry{ID: "demo", Root: "/srv/catalogue", ComposePath: "demo/docker-compose.yml"},
		Handoff:            catalog.ServiceBase + "/demo/secrets.env",
		Inputs:             []string{name + "URL", "DEMO_USER"},
		Secrets:            []string{name + "PASSWORD"},
		DirectoryVariables: []catalog.DirectoryVariable{{Variable: name + "DIR", UID: 1000, GID: 1001, Path: catalog.ServiceBase + "/demo/storage"}},
	}
	for _, width := range []int{20, 44, 80} {
		for _, status := range []string{catalog.FilesProposed, catalog.FilesVerified} {
			for _, verbose := range []bool{false, true} {
				app.FileStatus = status
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				p.preparation(app, options{verbose: verbose})
				for _, variable := range []string{app.Inputs[0], app.Inputs[1], app.Secrets[0], app.DirectoryVariables[0].Variable} {
					if strings.Count(out.String(), variable) != 1 {
						t.Fatalf("missing or repeated variable %q in %q", variable, out.String())
					}
				}
			}
		}
	}
}

func TestPreparationReceiptKeepsLocalInstructionsOutOfJSON(t *testing.T) {
	for _, status := range []string{catalog.FilesMissing, catalog.FilesVerified, catalog.FilesNone} {
		t.Run(status, func(t *testing.T) {
			const root = "/srv/reviewed apps"
			app := catalog.Preparation{
				Entry: catalog.Entry{ID: "demo", Root: root}, FileStatus: status,
				Inputs: []string{"DEMO_DOMAIN"},
			}
			if status != catalog.FilesNone {
				app.Handoff = "/var/lib/stacksmith/services/demo/secrets.env"
			}
			r := control.Receipt{
				Action: "prepare", Target: "demo", Host: "lab", Status: "applied",
				Catalogs: []string{"/other", root}, Application: &app,
			}
			data, err := json.Marshal(r)
			if err != nil || strings.Contains(string(data), "DEMO_DOMAIN") || strings.Contains(string(data), root) || strings.Contains(string(data), "secrets.env") {
				t.Fatal(err, string(data))
			}
			var out bytes.Buffer
			(printer{out: &out, width: 44, ascii: true}).receipt(r, options{})
			plain := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{"DEMO_DOMAIN", "Portainer", "Deployment and runtime health unchecked"} {
				if !strings.Contains(plain, want) {
					t.Fatal(out.String())
				}
			}
			if strings.Contains(plain, "/other") || strings.Contains(plain, "Created and verified") != (status == catalog.FilesMissing) {
				t.Fatal(out.String())
			}
			if status == catalog.FilesNone {
				if strings.Contains(plain, "settings file") || strings.Contains(plain, "secrets.env") || strings.Contains(plain, "stacksmith verify") {
					t.Fatal(out.String())
				}
			} else {
				if !strings.Contains(plain, app.Handoff) || strings.Contains(plain, "stacksmith verify") {
					t.Fatal(out.String())
				}
				out.Reset()
				(printer{out: &out, width: 44, ascii: true}).receipt(r, options{verbose: true})
				if !strings.Contains(out.String(), "\nsudo stacksmith verify demo --catalog '/srv/reviewed apps'\n") {
					t.Fatal(out.String())
				}
			}
		})
	}
}

func TestReadOnlyCatalogueCorrectionAndExistingFiles(t *testing.T) {
	root := appCatalogue(t, demoDirectory+demoInputs)
	t.Chdir(filepath.Dir(root))
	var out, diag bytes.Buffer
	code := execute(t.Context(), []string{"catalog", "search", "Page Scanner", "--catalog", filepath.Base(root), "--catalog", filepath.Base(root)}, &out, &diag)
	if code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), "catalog search 'Page Scanner' --catalog "+quoteArg(root, runtime.GOOS == "windows")+"\n") {
		t.Fatal(code, diag.String())
	}
	for _, cmd := range [][]string{{"prepare", "demo"}, {"verify", "demo"}, {"secrets", "list", "PRIVATE_INPUT"}} {
		if args, _ := (options{args: cmd, roots: []string{filepath.Base(root)}}).localCatalogueExample(); args != nil {
			t.Fatal(args)
		}
	}
	t.Chdir(root)
	diag.Reset()
	if code := execute(t.Context(), []string{"catalog", "search", "Demo", "--catalog", "demo", "--verbose"}, &out, &diag); code != 1 ||
		out.Len() != 0 || !strings.Contains(diag.String(), "catalog search Demo --catalog "+quoteArg(root, runtime.GOOS == "windows")+" --verbose\n") ||
		strings.Contains(diag.String(), filepath.Join(root, "demo")) || strings.Contains(diag.String(), "DEMO_USER") {
		t.Fatal(code, out.String(), diag.String())
	}
	diag.Reset()
	if code := execute(t.Context(), []string{"secrets", "list", "demo", "--catalog", root, "--verbose"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatal(code, diag.String())
	}
	check := strings.Index(out.String(), "sudo stacksmith verify demo")
	preview := strings.Index(out.String(), "sudo stacksmith prepare demo")
	saved := strings.Index(out.String(), "\nstacksmith resume\n")
	if saved < 0 || saved >= check || !strings.Contains(out.String(), "Missing files") || check >= preview || runtime.GOOS != "linux" && !strings.Contains(out.String(), "\nstacksmith secrets list demo --verbose\n") {
		t.Fatal(out.String())
	}
}

func TestDesktopFileComparisonKeepsInputsAndChecksTogether(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("the workstation compares its files with the Linux host")
	}
	root := appCatalogue(t, demoDirectory+demoInputs+demoSecret)
	x, err := catalog.Describe([]string{root}, "demo", control.ServiceBase)
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.preparation(x, options{verbose: true})
		s := out.String()
		start := strings.Index(s, "Supply privately")
		if start < 0 || rowsUsed(s[start:], width) > 24 || strings.Count(s, "stacksmith resume") != 1 ||
			!strings.Contains(s[start:], "DEMO_TOKEN") || !strings.Contains(s[start:], "DEMO_DIR") || !strings.Contains(s[start:], x.Entry.Digest) ||
			!strings.Contains(s[start:], "stacksmith secrets list demo --verbose") || !strings.Contains(s[start:], "sudo stacksmith prepare demo --plan") {
			t.Fatal(width, s)
		}
	}
}

func TestRemoteApplicationNamesStayOutOfSuggestedCommands(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	o := options{args: []string{"catalog", "list"}, host: "lab", inventory: "fleet.yml"}
	entry := catalog.Entry{ID: "demo", Root: "/remote", Name: "Demo", Access: "private"}
	p.catalogue([]catalog.Entry{entry}, o, "")
	p.catalogue([]catalog.Entry{entry, entry}, o, "")
	o.args = []string{"secrets", "list", "requested"}
	p.preparation(catalog.Preparation{Entry: entry, FileStatus: catalog.FilesProposed, Secrets: []string{"DEMO_KEY"}}, o)
	if !strings.Contains(out.String(), "DEMO_KEY") || !strings.Contains(out.String(), "stacksmith secrets list APP --host lab") {
		t.Fatal(out.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "stacksmith ") && (strings.Contains(line, "demo") || strings.Contains(line, "/remote") ||
			strings.Contains(line, "verify") || strings.Contains(line, "prepare")) || strings.Contains(line, "sudo ") {
			t.Fatal(line)
		}
	}
}

func TestRemoteAppFollowUpUsesOnlyTheOriginalSelection(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			o := options{args: []string{"catalog", "search", "demo"}, host: "lab", inventory: "team hosts.yml", roots: []string{"/apps"}, verbose: verbose}
			entry := catalog.Entry{ID: "demo", Root: "/apps", Name: "Example"}
			p.catalogue([]catalog.Entry{entry}, o, "")
			const scope = " --host lab --inventory 'team hosts.yml'"
			if !strings.Contains(out.String(), "\nstacksmith secrets list demo"+scope+" --catalog /apps\n") ||
				strings.Count(out.String(), "/apps") != 1 {
				t.Fatal(out.String())
			}
			out.Reset()
			o.roots = append(o.roots, "/second")
			other := entry
			other.Root = "/second"
			p.catalogue([]catalog.Entry{entry, other}, o, "")
			for _, root := range o.roots {
				if !strings.Contains(out.String(), "\nstacksmith secrets list demo --catalog "+root+scope+"\n") {
					t.Fatal(out.String())
				}
			}
			out.Reset()
			other.ID, other.Root = "peer", "/peer"
			p.catalogue([]catalog.Entry{other}, o, "")
			if !strings.Contains(out.String(), "stacksmith secrets list APP"+scope+" --catalog /apps --catalog /second\n") ||
				strings.Contains(out.String(), "secrets list peer") || strings.Contains(out.String(), "--catalog /peer") {
				t.Fatal(out.String())
			}
			for _, rows := range [][]catalog.Entry{
				{other, other},
				{entry, {ID: "demo", Root: "/peer"}},
			} {
				out.Reset()
				p.catalogue(rows, o, "")
				plain := strings.Join(strings.Fields(out.String()), " ")
				if !strings.Contains(plain, "Check the catalogue on that host.") || strings.Contains(plain, "choose one") ||
					strings.Contains(plain, "stacksmith ") || strings.Contains(plain, "Replace APP") {
					t.Fatal(out.String())
				}
			}
			out.Reset()
			o.args = []string{"secrets", "list", "demo"}
			p.preparation(catalog.Preparation{Entry: entry, FileStatus: catalog.FilesProposed}, o)
			if !strings.Contains(out.String(), "stacksmith verify demo"+scope+" --catalog /apps --catalog /second\n") ||
				strings.Contains(out.String(), "stacksmith prepare demo --plan"+scope+" --catalog /apps --catalog /second\n") != verbose ||
				strings.Contains(out.String(), "sudo ") {
				t.Fatal(out.String())
			}
			for _, bad := range []options{
				{host: "lab", inventory: "https://private"},
				{host: "lab", inventory: "team.yml", roots: []string{"/apps/../private"}},
				{host: "lab\nprivate", inventory: "team.yml"},
				{all: true, inventory: "team.yml"},
			} {
				out.Reset()
				p.catalogue([]catalog.Entry{entry}, bad, "")
				if strings.Contains(out.String(), "stacksmith ") || strings.Contains(out.String(), "private") {
					t.Fatal(out.String())
				}
			}
		}
	}
}

func TestAppHelpSeparatesLocalAndLinuxExamples(t *testing.T) {
	for _, command := range []string{"catalog", "catalog list", "catalog search", "secrets list", "verify", "prepare"} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, executable: func() string { return "./local" }}
		if err := p.help(strings.Fields(command), true); err != nil {
			t.Fatal(err)
		}
		got := strings.Join(strings.Fields(out.String()), " ")
		switch command {
		case "verify":
			if !strings.Contains(got, "./local verify paperless --host") || !strings.Contains(got, "sudo stacksmith verify paperless") {
				t.Fatal(out.String())
			}
		case "prepare":
			if !strings.Contains(got, "remote preview") || !strings.Contains(got, "sudo stacksmith prepare paperless") {
				t.Fatal(out.String())
			}
		default:
			if !strings.Contains(got, "APP/stacksmith.yml") || strings.Contains(got, "/srv/catalogue") || strings.Contains(got, "sudo ") {
				t.Fatal(command, out.String())
			}
		}
	}
}
