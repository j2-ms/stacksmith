package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

type guide struct {
	ctx                                 context.Context
	input                               *bufio.Reader
	p, diag                             printer
	defaults                            options
	run                                 func(context.Context, options) (any, int, error)
	fresh                               func() error
	direct                              bool
	local, child, workstation, readOnly bool
	binding                             string
	recheck                             func(context.Context, string, string) (plan.Plan, error)
	backup                              *backupStep
}

var (
	back        = errors.New("back")
	quit        = errors.New("quit")
	applyFailed = errors.New("apply failed")
)

// A line is an answer only after Enter. A signal must also cancel a blocked
// read (including while the operator is reviewing a saved plan).
func (g *guide) read(label string) (string, error) {
	if g.ctx.Err() != nil {
		return "", g.ctx.Err()
	}
	if label != "" {
		g.p.title(label)
	}
	if n, err := fmt.Fprint(g.p.out, "> "); err != nil {
		return "", err
	} else if n != 2 {
		return "", io.ErrShortWrite
	}
	type answer struct {
		s   string
		err error
	}
	done := make(chan answer, 1)
	go func() {
		s, err := g.input.ReadString('\n')
		done <- answer{s, err}
	}()
	select {
	case <-g.ctx.Done():
		return "", g.ctx.Err()
	case a := <-done:
		if a.err != nil {
			return "", a.err
		}
		if g.ctx.Err() != nil {
			return "", g.ctx.Err()
		}
		s := strings.TrimSuffix(strings.TrimSuffix(a.s, "\n"), "\r")
		if s != clean(s) {
			return "", errors.New("unexpected control character")
		}
		s = strings.TrimSpace(s)
		switch s {
		case "b", "back":
			return "", back
		case "q", "quit":
			return "", quit
		}
		return s, nil
	}
}

type question struct {
	label, initial string
	validate       func(string) error
}

func (g *guide) ask(q question) (string, error) {
	for {
		label := q.label
		if q.initial != "" {
			label += " [Enter for " + q.initial + "]"
		}
		s, err := g.read(label)
		if err != nil {
			return "", err
		}
		if s == "" {
			s = q.initial
		}
		if err = q.validate(s); err != nil {
			g.diag.warn("Try again" + g.p.sep() + err.Error())
			continue
		}
		return s, nil
	}
}

func oneOf(values ...string) func(string) error {
	return func(s string) error {
		if !slices.Contains(values, s) {
			return errors.New("choose " + strings.Join(values, ", "))
		}
		return nil
	}
}

func (g *guide) remote(cmd string) ([]string, error) {
	s, err := g.ask(question{"Tailscale SSH destination (user@host)", "", func(s string) error {
		if !discovery.ValidDestination(s) {
			return errors.New("use a destination like operator@compute")
		}
		return nil
	}})
	return []string{cmd, s}, err
}

