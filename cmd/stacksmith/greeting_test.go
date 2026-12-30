package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestFirstMenuTitle(t *testing.T) {
	saved := version
	t.Cleanup(func() { version = saved })
	version = "v0.4.0"
	for _, location := range []string{"Operator workstation", "Linux host"} {
		for _, width := range []int{20, 44, 80} {
			for _, p := range []printer{{color: true}, {ascii: true}, {}} {
				var out bytes.Buffer
				p.out, p.width = &out, width
				p.greeting(location)
				sep := " · "
				if p.ascii {
					sep = " - "
				}
				if width == 20 {
					sep = "\n"
				}
				got := out.String()
				if p.color {
					got = strings.NewReplacer("\x1b[1m", "", "\x1b[0m", "").Replace(got)
				}
				if want := "Stacksmith v0.4.0" + sep + location + "\n"; got != want {
					t.Errorf("%d columns: got %q, want %q", width, got, want)
				}
			}
		}
	}
}
