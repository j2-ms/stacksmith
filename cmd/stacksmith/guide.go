package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

type guide struct {
	ctx                       context.Context
	input                     *bufio.Reader
	p, diag                   printer
	defaults                  options
	run                       func(context.Context, options) (any, int, error)
	fresh                     func() error
	direct                    bool
	local, child, workstation bool
	binding, release          string
	recheck                   func(context.Context, string, string) (plan.Plan, error)
	backup                    *backupStep
	reviewed                  *plan.Plan // Only for recovery advice when another session wins the race.
}

var (
	back        = errors.New("back")
	quit        = errors.New("quit")
	applyFailed = errors.New("apply failed")
)

// A line is an answer only after Enter. A signal must also cancel a blocked
// read (including while the operator is reviewing a saved plan).
func (g *guide) exactLine(label string, finishOnInterrupt bool) (string, error) {
	if g.ctx.Err() != nil {
		return "", g.ctx.Err()
	}
	if label != "" {
		g.p.title(label)
	}
	line, err := g.inputLine(finishOnInterrupt)
	if err != nil {
		return "", err
	}
	s := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if s != clean(s) {
		return "", errors.New("unexpected control character")
	}
	return s, nil
}

// Keep the original line ending so the shared yes/no reader can distinguish
// an intentional Enter from input cut short by a lost terminal.
func (g *guide) inputLine(finishOnInterrupt bool) (string, error) {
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
	var a answer
	select {
	case <-g.ctx.Done():
		a.err = g.ctx.Err()
	case a = <-done:
	}
	if a.err != nil {
		// Without Enter the cursor is still beside the answer. Ask and
		// hidden input already end their own prompts, even on interruption.
		if finishOnInterrupt {
			g.p.raw("")
		}
		return "", a.err
	}
	if err := g.ctx.Err(); err != nil {
		return "", err
	}
	return a.s, nil
}

// Only an attended guide can reach this method. Refresh the terminal after
// the whole review is visible, including on every correction. Leave private
// input, typed action words and multi-choice questions on their own paths.
func (g *guide) confirm(q cli.Question) (bool, error) {
	view := g.p.renderer()
	view.Terminal, view.Interactive = true, true
	view.ASCII = !g.p.color
	var readErr error
	answer := view.Ask(g.ctx, q, g.p.out, func() (string, error) {
		if g.fresh == nil || g.fresh() != nil {
			readErr = errors.New("could not confirm fresh terminal input")
			return "", readErr
		}
		line, err := g.inputLine(false)
		if err == nil {
			_, err = navigation(strings.TrimSpace(line), nil)
		}
		readErr = err
		return line, err
	})
	switch answer {
	case cli.Yes:
		return true, nil
	case cli.No:
		return false, nil
	case cli.Interrupted:
		if readErr != nil {
			return false, readErr
		}
		if err := g.ctx.Err(); err != nil {
			return false, err
		}
		return false, errors.New("the question was interrupted. Nothing was approved")
	default:
		return false, errors.New("the review could not be shown. Nothing was approved")
	}
}

func (g *guide) readLine(label string) (string, error) {
	answer, err := g.exactLine(label, true)
	return strings.TrimSpace(answer), err
}

func (g *guide) read(label string) (string, error) {
	return navigation(g.readLine(label))
}

func navigation(answer string, err error) (string, error) {
	switch answer {
	case "b", "back":
		return "", back
	case "q", "quit":
		return "", quit
	}
	return answer, err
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
		if q.validate == nil {
			return s, nil
		}
		if err = q.validate(s); err != nil {
			g.diag.warn(err.Error())
			continue
		}
		return s, nil
	}
}

func (g *guide) application() ([]string, error) {
	roots := g.defaults.roots
	if len(roots) == 0 {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		// Read the current checkout just once. The browser offers another
		// folder if this one has no apps.
		roots = []string{cwd}
	}
	return withRoots([]string{"catalog", "list"}, roots), nil
}

