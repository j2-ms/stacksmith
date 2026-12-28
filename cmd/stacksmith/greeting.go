package main

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"
)

// Only the first interactive menu gets the three slabs of the Stacksmith
// anvil. Build it a line at a time without clearing the operator's scrollback,
// repositioning the cursor or leaving the terminal in a special mode.
func (p printer) greeting(ctx context.Context, location string) {
	label := "Stacksmith " + clean(version)
	if !p.color || p.ascii || p.width < 16+max(utf8.RuneCountInString(label), len(location)) {
		p.title("Stacksmith" + p.sep() + location)
		return
	}
	lines := []string{
		" \x1b[38;5;202m\\========]\x1b[0m   \x1b[1m" + label + "\x1b[0m",
		"     [===]    " + location,
		"   [======]",
	}
	for i, line := range lines {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(25 * time.Millisecond):
			}
		}
		fmt.Fprintln(p.out, line)
	}
}
