package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

const temporaryPassword = "Generate a temporary password in your password manager. Use 20 to 64 printable ASCII characters without spaces. Include at least eight distinct characters."

// A fresh, local command expresses intent only for an ordinary, verified
// stable replacement. Neither a saved request, a preview nor sudo can stand
// in for that command. The controller checks the scope again under lock.
type verifiedUpdate struct{ plan.Plan }

func (g *guide) installRequested(o options, x plan.Plan) error {
	r := x.Request
	if !g.local || !g.direct || !o.interactive || !o.offerDecision() ||
		!slices.Equal(o.args, []string{"update", "cli"}) || o.tag != "" || o.commit != "" || o.candidate ||
		!plan.ValidID.MatchString(g.binding) || !x.Matches(x.ID) || !x.Current(time.Now()) ||
		r.Action != "update" || r.Target != "cli" || !r.PublishedStable || r.Candidate {
		g.diag.warn("Cannot confirm the requested update. Nothing installed.")
		return applyFailed
	}
	// No input is requested. Check the originating terminal again after the
	// download in case it disappeared while the release was being verified.
	var notice bytes.Buffer
	p := g.p
	p.out = &notice
	p.text("Updating Stacksmith from " + version + " to " + r.Tag + ". Services stay up.")
	if _, err := notice.WriteTo(g.p.out); err != nil || g.fresh == nil || g.fresh() != nil || g.ctx.Err() != nil {
		g.diag.warn("Update interrupted before installation. Check saved work on this host.")
		return applyFailed
	}
	install := *g
	install.reviewed = &x
	return install.perform(options{args: []string{"apply"}, id: x.ID, requestedUpdate: true, verbose: o.verbose})
}

// A direct, explicit preview always stops after saving the plan. A guided task
// uses the same planner but supplies its own decision after the review.
func (o options) offerDecision() bool {
	return len(o.args) > 0 && isChange(o.args[0]) && o.args[0] != "plan" &&
		!o.preview && !o.asJSON && !o.all && o.host == "" && !o.check
}

// Keep a deliberate action word for removal, granting a remote Server
// Docker access, the standalone filter and possible database migrations.
func decisionPrompt(x plan.Plan) (question, word string) {
	r, host := x.Request, x.Host
	switch r.Action {
	case "upgrade":
		if x.Impact.BackupRequired {
			return "Upgrade services including Portainer Server on " + host + "?", "upgrade"
		}
		if len(x.Impact.Changes) == 0 && len(x.Impact.Restarts) == 0 {
			return "Check the installed services on " + host + "?", ""
		}
		return "Upgrade the reviewed services on " + host + "?", ""
	case "update", "maintenance":
		switch r.Target {
		case "cli":
			if r.Candidate {
				return "Try CLI candidate " + r.Tag + " on " + host + "?", ""
			}
			return "Update Stacksmith to " + r.Tag + " on " + host + "?", ""
		case "server", "update-server":
			return "Update Portainer Server on " + host + "?", "update"
		case "", "update":
			return "Run routine service updates on " + host + "?", ""
		case "disable":
			if len(x.Impact.Changes) == 0 {
				return "Check that scheduled maintenance is paused on " + host + "?", ""
			}
			return "Pause scheduled maintenance on " + host + "?", ""
		case "enable":
			return "Enable scheduled maintenance on " + host + "?", ""
		case "install":
			return "Install the updater on " + host + " with scheduling off?", ""
		}
		if v, ok := strings.CutPrefix(r.Target, "agent-v"); ok {
			return "Update Portainer Agent to " + v + " on " + host + "?", ""
		}
	case "uninstall":
		switch r.Target {
		case "cli":
			return "Remove the Stacksmith CLI from " + host + "?", "remove"
		case "services":
			return "Retire the reviewed services on " + host + " and keep the CLI?", "remove services"
		case "all":
			return "Retire the reviewed services and remove the CLI from " + host + "?", "remove all"
		case "purge":
			if eraseHost.MatchString(host) {
				return "Permanently erase the reviewed data and remove Stacksmith from " + host + "?", "erase " + host
			}
		}
	case "join":
		server := r.Target
		if server == "" {
			server = "the configured server"
		}
		return "Let " + server + " manage Docker on " + host + "?", "join"
	case "init":
		switch r.Target {
		case "server":
			return "Install Portainer and Traefik on " + host + " now?", ""
		case "combined":
			return "Install Portainer, Agent and Traefik on " + host + " now?", ""
		case "filter":
			if len(x.Impact.Changes) == 0 {
				return "Test the existing Docker filter on " + host + "?", ""
			}
			return "Install the Docker socket filter on " + host + "?", "install"
		}
	case "adopt":
		if len(x.Impact.Changes) == 0 {
			return "Check the saved baselines on " + host + "?", ""
		}
		if r.Target == "" || r.Target == "all" {
			return "Save the new baselines on " + host + "?", ""
		}
		return "Record a baseline for " + r.Target + " on " + host + "?", ""
	case "prepare":
		if len(x.Impact.Changes) == 0 {
			return "Check file requirements for " + r.Target + " on " + host + "?", ""
		}
		return "Prepare files for " + r.Target + " on " + host + "?", ""
	case "backup":
		return "Back up " + r.Target + " on " + host + "?", ""
	case "restore", "recover":
		app, _, _ := strings.Cut(r.Target, "@")
		return "Stage a private copy of " + app + " on " + host + "?", ""
	case "egress":
		switch r.Target {
		case "init":
			if len(x.Impact.Changes) == 0 {
				return "Check the existing Iron Proxy settings on " + host + "?", ""
			}
			return "Prepare Iron Proxy settings on " + host + "?", ""
		case "verify":
			return "Test Iron Proxy connections from " + host + "?", ""
		}
	}
	return "", ""
}

