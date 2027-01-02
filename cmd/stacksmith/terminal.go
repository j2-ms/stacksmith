package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// Display names only. SSH, services and changes to the installed file use
// their own absolute paths. Never substitute a workstation build after sudo.
const installedCLI = "stacksmith"
const sudoCLI = "sudo " + installedCLI + " "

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
	terminal     bool
	guided       bool
	executable   func() string
}

func console(out, errOut io.Writer, o options) (printer, bool) {
	p := printer{out: out, width: 80, ascii: true}
	stdout, ok := out.(*os.File)
	stderr, okErr := errOut.(*os.File)
	if o.asJSON || !ok || !okErr {
		return p, false
	}
	// Keep shell examples useful in pipes too. JSON never includes a
	// workstation path. Resolve it only if a follow-up is requested.
	p.executable = sync.OnceValue(selectedExecutable)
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
	p.terminal = ansi && errANSI
	p.color = !noColor && p.terminal && term != "" && term != "dumb" && term != "unknown" && !o.ascii
	locale := os.Getenv("LC_ALL")
	if locale == "" {
		locale = os.Getenv("LC_CTYPE")
	}
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	p.ascii = o.ascii || term == "dumb" || locale == "C" || locale == "POSIX"
	p.color = p.color && !p.ascii
	return p, true
}

// Stacksmith owns the streams and the meaning of the content. The shared
// renderer owns text safety, layout, wrapping and terminal cues. Keep JSON,
// inventory documents and the embedded notices out of this path.
func (p printer) renderer() cli.Renderer {
	return cli.Renderer{Width: p.width, Terminal: p.terminal || p.color, ASCII: p.ascii}
}

// All terminal paths share the same progress policy, including apply,
// which does not pass through the interactive guide. Pipes have no listener.
func (p printer) progress(ctx context.Context, verbose bool) context.Context {
	ctx = progress.With(ctx, func(phase string) {
		// Keep a supplied file or directory copyable if a long step is
		// interrupted. Never append the activity cue to the path itself.
		title, path, hasPath := strings.Cut(phase, "\n")
		// A long hostname may just fit a narrow screen. Don't turn its
		// final characters into a different name or wrap dots alone.
		last := title[strings.LastIndexByte(title, ' ')+1:]
		if p.width == 0 || len(last)+3 <= p.width {
			title += "..."
		}
		p.text(title)
		if hasPath {
			p.raw(path)
		}
	})
	if !verbose {
		return progress.StepsOnly(ctx)
	}
	return ctx
}

func (p printer) sections(sections ...cli.Section) {
	io.WriteString(p.out, p.renderer().Render(sections...))
}

func (p printer) sep() string { return ": " }

func (p printer) text(s string)  { p.sections(cli.Section{Text: []string{s}}) }
func (p printer) title(s string) { p.sections(cli.Section{Title: s}) }

// heading starts a new section after earlier output. Use title for the first line.
func (p printer) heading(s string) {
	p.raw("")
	p.title(s)
}
func (p printer) warn(s string) { p.field("Warning", s) }
func (p printer) field(label, value string) {
	p.sections(cli.Section{Fields: []cli.Field{{Label: label, Value: value}}})
}

// Preserve the flush-left lines in existing copy/paste workflows. Using a
// literal also withholds a whole unsafe value instead of silently editing it.
func (p printer) raw(s string) {
	if s == "" {
		fmt.Fprintln(p.out)
		return
	}
	line := p.renderer().Render(cli.Section{Steps: []cli.NextStep{{Literal: s}}})
	io.WriteString(p.out, strings.TrimPrefix(line, "  "))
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

// Use the short command even after an absolute launch when it still selects
// the same file. A local build must not point the user to a different copy.
func selectedExecutable() string {
	path, err := os.Executable()
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	if found, err := exec.LookPath(installedCLI); err == nil {
		current, err1 := os.Stat(path)
		selected, err2 := os.Stat(found)
		if err1 == nil && err2 == nil && os.SameFile(current, selected) {
			return installedCLI
		}
	}
	// PowerShell expands relative launches. Recover a short path to a
	// local build, including a build in a subdirectory of this checkout.
	if runtime.GOOS == "windows" && filepath.Base(path) == "stacksmith.exe" {
		if cwd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(cwd, path); err == nil && filepath.IsLocal(rel) && filepath.Join(cwd, rel) == path {
				return `.\` + rel
			}
		}
	}
	name := os.Args[0]
	if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "."+string(filepath.Separator)) {
		if abs, err := filepath.Abs(name); err == nil && abs == path && filepath.Clean(name) == name[2:] {
			return name
		}
	}
	return path
}

func validArgument(arg string) bool {
	return arg != "" && utf8.ValidString(arg) && arg == clean(arg)
}

func shellExecutable(path string, windows bool) string {
	if !validArgument(path) {
		return ""
	}
	name := quoteArg(path, windows)
	if windows && strings.HasPrefix(name, "'") {
		// A quoted string by itself is just a string in PowerShell.
		return "& " + name
	}
	return name
}

// Only substitute at the start of a trusted example or a quoted command.
// Never put a workstation executable after sudo or in an SSH request.
func (p printer) shell(line string) {
	cmd := p.invocation(line)
	if cmd == "" {
		p.warn("Choose the trusted Stacksmith executable you started. Give it these arguments")
		p.raw(strings.TrimPrefix(line, "stacksmith "))
		return
	}
	p.raw(cmd)
}

func (p printer) invocation(line string) string {
	if tail, ok := strings.CutPrefix(line, "stacksmith "); ok && p.executable != nil {
		exe := shellExecutable(p.executable(), runtime.GOOS == "windows")
		if exe == "" {
			return ""
		}
		line = exe + " " + tail
	}
	return line
}

func (p printer) command(args ...string) {
	parts := make([]string, len(args))
	for i, arg := range args {
		if !validArgument(arg) {
			p.warn("Check the selected path or target before continuing.")
			return
		}
		parts[i] = quoteArg(arg, runtime.GOOS == "windows")
	}
	p.shell(strings.Join(parts, " "))
}

func (p printer) next(label string, args ...string) {
	if p.guided {
		return
	}
	p.raw("")
	p.title(label)
	p.command(args...)
}

func (o options) command(args ...string) []string {
	cmd := []string{"stacksmith"}
	if args[0] == "rollout" || args[0] == "apply" && o.host == "" {
		cmd = []string{"sudo", installedCLI}
	}
	cmd = append(cmd, args...)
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
