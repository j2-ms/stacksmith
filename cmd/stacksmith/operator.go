package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

var errAmbiguousUpdate = errors.New("Choose what to update. Use update cli --plan for Stacksmith itself or plan update for the previous routine service check. Neither preview starts the change.")

// Only a bare, local, terminal request has a new meaning. Old saved plans
// and explicit service requests retain their exact action and target.
func (o *options) routeUpdate(interactive bool) error {
	if !slices.Equal(o.args, []string{"update"}) {
		return nil
	}
	if !interactive || o.asJSON || o.preview || o.host != "" || o.all || o.config != "" || len(o.roots) > 0 {
		return errAmbiguousUpdate
	}
	o.args = []string{"update", "cli"}
	return nil
}

func (o options) localChange() bool {
	return len(o.args) != 0 && isChange(o.args[0]) && !o.check && !o.asJSON && !o.all && o.host == ""
}

// A direct preview can only save a review. The guide can also request a
// plan internally before a decision. Keep recovery advice for that case
// and for apply --plan ID, which never sets the preview flag.
func (o options) localPreview() bool {
	return !o.interactive && o.localChange() && (o.preview || o.args[0] == "plan")
}

func (o options) localCommand() (cmd, target string) {
	args := o.args
	if len(args) > 0 && args[0] == "plan" {
		args = args[1:]
	}
	if len(args) > 0 {
		cmd = args[0]
	}
	if len(args) > 1 {
		target = args[1]
	}
	return cmd, target
}

var appID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

// Reconstruct a single task from parsed, non-secret selections. Never forward
// os.Args, an apply approval, a command line string or a relative file path.
func (o options) operatorArgs(guided bool) ([]string, error) {
	invalid := errors.New("Choose a valid local task before requesting administrator access. Review the command help.")
	if len(o.args) == 0 || o.id != "" || o.erase != "" || o.all || o.host != "" || o.asJSON || o.check {
		return nil, invalid
	}
	args := slices.Clone(o.args)
	cmd, target := o.localCommand()
	plain := args[0] != "plan"
	if len(args) > 2 && plain || len(args) > 3 || o.config != "" && cmd != "init" && cmd != "join" ||
		len(o.roots) > 0 && cmd != "prepare" {
		return nil, invalid
	}
	valid := false
	switch cmd {
	case "work":
		valid = guided && plain && target == ""
	case "adopt":
		valid = adopt.ValidComponent(target)
	case "prepare":
		valid = appID.MatchString(target)
	case "backup", "restore", "recover", "egress":
		if err := validateProtectionTarget(cmd, target, true); err != nil {
			return nil, err
		}
		valid = true
	case "init":
		valid = target == "server" || target == "combined" || target == "filter" && o.config == ""
	case "join":
		valid = base.ValidServer(target) || target == "" && plain && !o.preview
	case "maintenance":
		valid = slices.Contains([]string{"install", "enable", "disable", "update", "update-server"}, target)
	case "upgrade":
		valid = target == ""
	case "update":
		valid = target == "cli" || target == "server" || target == "" && !plain
	case "uninstall":
		valid = slices.Contains([]string{"cli", "services", "all"}, target) ||
			target == "" && guided && plain && !o.preview
	}
	if !valid {
		return nil, invalid
	}
	if o.config != "" {
		if !safeAbsolutePath(o.config) {
			return nil, errors.New("Choose a clean absolute path to the private settings file.")
		}
		args = append(args, "--config", o.config)
	}
	if cmd == "prepare" {
		if len(o.roots) == 0 {
			wd, err := os.Getwd()
			if err != nil {
				return nil, errors.New("Select an absolute catalogue path.")
			}
			o.roots = []string{wd}
		}
		for _, root := range o.roots {
			if !safeAbsolutePath(root) {
				return nil, errors.New("Select a clean absolute catalogue path.")
			}
		}
		args = withRoots(args, o.roots)
	}
	if o.candidate {
		if cmd != "update" || target != "cli" || o.commit != "" || cliupdate.ValidateCandidate(o.tag) != nil {
			return nil, cliupdate.ErrCandidateSyntax
		}
		args = append(args, "--candidate", o.tag)
	} else if o.tag != "" || o.commit != "" {
		if cmd != "update" || target != "cli" || cliupdate.Validate(o.tag, o.commit) != nil {
			return nil, cliupdate.ErrReleaseSyntax
		}
		args = append(args, "--tag", o.tag, "--commit", o.commit)
	}
	if o.purge {
		if cmd != "uninstall" || target != "all" {
			return nil, invalid
		}
		args = append(args, "--purge")
	}
	for _, id := range o.reconciled {
		if cmd != "uninstall" || target != "cli" || !plan.ValidID.MatchString(id) {
			return nil, invalid
		}
		args = append(args, "--reconciled", id)
	}
	if o.firstHost {
		if !o.setup || !slices.Equal(args, []string{"init", "server"}) || o.preview {
			return nil, invalid
		}
		// A retained installation is checked before choosing any new role.
		args = []string{"setup"}
	} else if o.setup {
		args = append(args, "--setup")
	}
	if o.preview {
		args = append(args, "--plan")
	}
	if o.ascii {
		args = append(args, "--ascii")
	}
	if o.verbose {
		args = append(args, "--verbose")
	}
	return args, nil
}