// Show the complete review, then discard anything typed before the prompt.
// Do this on every attempt, including a retry after a typing mistake.
func (g *guide) readDecision(view *bytes.Buffer) (string, error) {
	if _, err := view.WriteTo(g.p.out); err != nil {
		return "", err
	}
	if g.fresh == nil || g.fresh() != nil {
		return "", errors.New("could not confirm fresh terminal input")
	}
	return g.read("")
}

func (g *guide) review(x plan.Plan) error {
	if now := time.Now(); !x.Matches(x.ID) || !x.Current(now) {
		g.diag.warn("This review is invalid or expired. Run the original command again.")
		return applyFailed
	}
	if x.Request.Config != "" && !validArgument(x.Request.Config) {
		g.diag.warn("Cannot display the settings path safely. The change has not started.")
		return applyFailed
	}
	for _, path := range x.Request.Catalogs {
		if !validArgument(path) {
			g.diag.warn("Cannot display the catalogue path safely. The change has not started.")
			return applyFailed
		}
	}
	if lines := x.Impact.Result(); len(lines) != 0 {
		g.p.unchanged(x, lines, g.defaults.verbose)
		return nil
	}
	if step := g.backup; step != nil && !step.verified {
		if x.Request.Action != "backup" || x.Request.Target != "portainer" || x.Host == "" {
			g.diag.warn("Cannot confirm the Portainer backup plan. The upgrade has not started.")
			return applyFailed
		}
		step.id, step.host = x.ID, x.Host
	}
	question, word := decisionPrompt(x)
	if question == "" {
		g.diag.warn("Cannot confirm this change here. The plan is saved. Nothing has started.")
		return applyFailed
	}
	var buf bytes.Buffer
	p := g.p
	p.guided, p.out = true, &buf
	install := x.Request.Action == "init" && (x.Request.Target == "server" || x.Request.Target == "combined") || x.Request.Action == "join"
	full := p.proposal(x, g.defaults)
	for {
		// Show the available choices once. On a typo repeat just the
		// question and the exact action required, never the preceding lesson.
		if buf.Len() != 0 {
			p.raw("")
			if !full {
				p.text("Type details for the full review.")
			}
			if install {
				if x.Request.Action == "init" && g.local {
					p.text("After yes, set a temporary admin password.")
				}
				p.text("Enter keeps the review for later.")
			} else {
				p.text("Press Enter to decide later.")
			}
		}
		if word == "" {
			p.title(question + " [y/N]")
		} else {
			p.title(question)
			p.text("Type " + word + " to continue.")
		}
		s, err := g.readDecision(&buf)
		answer := strings.ToLower(s)
		if err != nil || answer == "" || answer == "n" || answer == "no" {
			if install {
				g.p.text("Kept the review on " + x.Host + ". No services started.")
			} else {
				g.p.text("Saved the review for " + taskName(x.Request.Action, x.Request.Target) + " on " + x.Host + ". No change started.")
			}
			if !x.Current(time.Now()) {
				g.p.text("The review expired. Run the original command to start again.")
			} else if len(x.Request.Reconciled) > 0 {
				g.p.deferredRemoval(x)
			} else {
				g.continueLater(x.Request)
			}
			if err == nil || errors.Is(err, back) {
				return nil
			}
			return err
		}
		// Reading details, correcting an answer and approving all use
		// the same review. Never carry an answer forward.
		if now := time.Now(); !x.Matches(x.ID) || !x.Current(now) {
			g.diag.warn("This review changed or expired. Nothing started. Run the original command again.")
			return applyFailed
		}
		if answer == "details" {
			p.evidence(x)
			full = true
			continue
		}
		if word == "" && answer != "y" && answer != "yes" {
			g.diag.warn("Answer y for yes or n for no. Enter means no.")
			continue
		}
		if word != "" && s != word {
			g.diag.warn("That did not match. Enter saves this for later.")
			continue
		}
		// The answer never supplies the target or ID. Apply reloads and
		// revalidates this exact plan under the host lock before dispatch.
		err = g.applyReviewed(x)
		if errors.Is(err, base.ErrDevicesChanged) {
			if canReselect(x.Request) {
				return g.task([]string{"init", x.Request.Target, "--setup"})
			}
			g.diag.warn(err.Error())
			return applyFailed
		}
		return err
	}
}

