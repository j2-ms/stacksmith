package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestRowPagesKeepHeaderNumberAndSelection(t *testing.T) {
	rows := make([]string, 45)
	for i := range rows {
		rows[i] = fmt.Sprintf("app-%02d\n/srv/catalogue %02d", i+1, i+1)
	}
	for _, width := range []int{20, 44, 80} {
		var out, diag bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		g := newGuide(t.Context(), strings.NewReader(""), p, printer{out: &diag, width: width}, options{})
		header := func(p printer) { p.title("Private file.yml") }
		const prompt = "Choose an app."
		controls := pageControls{header: p.buffered(header), prompt: prompt + " Enter back. q quit."}
		pages := g.rowPages(rows, g.pageLimit(controls))
		if len(pages) < 3 {
			t.Fatal(pages)
		}
		second := pages[1].first + 1
		// Reject a number on another page. Going back and forth keeps
		// numbers stable, and re-entering the list keeps the same page.
		answers := fmt.Sprintf("%d\nn\np\nn\n%d\n%d\n", second, second, second)
		g = newGuide(t.Context(), strings.NewReader(answers), p, g.diag, options{})
		previous := 0
		for range 2 {
			i, key, err := g.chooseList(header, rows, prompt, nil, previous)
			if err != nil || key != "" || i != second-1 {
				t.Fatal(i, key, err, out.String())
			}
			previous = i
		}
		if strings.Count(diag.String(), "Choose a listed") != 1 || strings.Count(out.String(), "Private file.yml") != 6 {
			t.Fatal(out.String(), diag.String())
		}
		for screen := range strings.SplitSeq(out.String(), "> ") {
			if screen == "" {
				continue
			}
			if rowsUsed(screen, width)+1 > 24 || !strings.Contains(screen, "Private file.yml") || !strings.Contains(screen, "Enter") {
				t.Fatalf("%d columns: %s", width, screen)
			}
		}
	}
}

func TestRowNavigationLeavesEvidenceReadOnly(t *testing.T) {
	for _, tc := range []struct {
		answer, want string
		err          error
	}{
		{"n\np\nd\n", "d", nil},
		{"n\n\n", "", nil},
		{"n\nb\n", "", back},
		{"n\nq\n", "", quit},
		{"n\nd", "", io.EOF},
	} {
		draws, controls := 0, 0
		var out bytes.Buffer
		p := printer{out: &out, width: 20, ascii: true}
		g := newGuide(t.Context(), strings.NewReader(tc.answer), p, p, options{})
		got, err := g.pageAction(func(p printer) {
			draws++
			for i := range 50 {
				p.text(fmt.Sprintf("Host result %d", i))
			}
		}, func(p printer) {
			controls++
			p.text("d Details")
		}, func(s string) bool { return s == "d" })
		if !errors.Is(err, tc.err) || got != tc.want || draws != 1 || controls != 1 ||
			strings.Count(out.String(), "d Details") != strings.Count(out.String(), "> ") {
			t.Fatal(got, err, out.String())
		}
		for screen := range strings.SplitSeq(out.String(), "> ") {
			if screen != "" && rowsUsed(screen, p.width)+1 > 24 {
				t.Fatal(screen)
			}
		}
	}
}
