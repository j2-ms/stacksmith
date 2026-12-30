package main

import (
	"fmt"
	"strings"
)

// Page whole rows, keeping their original numbers. Callers supply a short
// label, optionally followed by separate lines for paths or other evidence.
func (g *guide) rowPages(rows []string, limit int) []menuPage {
	var pages []menuPage
	var body strings.Builder
	first, used := 0, 0
	flush := func(end int) {
		pages = append(pages, menuPage{body: body.String(), first: first, end: end})
		body.Reset()
		first, used = end, 0
	}
	for i, row := range rows {
		item := g.p.buffered(func(p printer) {
			label, extra, _ := strings.Cut(row, "\n")
			p.text(fmt.Sprintf("%d %s", i+1, label))
			for line := range strings.SplitSeq(extra, "\n") {
				if line != "" {
					p.raw(line)
				}
			}
		})
		height := rowsUsed(item, g.p.width)
		if used > 0 && used+height > limit {
			flush(i)
		}
		body.WriteString(item)
		used += height
	}
	if used > 0 {
		flush(len(rows))
	}
	return pages
}

func (g *guide) chooseRowAt(rows []string, prompt string, accept func(string) bool, previous int) (int, string, error) {
	return g.chooseList(nil, rows, prompt, accept, previous)
}

// Keep the page containing the last selected item when the reader returns.
// Only an item on the current page can be chosen by number.
func (g *guide) chooseList(header func(printer), rows []string, prompt string, accept func(string) bool, previous int) (int, string, error) {
	c := pageControls{header: g.p.buffered(header), prompt: prompt + " Enter back. q quit.", accept: accept}
	pages := g.rowPages(rows, g.pageLimit(c))
	if len(pages) == 0 {
		return -1, "", back
	}
	current := 0
	for i, page := range pages {
		if previous >= page.first && previous < page.end {
			current = i
			break
		}
	}
	i, key, err := g.readPages(pages, c, current)
	if i < 0 && key == "" && err == nil {
		err = back
	}
	return i, key, err
}
