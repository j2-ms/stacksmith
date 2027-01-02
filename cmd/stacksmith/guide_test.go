package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/j2-ms/cli"
)

func TestInterruptedReviewStartsResultOnNewLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, x := stableReviewFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		var out bytes.Buffer
		g := simulatedTask(t, &out, "")
		g.ctx, g.p.width = ctx, 44
		g.fresh = func() error {
			g.input.Reset(r)
			return nil
		}
		go func() {
			// Wait for the reader to take a partial answer, then interrupt
			// without sending Enter or closing the terminal.
			_, _ = w.Write([]byte("y"))
			cancel()
		}()
		if err := g.review(x); !errors.Is(err, context.Canceled) || !strings.Contains(out.String(), "> \nSaved the review") {
			t.Fatal(err, out.String())
		}
	})
}

func TestPromptLineEndings(t *testing.T) {
	for _, tc := range []struct {
		input, answer, prompt string
		err                   error
	}{
		{"", "", "> \n", io.EOF},
		{"partial", "", "> \n", io.EOF},
		{"\n", "", "> ", nil},
		{"n\r\n", "n", "> ", nil},
	} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, tc.input)
		if answer, err := g.readLine(""); answer != tc.answer || !errors.Is(err, tc.err) || out.String() != tc.prompt {
			t.Fatal(tc, answer, err, out.String())
		}
	}

	// The shared question renderer already ends an interrupted prompt.
	var out bytes.Buffer
	g := simulatedTask(t, &out, "", freshAnswer{"[y/N]", "y"})
	yes, err := g.confirm(cli.Question{Review: cli.Section{Title: "Review"}, Prompt: "Continue?", OnEnter: "stop"})
	if yes || !errors.Is(err, io.EOF) || !strings.HasSuffix(out.String(), "> \n") {
		t.Fatal(yes, err, out.String())
	}

	// Hidden input owns the newline after it restores terminal echo.
	out.Reset()
	g = simulatedTask(t, &out, "private fragment")
	if answer, err := g.exactLine("", false); answer != "" || !errors.Is(err, io.EOF) || out.String() != "> " {
		t.Fatal("interrupted hidden prompt echoed input or ended before restoration")
	}
}