func (g *guide) application(task string) ([]string, error) {
	roots := g.defaults.roots
	for {
		if len(roots) == 0 {
			cwd, err := os.Getwd()
			if err != nil {
				return nil, err
			}
			g.p.text("Enter uses this directory")
			g.p.raw(cwd)
			root, err := g.ask(question{"Absolute catalogue path", "", func(s string) error {
				if s == "" {
					s = cwd
				}
				return catalog.CheckCheckout(s)
			}})
			if err != nil {
				return nil, err
			}
			if root == "" {
				root = cwd
			}
			roots = []string{root}
		}
		if task == "list" {
			return withRoots([]string{"catalog", "list"}, roots), nil
		}
		var sources []string
		id, err := g.ask(question{"Application ID", "", func(s string) error {
			var err error
			sources, err = catalog.Sources(roots, s)
			return err
		}})
		if errors.Is(err, back) && len(g.defaults.roots) == 0 {
			roots = nil
			continue
		}
		if err != nil {
			return nil, err
		}
		source := sources[0]
		if len(sources) > 1 {
			g.p.text("Multiple sources for " + id + ". Select one reviewed checkout.")
			for i, r := range sources {
				g.p.text(fmt.Sprintf("Source %d", i+1))
				g.p.raw(r)
			}
			_, err := g.ask(question{"Source number", "", func(s string) error {
				i, e := strconv.Atoi(s)
				if e != nil || i < 1 || i > len(sources) {
					return errors.New("choose a listed source number")
				}
				source = sources[i-1]
				return nil
			}})
			if errors.Is(err, back) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		return []string{"secrets", "list", id, "--catalog", source}, nil
	}
}

func (g *guide) release() ([]string, error) {
	g.p.text("Finish any work in progress first. Press Enter for the latest signed stable release.")
	g.p.text("To choose a specific version, type strict. You will need the approved tag and commit.")
	for {
		channel, err := g.ask(question{"Release", "stable", oneOf("stable", "strict")})
		if err != nil || channel == "stable" {
			return []string{"update", "cli"}, err
		}
		for {
			tag, err := g.ask(question{"Approved release tag", "", cliupdate.ValidateTag})
			if errors.Is(err, back) {
				break
			}
			if err != nil {
				return nil, err
			}
			commit, err := g.ask(question{"Approved commit SHA", "", func(s string) error { return cliupdate.Validate(tag, s) }})
			if errors.Is(err, back) {
				continue
			}
			return []string{"update", "cli", "--tag", tag, "--commit", commit}, err
		}
	}
}

func (g *guide) selectTask(workstation bool, choice int) ([]string, error) {
	if workstation {
		switch choice {
		case 1:
			return g.remote("inspect")
		case 2:
			return g.remote("doctor")
		case 3:
			return g.inventory()
		case 4:
			return g.application("list")
		case 5:
			return g.application("inputs")
		}
		return []string{"help"}, nil
	}
	switch choice {
	case 1:
		return []string{"status"}, nil
	case 2:
		return []string{"doctor"}, nil
	case 3:
		if err := g.describeAdoption(); err != nil {
			return nil, err
		}
		g.p.text("Choose portainer, agent, traefik, maintenance or applications.")
		target, err := g.ask(question{"Component", "all", func(s string) error {
			if !adopt.ValidComponent(s) {
				return errors.New("choose a listed component or all")
			}
			return nil
		}})
		return []string{"plan", "adopt", target}, err
	case 4:
		return g.application("list")
	case 5:
		g.p.text("Choose an app to review its inputs. You can then prepare files for a new deployment. Portainer deploys the app.")
		return g.application("list")
	case 6:
		return g.chooseSetup()
	case 7:
		return []string{"join"}, nil
	case 8:
		return g.serviceTask()
	case 10:
		return g.remote("inspect")
	case 11:
		return g.release()
	case 12:
		return []string{"work", "removal"}, nil
	case 13:
		return []string{"work"}, nil
	case 14:
		return g.scheduleTask()
	}
	return []string{"help"}, nil
}

// Keep a result visible until the reader chooses to leave it.
func (g *guide) done() error {
	if g.direct {
		return nil
	}
	_, err := g.ask(question{"Press Enter for the menu. q quits.", "", func(s string) error {
		if s != "" {
			return errors.New("press Enter for the menu or q to quit")
		}
		return nil
	}})
	return err
}

// The command reference is a reader. Input here never reaches dispatch.
func (g *guide) reference() error {
	index := g.p.buffered(func(p printer) {
		p.title("Command reference")
		p.text("Reading help runs no commands.")
		p.text(strings.Join(slices.Sorted(maps.Keys(topics)), ", "))
	})
	for {
		s, err := g.readText(index, pageControls{
			prompt: "Type a command, e.g. update cli. Enter back. q quit.",
			accept: func(s string) bool { return s != "" },
		})
		if err != nil || s == "" {
			return err
		}
		args := strings.Fields(s)
		if s == "--version" || s == "-v" {
			args = []string{"version"}
		}
		if topics[helpTopic(args)].usage == "" {
			g.diag.warn("Choose a listed command, such as update cli.")
			continue
		}
		if err := g.readHelp(args); err != nil {
			return err
		}
		return nil
	}
}

func (g *guide) taskError(o options, cause error) error {
	if errors.Is(cause, applyFailed) || errors.Is(cause, quit) || errors.Is(cause, back) || errors.Is(cause, io.EOF) {
		return cause
	}
	if g.direct {
		g.diag.failure(o, cause)
		return applyFailed
	}
	diag := g.diag
	diag.guided = true
	diag.failure(o, cause)
	name := helpTopic(o.args)
	if topics[name].usage == "" {
		return g.done()
	}
	setup := errors.Is(cause, base.ErrServerInputs) && (name == "init server" || name == "init combined") && !o.setup && o.config == ""
	_, badInventory := errors.AsType[inventoryError](cause)
	for {
		if badInventory && o.selection != nil {
			g.p.text("i  Choose the inventory and scope again")
		}
		if setup {
			g.p.text("s  Review missing Server settings")
		}
		g.p.text("h  Help with " + name)
		s, err := g.read("Press Enter for the menu. q quits.")
		if err != nil || s == "" {
			return err
		}
		if s == "h" {
			return g.readHelp(strings.Fields(name))
		}
		if s == "i" && badInventory && o.selection != nil {
			args, err := g.inventory()
			if err != nil {
				return err
			}
			return g.task(args)
		}
		if s == "s" && setup {
			return g.task(append(strings.Fields(name), "--setup"))
		}
		g.diag.warn("Choose a listed option, Enter for the menu or q to quit.")
	}
}

func (g *guide) task(args []string) error {
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	o, err := parse(args)
	if err != nil {
		return err
	}
	o.verbose = g.defaults.verbose
	if o.args[0] == "inspect" && (o.all || o.host != "") {
		o.selection = g.defaults.selection
		g.defaults.selection = nil
	}
	cmd, _ := o.localCommand()
	if (cmd == "init" || cmd == "join") && o.config == "" && !o.setup && !o.check {
		o.config = g.defaults.config
	}
	g.p.raw("")
	return g.perform(o)
}

// Information carried forward from a specific selection belongs to this
// task alone. A later task starts with the original account and context.
func (g *guide) perform(o options) error {
	taskGuide := *g
	g = &taskGuide
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	if g.local {
		if handled, err := g.access(o); handled {
			if err != nil {
				return g.taskError(o, err)
			}
			return nil
		}
	}
	if slices.Equal(o.args, []string{"join"}) && !o.preview {
		if err := g.confirmJoin(&o); err != nil {
			return g.taskError(o, err)
		}
	}
	if o.args[0] == "help" {
		return g.reference()
	}
	if o.setup {
		if err := g.serverSetup(o.args[1]); err != nil {
			if errors.Is(err, quit) || errors.Is(err, back) {
				g.p.text("Setup cancelled. No files saved.")
				if g.direct {
					return applyFailed
				}
				if errors.Is(err, back) {
					return g.done()
				}
				return err
			}
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return err
			}
			return g.taskError(o, err)
		}
		o.setup = false
	}
	result, code, err := g.run(g.ctx, o)
	if err != nil {
		// A failed sync or audit may follow a successful commit. Stop here,
		// including when the old executable may already have been replaced.
		if o.id != "" {
			if r, ok := result.(control.Receipt); ok {
				g.diag.componentResults(r.Components)
			}
			g.diag.failure(o, err)
			return applyFailed
		}
		if errors.Is(err, recovery.ErrBackupRequired) && slices.Equal(o.args, []string{"upgrade"}) && !o.preview && g.backup == nil {
			return g.backupForUpgrade(o, err)
		}
		return g.taskError(o, err)
	}
	switch x := result.(type) {
	case plan.Plan:
		if g.direct && !o.offerDecision() {
			g.p.review(x, o)
			return nil
		}
		g.p.guided = true
		return g.review(x)
	case discovery.Snapshot, report, brief, []catalog.Entry, []fleet.Result:
		return g.browse(result, o, code)
	case control.Receipt:
		return g.afterChange(x, o)
	case control.WorkReport:
		if len(o.args) == 1 {
			return g.chooseWork(x)
		}
	case control.RemovalReport:
		return g.checkRemoval(x, !g.readOnly)
	case base.Readiness:
		g.p.readiness(x, o.verbose)
		if x.Err() != nil || g.defaults.config != "" {
			return g.done()
		}
		g.p.text("s  Start guided setup once the name points to " + x.Address)
		for {
			s, err := g.read("Enter goes back. q quits.")
			if err != nil || s == "" {
				return err
			}
			if s == "s" {
				return g.task([]string{"init", "server", "--setup"})
			}
			g.diag.warn("Choose s for setup, Enter for the menu or q to quit.")
		}
	}
	return g.display(func(p printer) { p.render(result, o, code) }, !g.direct)
}