func safeAbsolutePath(s string) bool {
	return validArgument(s) && filepath.IsAbs(s) && filepath.Clean(s) == s
}

// The installed CLI checks the same identity on both sides of sudo. This
// value detects replacement, it does not confer permission or approval.
func taskIdentity(mode, selection string, args []string) (string, string, error) {
	host, err := discovery.LocalHostname()
	if err != nil {
		return "", "", err
	}
	installation, err := cliupdate.InstalledIdentity()
	if err != nil {
		return "", "", cliupdate.ErrInstallation
	}
	return host, plan.Digest([]any{host, installation, mode, selection, args}), nil
}

// The parent stays at its original access level. The child only runs the selected task
// and handles its review, fresh decision and receipt before exiting.
const (
	taskQuit   = 70
	taskFailed = 71
	taskBack   = 72
)

func protectedTask(ctx context.Context, args []string, out, errOut io.Writer) int {
	refuse := func() int {
		(printer{out: errOut, width: 80, ascii: true}).warn("Cannot confirm the original task, terminal or installed copy. Check this host before continuing.")
		return taskFailed
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 || len(args) < 4 {
		return refuse()
	}
	mode, claimed, selection, args := args[0], args[1], args[2], args[3:]
	if mode != "guided" && mode != "direct" || selection != "-" && !plan.ValidID.MatchString(selection) {
		return refuse()
	}
	o, err := parse(args)
	p, interactive := console(out, errOut, o)
	if err != nil || !interactive {
		return refuse()
	}
	canonical, err := o.operatorArgs(mode == "guided")
	if err != nil || !slices.Equal(canonical, args) {
		return refuse()
	}
	_, actual, err := taskIdentity(mode, selection, args)
	if err != nil || actual != claimed {
		return refuse()
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	p.guided = mode == "guided"
	diag := p
	diag.out = errOut
	ctx = diag.progress(ctx, o.verbose)
	g := newGuide(ctx, os.Stdin, p, diag, o)
	g.direct, g.child = !p.guided, true
	if selection != "-" {
		g.binding = selection
	}
	if g.fresh() != nil {
		return refuse()
	}
	err = g.perform(o)
	if errors.Is(err, quit) {
		return taskQuit
	}
	if errors.Is(err, changeGoal) {
		return taskBack
	}
	if directExit(err, diag) != 0 {
		return taskFailed
	}
	return 0
}

func (g *guide) access(o options) (bool, error) {
	cmd, target := o.localCommand()
	if !o.localChange() && !(cmd == "work" && !g.direct && target == "") {
		return false, nil
	}
	if cmd == "update" && target == "cli" && o.tag == "" && !g.child {
		c, err := cliupdate.CheckStable(g.ctx, version)
		if errors.Is(err, cliupdate.ErrLatest) {
			g.p.title("Stacksmith " + version + " is the latest stable version.")
			if o.verbose {
				g.p.text("Compared versions only. The installed file was not checked against the signed release.")
			}
			return true, nil
		}
		if err != nil {
			return true, err
		}
		g.binding = plan.Digest(c)
		g.release = c.Tag
	}
	if !g.child && os.Geteuid() != 0 {
		return true, g.requestAccess(o)
	}
	if g.binding != "" {
		switch {
		case cmd == "update" && target == "cli" && o.tag == "":
			g.ctx = cliupdate.WithSelection(g.ctx, g.binding)
		case cmd == "prepare":
			g.ctx = catalog.WithSelection(g.ctx, g.binding)
		default:
			return true, errors.New("The selected task changed. Start again from the original task.")
		}
	}
	return false, nil
}

func (g *guide) requestAccess(o options) error {
	o.ascii = g.p.ascii
	args, err := o.operatorArgs(!g.direct)
	if err != nil {
		return err
	}
	mode, selection := "guided", g.binding
	if g.direct {
		mode = "direct"
	}
	if selection == "" {
		selection = "-"
	}
	host, identity, err := taskIdentity(mode, selection, args)
	if err != nil {
		return err
	}
	if !systemSudo() {
		return errors.New("The system sudo program is missing or unsafe. No task started. Ask an administrator on this host to run it.")
	}
	cmd, target := o.localCommand()
	reason := "check " + taskName(cmd, target)
	switch {
	case cmd == "uninstall" && o.purge:
		reason = "inventory the private data you would lose"
	case cmd == "uninstall":
		reason = "check what depends on Stacksmith"
	case cmd == "work":
		reason = "read saved work and results"
	case cmd == "join":
		reason = "check the configured Portainer Server"
	case o.setup:
		reason = "check private Server settings"
	case cmd == "update" && target == "cli" && o.candidate:
		reason = "verify candidate " + o.tag + " and the way back to stable"
	case cmd == "update" && target == "cli" && o.tag != "":
		reason = "verify " + o.tag + " against your chosen commit"
	case cmd == "update" && target == "cli":
		reason = "verify Stacksmith " + g.release
		if o.offerDecision() {
			reason = "install Stacksmith " + g.release
		}
	case cmd == "upgrade":
		reason = "check for service updates"
	}
	var notice bytes.Buffer
	p := g.p
	p.out = &notice
	switch {
	case o.firstHost:
		p.text("I need sudo to check saved work and local services on " + host + ". Nothing will be installed yet.")
	case o.setup || cmd == "join" && target == "":
		p.text("I need sudo to finish checking " + host + ". Nothing will be installed yet.")
	default:
		p.text("I need sudo on " + host + " to " + reason + ".")
	}
	if _, err := notice.WriteTo(g.p.out); err != nil {
		return err
	}
	if g.fresh == nil || g.fresh() != nil || g.ctx.Err() != nil {
		return errors.New("The terminal is no longer available. The task did not start.")
	}
	command := exec.CommandContext(g.ctx, "/usr/bin/sudo", append([]string{"--", cliupdate.InstalledPath, "--local-task", mode, identity, selection}, args...)...)
	command.Dir = "/"
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
	if g.p.color {
		command.Env = append(command.Env, "TERM=xterm")
	}
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Let sudo handle authentication, forward the interrupt, and restore the
	// terminal. Stacksmith never reads a password or retries authentication.
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = 5 * time.Second
	err = command.Run()
	// Discard input left behind by authentication before returning to the
	// original account, even if access was denied. A dead terminal ends it.
	if !g.direct && g.fresh() != nil {
		g.diag.interruptedSession(host, o)
		return applyFailed
	}
	if err == nil {
		return nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		switch exit.ExitCode() {
		case taskQuit:
			return quit
		case taskBack:
			return changeGoal
		case taskFailed:
			return applyFailed
		}
	}
	if g.ctx.Err() != nil || command.ProcessState != nil && command.ProcessState.ExitCode() < 0 {
		g.diag.interruptedSession(host, o)
		return applyFailed
	}
	g.diag.accessUnconfirmed(o)
	return applyFailed
}

func (p printer) accessUnconfirmed(o options) {
	if o.localPreview() {
		p.warn("Could not confirm the preview. No change started. If sudo refused, ask an administrator.")
		return
	}
	p.warn("Could not confirm administrator access or completion. If sudo refused, ask an administrator.")
	cmd, target := o.localCommand()
	switch {
	case cmd == "update" && target == "cli":
		p.text("If the update started, check offline before using the CLI")
		p.raw("sudo stacksmith-recover")
	case cmd == "uninstall":
		p.text("If removal started, check the record before continuing")
		p.raw(removalCheckGuide)
	case cmd == "work":
		p.text("For a possible CLI update, check offline first")
		p.raw("sudo stacksmith-recover")
		p.text("For a possible removal")
		p.raw(removalCheckGuide)
	default:
		p.text("If a change started, check saved work before continuing")
		p.raw(sudoCLI + "work")
	}
}

func (p printer) interruptedSession(host string, o options) {
	cmd, target := o.localCommand()
	switch {
	case o.localPreview():
		where := ""
		if host != "" {
			where = " on " + host
		}
		p.warn("Preview interrupted" + where + ". No change started. A review may have been saved.")
		p.raw(sudoCLI + "work")
	case cmd == "update" && target == "cli":
		p.warn("Update interrupted. Check " + host + " offline before continuing.")
		p.raw("sudo stacksmith-recover")
	case cmd == "uninstall":
		p.warn("Removal interrupted on " + host + ". Do not replay it.")
		if o.purge {
			target = "purge"
		}
		p.offlineRemoval(target, "")
	case cmd == "work":
		// The protected resume session may have selected a CLI change.
		// The parent knows the host, but not which task started.
		p.warn("Session interrupted on " + host + ". Do not replay a change.")
		p.text("For a CLI update, check offline first")
		p.raw("sudo stacksmith-recover")
		p.text("For removal, check the private record and journal")
		p.raw(removalCheckGuide)
		p.text("For other work")
		p.raw(sudoCLI + "work")
	default:
		p.warn("Session interrupted. Check saved work on " + host + " before continuing.")
		p.raw(sudoCLI + "work")
	}
}
