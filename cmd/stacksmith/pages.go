package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

// Reserve room for navigation and a complete prompt in a 24-row terminal.
// Keep command lines intact. They wrap on the screen, never in the copy.
func (g *guide) pageSize() int { return 18 }

var terminalStyles = strings.NewReplacer("\x1b[1m", "", "\x1b[1;33m", "", "\x1b[0m", "")

func screenRows(line string, width int) int {
	cells := 0
	for _, r := range terminalStyles.Replace(strings.TrimSuffix(line, "\n")) {
		// Budget two cells for wide or ambiguous characters, including
		// names from a remote host. Count the plain separator as one.
		switch {
		case unicode.Is(unicode.Mn, r):
		case r > 127 && r != '·':
			cells += 2
		default:
			cells++
		}
	}
	return max(1, (cells+max(20, width)-1)/max(20, width))
}

func splitPages(s string, width, rows int) []string {
	var pages []string
	var page strings.Builder
	used := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			continue
		}
		n := screenRows(line, width)
		if used > 0 && used+n > rows {
			pages = append(pages, page.String())
			page.Reset()
			used = 0
		}
		page.WriteString(line)
		used += n
	}
	return append(pages, page.String())
}

func rowsUsed(s string, width int) int {
	total := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line != "" {
			total += screenRows(line, width)
		}
	}
	return total
}

func (p printer) buffered(draw func(printer)) string {
	if draw == nil {
		return ""
	}
	var buf bytes.Buffer
	p.out = &buf
	draw(p)
	return buf.String()
}

func (p printer) show(s string) error {
	if n, err := io.WriteString(p.out, s); err != nil {
		return err
	} else if n != len(s) {
		return io.ErrShortWrite
	}
	return nil
}

// Numbers are one-based on screen. Internally [first,end) indexes the
// original, immutable list. A text page has no selectable rows.
type menuPage struct {
	body       string
	first, end int
}

type pageControls struct {
	header, footer, prompt string
	accept                 func(string) bool
}

func (g *guide) pageLimit(c pageControls) int {
	// Budget for the page number, both directions, the prompt and cursor.
	prompt := g.p.buffered(func(p printer) { p.title("p previous. n next. " + c.prompt) })
	return max(1, min(g.pageSize(), 24-2-rowsUsed(c.header+c.footer+prompt, g.p.width)))
}

// Render observations once. A page turn cannot repeat a command, refresh
// a selection or answer the separate decision that follows a review.
func (g *guide) pages(draw func(printer)) error {
	return g.display(draw, false)
}

func (g *guide) display(draw func(printer), pause bool) error {
	body := g.p.buffered(draw)
	if !pause && rowsUsed(body, g.p.width) <= g.pageSize() {
		return g.p.show(body)
	}
	_, err := g.readText(body, pageControls{prompt: "Enter back. q quit."})
	if errors.Is(err, back) {
		return nil
	}
	return err
}

func (g *guide) readHelp(args []string) error {
	return g.display(func(p printer) { _ = p.help(args) }, true)
}

// Keep actions available on every page. Enter leaves the view immediately,
// without a second dismissal prompt. Changes still need their own review.
func (g *guide) pageAction(draw, actions func(printer), accept func(string) bool) (string, error) {
	body := g.p.buffered(draw)
	return g.readText(body, pageControls{
		footer: g.p.buffered(actions), prompt: "Enter goes back. q quits.", accept: accept,
	})
}

func (g *guide) readText(body string, c pageControls) (string, error) {
	parts := splitPages(body, g.p.width, g.pageLimit(c))
	pages := make([]menuPage, len(parts))
	for i, part := range parts {
		pages[i].body = part
	}
	_, key, err := g.readPages(pages, c, 0)
	return key, err
}

func (g *guide) readPages(pages []menuPage, c pageControls, current int) (int, string, error) {
	for {
		page := pages[current]
		keys := ""
		if current > 0 {
			keys += "p previous. "
		}
		if current+1 < len(pages) {
			keys += "n next. "
		}
		if err := g.p.show(c.header); err != nil {
			return -1, "", err
		}
		if len(pages) > 1 {
			g.p.title(fmt.Sprintf("Page %d/%d", current+1, len(pages)))
		}
		if err := g.p.show(page.body + c.footer); err != nil {
			return -1, "", err
		}
		s, err := g.read(keys + c.prompt)
		switch {
		case err != nil || s == "":
			return -1, "", err
		case s == "n" && current+1 < len(pages):
			current++
		case s == "p" && current > 0:
			current--
		case c.accept != nil && c.accept(s):
			return -1, s, nil
		case page.end > page.first:
			i, err := strconv.Atoi(s)
			if err == nil && i > page.first && i <= page.end {
				return i - 1, "", nil
			}
			g.diag.warn("Choose a listed number or key on this page.")
		default:
			g.diag.warn("Choose a listed key.")
		}
	}
}
