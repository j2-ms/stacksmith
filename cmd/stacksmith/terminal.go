package main

import (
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
)

// Privileged Linux examples always use the installed CLI. Only ordinary
// workstation follow-ups may inherit the executable that started the menu.
const installedCLI = "/usr/local/bin/stacksmith"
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

// Prefer the operator's spelling when it identifies the running executable.
// argv[0] alone need not name that file. If PATH disagrees, use the full path.
func selectedExecutable() string {
	path, err := os.Executable()
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	// PowerShell expands .\stacksmith.exe before starting the process.
	// Keep a build in the current directory easy to run without a PATH entry.
	if runtime.GOOS == "windows" && filepath.Base(path) == "stacksmith.exe" {
		if local, err := filepath.Abs("stacksmith.exe"); err == nil && local == path {
			return `.\stacksmith.exe`
		}
	}
	name := os.Args[0]
	switch {
	case name == "stacksmith" || (runtime.GOOS == "windows" && strings.EqualFold(name, "stacksmith.exe")):
		if found, err := exec.LookPath(name); err == nil && found == path {
			return name
		}
	case strings.HasPrefix(name, "./") || strings.HasPrefix(name, "."+string(filepath.Separator)):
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
	if tail, ok := strings.CutPrefix(line, "stacksmith "); ok && p.executable != nil {
		exe := shellExecutable(p.executable(), runtime.GOOS == "windows")
		if exe == "" {
			p.warn("Choose the trusted Stacksmith executable you started. Give it these arguments")
			p.raw(tail)
			return
		}
		line = exe + " " + tail
	}
	p.raw(line)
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
