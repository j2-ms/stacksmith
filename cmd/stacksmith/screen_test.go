package main

import (
	"strings"
	"unicode"
)

var terminalStyles = strings.NewReplacer("\x1b[1;36m", "", "\x1b[1;31m", "", "\x1b[1;32m", "", "\x1b[1m", "", "\x1b[1;33m", "", "\x1b[0m", "")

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

func rowsUsed(s string, width int) int {
	total := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line != "" {
			total += screenRows(line, width)
		}
	}
	return total
}
