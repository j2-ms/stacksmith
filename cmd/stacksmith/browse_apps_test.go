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

func TestCatalogueChangesExplainHowToReload(t *testing.T) {
	root := t.TempDir()
	entry := catalog.Entry{ID: "demo", Name: "Demo", Root: root, Digest: strings.Repeat("a", 64)}
	revised := entry
	revised.Digest = strings.Repeat("b", 64)
	var out, diag bytes.Buffer
	optionsForList := options{args: []string{"catalog", "list"}, roots: []string{root}}
	g := newGuide(t.Context(), strings.NewReader("1\n*\n1\n\n"),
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
		strings.Contains(out.String(), "sudo ") || strings.Contains(out.String(), "Review file preparation?") {
		t.Fatal(err, out.String(), diag.String())
	}
}
