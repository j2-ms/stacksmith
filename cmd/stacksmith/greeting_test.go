package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestFirstMenuMark(t *testing.T) {
	for _, location := range []string{"Operator workstation", "Linux host"} {
		for _, p := range []printer{
			{color: true, width: 44}, {color: true, width: 80},
			{color: true, width: 20}, {ascii: true, width: 80}, {width: 44},
		} {
			var out bytes.Buffer
			p.out = &out
			p.greeting(t.Context(), location)
			s := out.String()
			plain := strings.NewReplacer("\x1b[1m", "", "\x1b[0m", "").Replace(s)
			if !strings.Contains(strings.Join(strings.Fields(plain), " "), location) || strings.Count(s, "Stacksmith") != 1 {
				t.Fatal(s)
			}
			if !p.color || p.width == 20 {
				if strings.Contains(s, "===") || !p.color && strings.Contains(s, "\x1b") {
					t.Fatalf("unexpected decoration %q", s)
				}
			} else if !strings.Contains(s, "\\========]") || strings.Count(s, "\n") != 3 ||
				!strings.Contains(s, version) || strings.Contains(s, "\r") {
				t.Fatalf("unexpected greeting %q", s)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	printer{out: &out, color: true, width: 44}.greeting(ctx, "Linux host")
	if strings.Count(out.String(), "\n") > 1 {
		t.Fatalf("kept animating after cancellation %q", out.String())
	}
}