func (g *guide) taskError(o options, cause error) error {
	if errors.Is(cause, applyFailed) || errors.Is(cause, quit) || errors.Is(cause, back) || errors.Is(cause, changeGoal) || errors.Is(cause, io.EOF) {
		return cause
	}
	g.diag.failure(o, cause)
	return applyFailed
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
	cmd, _ := o.localCommand()
	if (cmd == "init" || cmd == "join") && o.config == "" && !o.setup && !o.check {
		o.config = g.defaults.config
	}
	switch {
	case cmd == "work", cmd == "uninstall", cmd == "catalog":
		// The first screen starts at the cursor.
	case cmd == "prepare", cmd == "init" && o.config != "":
		// The catalogue question or installation view already separates the review.
	default:
		g.p.raw("")
	}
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
	if o.localChange() {
		cmd, target := o.localCommand()
		if err := validateProtectionTarget(cmd, target, true); err != nil {
			return g.taskError(o, err)
		}
	}
	if o.firstHost {
		if handled, err := g.rediscover(o); handled {
			return err
		}
		o.firstHost = false
		return g.firstUse(o)
	}
	o.interactive = !g.direct || o.offerDecision()
	if g.local {
		if handled, err := g.access(o); handled {
			if err != nil && !errors.Is(err, quit) && !errors.Is(err, applyFailed) && !errors.Is(err, changeGoal) {
				g.diag.failure(o, err)
				return applyFailed
			}
			return err
		}
	}
	if slices.Equal(o.args, []string{"join"}) && !o.preview {
		if err := g.confirmJoin(&o); err != nil {
			return g.taskError(o, err)
		}
	}
	guidedSetup := o.setup
	if o.setup {
		if s, err := g.setupInputs(o.args[1]); err != nil {
			if errors.Is(err, changeGoal) {
				return err
			}
			if errors.Is(err, quit) || errors.Is(err, back) {
				g.p.text("Setup cancelled. No files changed.")
				// Postponing missing inputs is a normal return. A stale
				// grant still needs attention, even after a refusal.
				partial := g.defaults.firstHost && s != nil && !s.NeedsDevices() && (s.HasConfig() || s.HasToken())
				if g.direct && !partial {
					return applyFailed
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
	if !o.verbose && o.localChange() {
		cmd, target := o.localCommand()
		phase := ""
		switch {
		case cmd == "upgrade" && g.backup != nil && g.backup.verified:
			phase = "Checking for service updates after the backup"
		case cmd == "upgrade":
			phase = "Checking managed services for updates"
		case cmd == "maintenance" && target != "update" && target != "update-server":
			phase = "Checking scheduled maintenance"
		}
		if phase != "" {
			progress.Step(g.ctx, phase)
		}
	}
	result, code, err := g.run(g.ctx, o)
	if err != nil {
		if guidedSetup && errors.Is(err, base.ErrDevicesChanged) {
			// Recheck the saved identities. A device that came back
			// unchanged can keep its place in the list.
			yes, askErr := g.confirmReturn([]string{err.Error()}, "Check the saved devices again?")
			if askErr != nil || !yes {
				return askErr
			}
			return g.task([]string{"init", o.args[1], "--setup"})
		}
		// A failed sync or audit may follow a successful commit. Stop here,
		// including when the old executable may already have been replaced.
		_, attempted := errors.AsType[*control.ApplyError](err)
		if !attempted && g.backup != nil && g.backup.verified && errors.Is(err, recovery.ErrBackupRequired) {
			g.diag.warn("Upgrade stopped. The Server check could not use the backup just verified. Check its receipt and the host before continuing.")
			g.diag.checkOutcome(control.Receipt{}, g.backup.id)
			return applyFailed
		}
		if o.id != "" {
			if !attempted && g.reviewed != nil && g.reviewed.ID == o.id {
				r := g.reviewed.Request
				if g.diag.usedReview(err, control.Receipt{ID: o.id, Action: r.Action, Target: r.Target}) {
					return applyFailed
				}
			}
			if errors.Is(err, base.ErrDevicesChanged) {
				// A guided decision can offer a correction before dispatch.
				// Explicit apply goes through dispatch and failure directly.
				return err
			}
			r, _ := result.(control.Receipt)
			g.diag.applyFailure(o, r, err)
			return applyFailed
		}
		if errors.Is(err, recovery.ErrBackupRequired) && slices.Equal(o.args, []string{"upgrade"}) && !o.preview && g.backup == nil {
			return g.backupForUpgrade(o, err)
		}
		return g.taskError(o, err)
	}
	switch x := result.(type) {
	case verifiedUpdate:
		return g.installRequested(o, x.Plan)
	case plan.Plan:
		if g.direct && !o.offerDecision() {
			g.p.review(x, o)
			return nil
		}
		g.p.guided = true
		return g.review(x)
	case []catalog.Entry:
		return g.browseApps(x, o)
	case control.Receipt:
		return g.afterChange(x, o)
	case control.WorkReport:
		if len(o.args) == 1 {
			return g.chooseWork(x)
		}
	case control.RemovalReport:
		return g.chooseRemoval(x)
	}
	g.p.render(result, o, code)
	return nil
}

func newGuide(ctx context.Context, in io.Reader, p, diag printer, defaults options) *guide {
	if !defaults.verbose {
		ctx = progress.StepsOnly(ctx)
	}
	g := &guide{ctx: ctx, input: bufio.NewReader(in), p: p, diag: diag, defaults: defaults, run: dispatch, local: in == os.Stdin && runtime.GOOS == "linux", recheck: control.Recheck}
	g.fresh = g.freshDecision
	return g
}