func (g *guide) continueLater(r plan.Request) {
	if g.local && (canReselect(r) || r.Action == "join" && r.Config == "") {
		g.p.text("To continue setup on this host")
		g.p.shell("stacksmith setup")
		return
	}
	g.p.shell("stacksmith resume")
}

func (g *guide) applyReviewed(x plan.Plan) error {
	selected := *g
	selected.reviewed = &x
	args := []string{"apply", "--plan", x.ID}
	if x.Request.Action == "uninstall" && x.Request.Target == "purge" {
		args = append(args, "--erase", x.Host)
	}
	if !g.local || x.Request.Action != "init" || x.Request.Target != "server" && x.Request.Target != "combined" {
		if !g.defaults.verbose {
			switch x.Request.Action {
			case "upgrade":
				progress.Step(g.ctx, "Rechecking the selected service images")
			case "backup":
				progress.Step(g.ctx, "Creating the encrypted backup")
			}
		}
		return selected.task(args)
	}
	g.p.raw("")
	g.p.title("First sign-in as admin")
	g.p.text(temporaryPassword)
	g.p.text("Portainer reads it from a private file at startup. Change it after signing in.")
	g.p.text("Enter cancels installation and keeps the review.")
	for {
		// Never normalize the password. A pasted space must be rejected
		// here rather than silently changing what the operator will type.
		value, err := navigation(g.hiddenInput("Temporary password for admin"))
		if err != nil || value == "" {
			return g.stopBeforePassword(x.Request, err)
		}
		password := []byte(value)
		ctx, err := base.WithFirstPassword(g.ctx, x.ID, password)
		if err != nil {
			clear(password)
			g.diag.warn(err.Error())
			continue
		}
		defer clear(password)
		// Do not carry a private answer into a correction, a later review
		// or another action in a longer session.
		selected.ctx = ctx
		return selected.task(args)
	}
}

func (g *guide) stopBeforePassword(r plan.Request, err error) error {
	if errors.Is(err, errTerminalRestore) {
		g.diag.warn(errTerminalRestore.Error())
	} else if errors.Is(err, errHiddenUnavailable) {
		g.diag.warn(explanation(errHiddenUnavailable.Error()))
	}
	g.p.text("Installation has not started. The review is saved.")
	g.continueLater(r)
	if err != nil && !errors.Is(err, quit) && !errors.Is(err, back) {
		// The result above is final. Never print an input error or the
		// generic interruption message after a private prompt.
		return applyFailed
	}
	return err
}

func canReselect(r plan.Request) bool {
	return r.Action == "init" && (r.Target == "server" || r.Target == "combined") && r.Config == ""
}

// Use the exact changes from the saved plan. File metadata, individual
// probes, timing and audit ID remain available in place through details.
func (p printer) installReview(x plan.Plan) {
	p.raw("")
	title := "Review installation"
	if x.Request.Action == "join" {
		title = "Connect to " + x.Request.Target
	}
	p.title(x.Host + p.sep() + title)
	p.planSources(x.Request.Config, nil)
	p.setupLines(x.Impact.Changes)
	if len(x.Impact.Preserves) > 0 {
		p.text("Unchanged" + p.sep() + strings.Join(x.Impact.Preserves, ", ") + ".")
	}
	p.text(x.Impact.Recovery)
}

func (g *guide) afterChange(x control.Receipt, o options) error {
	step := g.backup
	if step != nil && !step.verified && (x.ID != step.id || o.id != step.id || x.Host != step.host || x.Action != "backup" || x.Target != "portainer") {
		g.diag.warn("Cannot confirm the backup receipt. Check saved work and the journal before continuing. The upgrade has not started.")
		return applyFailed
	}
	var buf bytes.Buffer
	p := g.p
	p.out = &buf
	p.guided = false
	if step != nil && !step.verified && x.Status == "applied" {
		p.backupReceipt(x, o.verbose, false)
	} else {
		p.receipt(x, o)
	}
	if _, err := buf.WriteTo(g.p.out); err != nil {
		g.diag.warn("Could not display the result. Do not repeat the change.")
		g.diag.checkOutcome(x, o.id)
		return applyFailed
	}
	if x.Status != "applied" {
		return applyFailed
	}
	if step != nil && !step.verified {
		step.verified = true
		return nil
	}
	return nil
}

func (g *guide) directReview(x plan.Plan) int {
	g.direct, g.p.guided = true, true
	return directExit(g.review(x), g.diag)
}

func directExit(err error, diag printer) int {
	switch {
	case err == nil, errors.Is(err, quit), errors.Is(err, back), errors.Is(err, changeGoal):
		return 0
	case !errors.Is(err, applyFailed):
		diag.warn("The review was interrupted. No further action requested.")
	}
	return 1
}
