package main

import (
	"bufio"
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
)

func TestCatalogueOpensHereAndKeepsTheSelection(t *testing.T) {
	t.Chdir(appCatalogue(t, demoInputs+demoSecret))
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			var out, diag bytes.Buffer
			input := "8\n1\n\n"
			comparisonPrompts := 0
			if !verbose {
				// An out-of-range number leaves the selected app open.
				input = "8\n1\n0\n?\n\n"
				comparisonPrompts = 2
			}
			g := newGuide(t.Context(), strings.NewReader(input),
				printer{out: &out, width: width}, printer{out: &diag, width: width}, options{})
			var reads []string
			g.run = func(ctx context.Context, o options) (any, int, error) {
				cmd := strings.Join(o.args, " ")
				if cmd != "catalog list" && cmd != "secrets list demo" || o.verbose != verbose || o.all || o.host != "" {
					t.Fatalf("unexpected follow-up: %+v", o)
				}
				reads = append(reads, cmd)
				return dispatch(ctx, o)
			}
			code := g.startTask(options{args: []string{"catalog"}, verbose: verbose}, true)
			plain := strings.Join(strings.Fields(out.String()), " ")
			if code != 0 || !slices.Equal(reads, []string{"catalog list", "secrets list demo"}) ||
				!strings.Contains(strings.Join(strings.Fields(diag.String()), " "), "Choose a listed") || strings.Count(plain, "1 app") != 1 ||
				strings.Count(plain, "1 demo (private)") != 2 || strings.Count(plain, "DEMO_TOKEN") != 1 ||
				strings.Count(plain, "DEMO_USER") != 1 || strings.Contains(plain, "Backup method") != verbose ||
				strings.Count(plain, "App file fingerprint") != 1 ||
				strings.Count(plain, "? for file comparison") != comparisonPrompts ||
				strings.Count(plain, "sudo ") != 2 || !strings.Contains(plain, "On the Linux Docker host") ||
				!strings.Contains(plain, "sudo stacksmith verify demo") || !strings.Contains(plain, "sudo stacksmith prepare demo --plan") {
				t.Fatal(code, reads, out.String(), diag.String())
			}
			for _, hidden := range []string{"Absolute catalogue path", "PRIVATE_", "Review file preparation", "demo - Demo"} {
				if strings.Contains(plain, hidden) {
					t.Fatal(hidden, out.String())
				}
			}
		}
	}
}

func TestFileComparisonKeepsInputsInView(t *testing.T) {
	t.Chdir(appCatalogue(t, demoInputs+demoSecret+demoDirectory))
	for _, width := range []int{44, 80} {
		var out, diag bytes.Buffer
		g := newGuide(t.Context(), strings.NewReader("1\n?\n\n"),
			printer{out: &out, width: width}, printer{out: &diag, width: width}, options{})
		code := g.startTask(options{args: []string{"catalog"}}, true)
		screen := out.String()
		start := strings.Index(screen, "Supply privately")
		// Include the operator's echoed question and newline, absent from
		// this in-memory reader. The CLI's prompt precedes that input.
		if code != 0 || start < 0 || rowsUsed(screen[start:], width)+1 > 24 || strings.Count(screen, "stacksmith resume") != 1 {
			t.Fatal(width, code, screen, diag.String())
		}
		for _, part := range []string{"DEMO_USER", "DEMO_TOKEN", "DEMO_DIR", "App file fingerprint", "sudo stacksmith verify demo"} {
			if strings.Count(screen[start:], part) != 1 {
				t.Fatal(width, part, screen)
			}
		}
	}
}

