package main

import (
	"bytes"
	"errors"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// A direct, explicit preview always stops after saving the plan. The menu
// uses the same planner but supplies its own decision after the review.
func (o options) offerDecision() bool {
	return len(o.args) > 0 && isChange(o.args[0]) && o.args[0] != "plan" &&
		!o.preview && !o.asJSON && !o.all && o.host == "" && !o.check
}

func decisionWord(r plan.Request) string {
	switch r.Action {
	case "uninstall":
		return "remove"
	case "init":
		return "install"
	case "adopt":
		return "record"
	case "maintenance":
		switch r.Target {
		case "disable":
			return "pause"
		case "enable":
			return "enable"
		case "install":
			return "install"
		}
	case "update", "prepare", "join", "restore", "recover", "backup":
		return r.Action
	}
	return "apply"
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
	if now := time.Now(); !x.Matches(x.ID) || now.Before(x.Created) || !now.Before(x.Expires) {
		g.diag.warn("This plan is invalid or expired. Review a new plan before continuing.")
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
	var buf bytes.Buffer
	p := g.p
	p.guided, p.out = true, &buf
	p.review(x, options{})
	word := decisionWord(x.Request)
	p.raw("")
	switch {
	case x.Request.Action == "update" && x.Request.ChangesCLI():
		p.title("Install Stacksmith " + x.Request.Tag + " on " + x.Host + " now?")
	case x.Request.Action == "uninstall":
		p.title("Remove Stacksmith from " + x.Host + " now?")
	case x.Request.Action == "update":
		p.title("Update services on " + x.Host + " now?")
	default:
		p.title("Start this change on " + x.Host + " now?")
	}
	for {
		p.text("Type " + word + " to continue.")
		p.text("Press Enter to decide later.")
		s, err := g.readDecision(&buf)
		if err != nil || s == "" {
			g.p.text("Plan saved. The change has not started.")
			g.p.text("Choose 13 in the menu to review saved work.")
			return err
		}
		if s != word {
			g.diag.warn("That answer did not start the change.")
			continue
		}
		if now := time.Now(); now.Before(x.Created) || !now.Before(x.Expires) {
			g.diag.warn("This plan expired. The change has not started. Review a new plan.")
			return applyFailed
		}
		// The typed word never supplies the target or ID. Apply reloads and
		// revalidates this exact plan under the host lock before dispatch.
		return g.task([]string{"apply", "--plan", x.ID})
	}
}

func (g *guide) afterChange(x control.Receipt, o options) error {
	var buf bytes.Buffer
	p := g.p
	p.out = &buf
	p.receipt(x, o)
	if _, err := buf.WriteTo(g.p.out); err != nil {
		g.diag.warn("Could not display the result. Check the host and operation journal. Do not repeat the change.")
		return applyFailed
	}
	if x.Status != "applied" {
		return applyFailed
	}
	if x.Target == "cli" && (x.Action == "update" || x.Action == "uninstall") {
		// The running menu belongs to the replaced or unlinked executable.
		return quit
	}
	if g.direct {
		return nil
	}
	args := []string{"doctor"}
	label := "Check health and access"
	switch {
	case x.Action == "prepare":
		if len(x.Catalogs) == 0 {
			return g.done()
		}
		args = withRoots([]string{"verify", x.Target}, x.Catalogs)
		label = "Verify the prepared files"
	case x.Action == "maintenance" && x.Target == "disable":
		args = []string{"status"}
		label = "Check service status"
	}
	g.p.text("c  " + label)
	s, err := g.ask(question{"Enter goes back. q quits.", "", func(s string) error {
		if s != "" && s != "c" {
			return errors.New("choose c to check, Enter to go back or q to quit")
		}
		return nil
	}})
	if err != nil || s != "c" {
		return err
	}
	return g.task(args)
}

func (g *guide) directReview(x plan.Plan) int {
	g.direct, g.p.guided = true, true
	err := g.review(x)
	switch {
	case err == nil, errors.Is(err, quit), errors.Is(err, back):
		return 0
	case !errors.Is(err, applyFailed):
		g.diag.warn("The review was interrupted. No further action requested.")
	}
	return 1
}
