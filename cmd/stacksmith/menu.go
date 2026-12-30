package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

type guide struct {
	ctx      context.Context
	input    *bufio.Reader
	p, diag  printer
	defaults options
	run      func(context.Context, options) (any, int, error)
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
	g.p.title(label)
	fmt.Fprint(g.p.out, "> ")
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

func (g *guide) inventory() ([]string, error) {
	file, err := g.ask(question{"Inventory path", "fleet.local.yml", func(s string) error {
		if strings.HasPrefix(s, "-") {
			return errors.New("use a file path")
		}
		_, err := readInventory(s)
		return err
	}})
	return []string{"inspect", "--fleet", "--inventory", file}, err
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
		if task == "inputs" {
			return []string{"secrets", "list", id, "--catalog", source}, nil
		}
		return []string{"plan", "prepare", id, "--catalog", source}, nil
	}
}

func (g *guide) release() ([]string, error) {
	g.p.text("Finish pending work. Stable trusts the publisher's choice. Strict requires an independently approved tag and commit. Both preview a signed update.")
	for {
		channel, err := g.ask(question{"Release selection (stable, strict)", "stable", oneOf("stable", "strict")})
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
		g.p.text("For a new deployment only. If migrating, preserve credentials and volumes. Adoption records a baseline only.")
		return g.application("prepare")
	case 6:
		roles := []string{"server", "combined", "filter"}
		if g.defaults.config == "" {
			g.p.text("Choose setup for guided Server settings, or a role to plan from existing files.")
			roles = append(roles, "setup")
		}
		role, err := g.ask(question{"Role (" + strings.Join(roles, ", ") + ")", "", oneOf(roles...)})
		if role == "setup" {
			return []string{"init", "server", "--setup"}, err
		}
		return []string{"plan", "init", role}, err
	case 7:
		host, err := g.ask(question{"Management hostname", "", func(s string) error {
			if !base.ValidServer(s) {
				return errors.New("enter the full server name from bootstrap settings")
			}
			return nil
		}})
		return []string{"plan", "join", host}, err
	case 8:
		g.p.text("Routine covers Traefik or Agent. Server requires a verified Portainer backup. Disable pauses only the maintenance timer.")
		kind, err := g.ask(question{"Service update (routine, server, disable)", "routine", oneOf("routine", "server", "disable")})
		if kind == "disable" {
			return []string{"plan", "maintenance", "disable"}, err
		}
		if kind == "server" {
			return []string{"plan", "update", "server"}, err
		}
		return []string{"plan", "update"}, err
	case 10:
		return g.remote("inspect")
	case 11:
		return g.release()
	case 12:
		return []string{"uninstall", "cli"}, nil
	case 13:
		return []string{"work"}, nil
	}
	return []string{"help"}, nil
}

func (g *guide) review(x plan.Plan) error {
	g.p.raw("")
	g.p.text("Enter leaves the saved plan for later. After approval, type apply followed by a space and the full plan ID.")
	for {
		s, err := g.read("Decision [Enter to defer]")
		if err != nil || s == "" {
			g.p.text("Plan saved. No apply requested.")
			g.p.raw(x.ID)
			return err
		}
		if s != "apply "+x.ID {
			g.diag.warn("Expected apply and this full ID, or Enter to defer.")
			continue
		}
		if !time.Now().Before(x.Expires) {
			g.diag.warn("Expired. No apply requested. Review a fresh plan.")
			return back
		}
		err = g.task([]string{"apply", "--plan", x.ID})
		if err == nil && x.Request.ChangesCLI() {
			// The running menu still belongs to the old or unlinked inode.
			return quit
		}
		return err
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
	if len(o.args) > 1 && o.args[0] == "plan" && (o.args[1] == "init" || o.args[1] == "join") {
		o.config = g.defaults.config
	}
	g.p.raw("")
	if o.args[0] == "help" {
		return g.p.help(nil)
	}
	if o.setup {
		if err := g.serverSetup(); err != nil {
			if errors.Is(err, quit) || errors.Is(err, back) {
				g.p.text("Setup cancelled. No files saved.")
				return err
			}
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return err
			}
			g.diag.failure(o, err)
			return back
		}
		o.setup = false
	}
	result, code, err := g.run(g.ctx, o)
	if err != nil {
		g.diag.failure(o, err)
		// A failed sync or audit may follow a successful commit. Stop here,
		// including when the old executable may already have been replaced.
		if o.id != "" {
			return applyFailed
		}
		return back
	}
	g.p.render(result, o, code)
	if x, ok := result.(plan.Plan); ok {
		return g.review(x)
	}
	if x, ok := result.(control.WorkReport); ok && len(o.args) == 1 {
		return g.chooseWork(x)
	}
	if destination := o.destination(); o.args[0] == "inspect" && destination != "" {
		// Offer a second read of the operator's destination, never of a
		// hostname supplied by the remote response. Enter leaves it alone.
		g.p.raw("")
		g.p.title("Menu")
		g.p.text("r  Review findings for " + destination)
		choice, err := g.ask(question{"Enter goes back. q quits.", "", func(s string) error {
			if s != "" && s != "r" {
				return errors.New("choose r to review or Enter to go back")
			}
			return nil
		}})
		if err != nil || choice != "r" {
			return err
		}
		return g.task([]string{"doctor", destination})
	}
	return nil
}

func (g *guide) home(workstation bool) int {
	title := "Linux host"
	names := []string{
		"Inspect this host (read only)", "Check local health and access", "Plan adoption",
		"Browse applications", "Plan files for a new app", "Plan a new host",
		"Plan joining a server", "Plan service maintenance", "Command reference",
		"Inspect a host over Tailscale", "Plan a signed CLI update", "Preview CLI removal",
		"Saved work and removal checks",
	}
	if workstation {
		title = "Operator workstation"
		names = []string{"Inspect a host over Tailscale", "Review remote findings", "Inspect a fleet", "Browse applications", "Show deployment inputs", "Command reference"}
	}
	for first := true; ; first = false {
		g.p.raw("")
		if first {
			g.p.greeting(title)
		} else {
			g.p.title("Stacksmith" + g.p.sep() + title)
		}
		for i, n := range names {
			g.p.text(fmt.Sprintf("%d  %s", i+1, n))
		}
		g.p.raw("")
		g.p.text("Enter selects 1. b goes back. q quits.")
		s, err := g.read("Choose [1]")
		if err == nil {
			if s == "" {
				s = "1"
			}
			i, parseErr := strconv.Atoi(s)
			if parseErr != nil || i < 1 || i > len(names) {
				g.diag.warn("Choose a listed number, or q to quit.")
				continue
			}
			var args []string
			args, err = g.selectTask(workstation, i)
			if err == nil {
				err = g.task(args)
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
	return &guide{ctx: ctx, input: bufio.NewReader(in), p: p, diag: diag, defaults: defaults, run: dispatch}
}

func guided(ctx context.Context, in io.Reader, p, diag printer, workstation bool, defaults options) int {
	return newGuide(ctx, in, p, diag, defaults).home(workstation)
}
