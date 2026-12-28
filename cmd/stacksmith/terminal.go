package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Human output has a single trust boundary. Never let a remote message
// introduce terminal controls, extra lines or invisible direction changes.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
}

type printer struct {
	out          io.Writer
	width        int
	color, ascii bool
}

func console(out, errOut io.Writer, o options) (printer, bool) {
	p := printer{out: out, width: 80, ascii: true}
	stdout, ok := out.(*os.File)
	stderr, okErr := errOut.(*os.File)
	if o.asJSON || !ok || !okErr {
		return p, false
	}
	_, inTTY, _ := terminalSize(os.Stdin)
	width, tty, ansi := terminalSize(stdout)
	_, errTTY, errANSI := terminalSize(stderr)
	if !inTTY || !tty || !errTTY {
		return p, false
	}
	if width == 0 {
		width, _ = strconv.Atoi(os.Getenv("COLUMNS"))
	}
	if width > 0 {
		p.width = min(96, max(20, width))
	}
	term := os.Getenv("TERM")
	_, noColor := os.LookupEnv("NO_COLOR")
	p.color = !noColor && ansi && errANSI && term != "" && term != "dumb" && !o.ascii
	locale := os.Getenv("LC_ALL")
	if locale == "" {
		locale = os.Getenv("LC_CTYPE")
	}
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	p.ascii = o.ascii || term == "dumb" || locale == "C" || locale == "POSIX"
	return p, true
}

func (p printer) sep() string {
	if p.ascii {
		return " - "
	}
	return " · "
}

func (p printer) raw(s string) { fmt.Fprintln(p.out, clean(s)) }

func (p printer) text(s string)  { p.wrap("", s) }
func (p printer) title(s string) { p.wrap("1", s) }
func (p printer) warn(s string)  { p.wrap("1;33", s) }

func (p printer) wrap(style, s string) {
	line := ""
	write := func() {
		if p.color && style != "" {
			fmt.Fprintf(p.out, "\x1b[%sm%s\x1b[0m\n", style, line)
		} else {
			fmt.Fprintln(p.out, line)
		}
	}
	for _, word := range strings.Fields(clean(s)) {
		if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > p.width {
			write()
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	write()
}

// Quote individual arguments for the operator's shell. Reject arguments
// that would change when printed. Only use local selections in suggestions.
var simpleArg = regexp.MustCompile(`^[a-zA-Z0-9_./@:=+-]+$`)

func quoteArg(arg string, windows bool) string {
	if simpleArg.MatchString(arg) && !strings.HasPrefix(arg, "@") {
		return arg
	}
	if windows {
		// PowerShell also treats typographic apostrophes as delimiters.
		for _, quote := range []string{"'", "‘", "’", "‚", "‛"} {
			arg = strings.ReplaceAll(arg, quote, quote+quote)
		}
	} else {
		arg = strings.ReplaceAll(arg, "'", `'\''`)
	}
	return "'" + arg + "'"
}

func (p printer) command(args ...string) {
	parts := make([]string, len(args))
	for i, arg := range args {
		if arg == "" || !utf8.ValidString(arg) || arg != clean(arg) {
			p.warn("Check the selected path or target before continuing.")
			return
		}
		parts[i] = quoteArg(arg, runtime.GOOS == "windows")
	}
	p.raw(strings.Join(parts, " "))
}

func (p printer) next(label string, args ...string) {
	p.raw("")
	p.title(label)
	p.command(args...)
}

func (o options) command(args ...string) []string {
	cmd := append([]string{"stacksmith"}, args...)
	if o.host != "" {
		cmd = append(cmd, "--host", o.host)
	} else if o.all {
		cmd = append(cmd, "--fleet")
	}
	if o.host != "" || o.all || args[0] == "rollout" {
		cmd = append(cmd, "--inventory", o.inventory)
	}
	return cmd
}

func withRoots(cmd, roots []string) []string {
	for _, root := range roots {
		cmd = append(cmd, "--catalog", root)
	}
	return cmd
}