const savedWorkLabel = "Review saved work"

func (g *guide) home(workstation bool) int {
	g.p.guided = true
	g.workstation = workstation
	title := "Linux host"
	names := []string{
		"Inspect this host (read only)", "Check local health and access", "Record this host's current setup",
		"Browse applications", "Prepare files for an app", "Set up this host",
		"Connect this host to Portainer", "Upgrade this host's services", "Command reference",
		"Inspect a host over Tailscale", "Update Stacksmith", "Remove Stacksmith",
		savedWorkLabel, "Check, pause or resume the schedule",
	}
	help := []string{"status", "doctor", "adopt", "catalog", "prepare", "init", "join", "upgrade", "help", "inspect", "update", "uninstall", "work", "maintenance"}
	narrow := g.p.width < 44
	access := "Standard user"
	if os.Geteuid() == 0 {
		access = "Administrator"
	}
	if narrow {
		names = []string{"Inspect this host", "Health and access", "Record setup", "Browse apps", "Prepare app files", "Set up this host", "Join Portainer", "Upgrade services", "Command help", "Inspect over SSH", "Update Stacksmith", "Remove CLI", savedWorkLabel, "Manage schedule"}
	}
	if workstation {
		title, access = "Operator workstation", "Read only"
		names = []string{"Inspect a host over Tailscale", "Review remote findings", "Inspect a fleet", "Browse applications", "Show deployment inputs", "Command reference"}
		help = []string{"inspect", "doctor", "inspect", "catalog", "secrets", "help"}
		if narrow {
			names = []string{"Inspect over SSH", "Remote findings", "Inspect a fleet", "Browse apps", "App inputs", "Command help"}
		}
	}
	host, hostErr := discovery.LocalHostname()
	if hostErr != nil {
		host = "Name unknown"
	}
	for first := true; ; first = false {
		g.p.raw("")
		if first {
			g.p.greeting(title)
		} else {
			g.p.title("Stacksmith" + g.p.sep() + title)
		}
		g.p.text(host + g.p.sep() + access)
		for i, n := range names {
			g.p.text(fmt.Sprintf("%d  %s", i+1, n))
		}
		if narrow {
			if !workstation {
				g.p.text("Review before run.")
			}
			g.p.text("h 1 help. b back. q quit.")
		} else {
			if !workstation {
				g.p.text("You review changes before they run.")
			}
			g.p.text("h 1 for help. b goes back. q quits.")
		}
		s, err := g.read("Choose [1]")
		if err == nil {
			if s == "" {
				s = "1"
			}
			number, wantsHelp := strings.CutPrefix(s, "h ")
			i, parseErr := strconv.Atoi(number)
			if parseErr != nil || i < 1 || i > len(names) {
				g.diag.warn("Choose a listed number, or q to quit.")
				continue
			}
			if wantsHelp {
				err = g.readHelp([]string{help[i-1]})
			} else {
				var args []string
				args, err = g.selectTask(workstation, i)
				if err == nil {
					err = g.task(args)
				} else if g.ctx.Err() == nil {
					err = g.taskError(options{args: []string{help[i-1]}}, err)
				}
			}
		}
		switch {
		case errors.Is(err, applyFailed):
			return 1
		case errors.Is(err, quit):
			return 0
		case errors.Is(err, back) && g.ctx.Err() == nil:
			continue
		case g.ctx.Err() != nil || err != nil:
			g.diag.warn("Input cancelled. No further action requested.")
			return 1
		}
	}
}

func newGuide(ctx context.Context, in io.Reader, p, diag printer, defaults options) *guide {
	g := &guide{ctx: ctx, input: bufio.NewReader(in), p: p, diag: diag, defaults: defaults, run: dispatch, local: in == os.Stdin && runtime.GOOS == "linux", recheck: control.Recheck}
	g.fresh = g.freshDecision
	return g
}

func guided(ctx context.Context, in io.Reader, p, diag printer, workstation bool, defaults options) int {
	return newGuide(ctx, in, p, diag, defaults).home(workstation)
}