func TestCatalogueUsesTheListedSource(t *testing.T) {
	// These are mock entries. Keep all six on one page even when the
	// Windows test runner supplies a very long temporary directory.
	dir := filepath.Join(filepath.VolumeName(t.TempDir())+string(filepath.Separator), "apps")
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "O'Neil & Co")
	entries := []catalog.Entry{
		{ID: "demo", Root: first, Digest: strings.Repeat("a", 64)}, {ID: "demo", Root: second, Digest: strings.Repeat("b", 64)},
		{ID: "--help", Root: second}, {ID: "app\nname", Root: first},
		{ID: "demo", Root: dir}, {ID: "demo", Root: first + "\n"},
	}
	var out, diag bytes.Buffer
	g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader("0\n7\n8\n3\n4\n5\n6\n2\n\n\n")),
		p: printer{out: &out, width: 96, guided: true}, diag: printer{out: &diag, width: 44}}
	calls := 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		calls++
		if !slices.Equal(o.args, []string{"secrets", "list", "demo"}) || !slices.Equal(o.roots, []string{second}) {
			t.Fatalf("unexpected follow-up: %+v", o)
		}
		return catalog.Preparation{Entry: entries[1], Inputs: []string{"DEMO_USER"}}, 0, nil
	}
	o := options{args: []string{"catalog", "list"}, roots: []string{first, second, first + "\n"}}
	if err := g.browseApps(entries, o); err != nil || calls != 1 || !strings.Contains(out.String(), "2 demo") ||
		!strings.Contains(out.String(), "DEMO_USER") || strings.Contains(out.String(), "stacksmith secrets") ||
		strings.Count(diag.String(), "Choose a listed") != 3 || strings.Count(diag.String(), "Check the selected") != 4 {
		t.Fatal(err, calls, out.String(), diag.String())
	}
}

func TestCatalogueRepeatedPathKeepsNumbersBoundToTheShownSources(t *testing.T) {
	first, second := appCatalogue(t, demoInputs), appCatalogue(t, demoSecret)
	for _, verbose := range []bool{false, true} {
		var out, diag bytes.Buffer
		g := newGuide(t.Context(), strings.NewReader("3\n2\n*\n1\ndemo\n2\n\n"),
			printer{out: &out, width: 44}, printer{out: &diag, width: 44}, options{})
		var opened []string
		g.run = func(ctx context.Context, o options) (any, int, error) {
			switch strings.Join(o.args, " ") {
			case "catalog list":
			case "secrets list demo":
				if len(o.roots) != 1 {
					t.Fatal(o.roots)
				}
				opened = append(opened, o.roots[0])
			default:
				t.Fatal(o.args)
			}
			return dispatch(ctx, o)
		}
		o := options{args: []string{"catalog"}, roots: []string{first, second, first}, verbose: verbose}
		code := g.startTask(o, true)
		plain := strings.Join(strings.Fields(out.String()), " ")
		if code != 0 || !slices.Equal(opened, []string{second, first, second}) || strings.Count(plain, "path is repeated") != 1 ||
			strings.Count(plain, "2 apps") != 3 || strings.Contains(plain, "3 demo") || strings.Contains(plain, "PRIVATE_") ||
			!strings.Contains(diag.String(), "Choose a listed number") || !slices.Equal(o.roots, []string{first, second, first}) {
			t.Fatal(code, opened, plain, diag.String())
		}
	}
}

func TestCatalogueChangesExplainHowToReload(t *testing.T) {
	root := t.TempDir()
	entry := catalog.Entry{ID: "demo", Name: "Demo", Root: root, Digest: strings.Repeat("a", 64)}
	revised := entry
	revised.Digest = strings.Repeat("b", 64)
	var out, diag bytes.Buffer
	optionsForList := options{args: []string{"catalog", "list"}, roots: []string{root}}
	g := newGuide(t.Context(), strings.NewReader("1\n*\n1\n?\n\n"),
		printer{out: &out, width: 44, guided: true}, printer{out: &diag, width: 44}, optionsForList)
	g.workstation = true
	calls := 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		calls++
		if !slices.Equal(o.roots, optionsForList.roots) {
			t.Fatal(o.roots)
		}
		if calls == 2 && slices.Equal(o.args, optionsForList.args) {
			return []catalog.Entry{revised}, 0, nil
		}
		if !slices.Equal(o.args, []string{"secrets", "list", "demo"}) {
			t.Fatal(o.args)
		}
		return catalog.Preparation{Entry: revised, FileStatus: catalog.FilesProposed, Inputs: []string{"DEMO_USER"}}, 0, nil
	}
	err := g.browseApps([]catalog.Entry{entry}, optionsForList)
	if err != nil || calls != 3 || !strings.Contains(strings.Join(strings.Fields(diag.String()), " "), "type * to reload") ||
		strings.Count(out.String(), "DEMO_USER") != 1 || !strings.Contains(out.String(), "Linux Docker host") ||
		!strings.Contains(out.String(), "Missing files") || !strings.Contains(out.String(), "stacksmith resume") ||
		!strings.Contains(out.String(), "\nsudo stacksmith verify demo\n") ||
		!strings.Contains(out.String(), "\nsudo stacksmith prepare demo --plan\n") ||
		strings.Contains(out.String(), "Review file preparation?") {
		t.Fatal(err, out.String(), diag.String())
	}
}
