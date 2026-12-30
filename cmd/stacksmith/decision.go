package main

import (
	"bytes"
	"errors"
	"strings"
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

// Routine changes use a default-no question. Keep a deliberate action word
// for removal, Docker access and a possible Portainer database migration.
func decisionPrompt(x plan.Plan) (question, word string) {
	r, host := x.Request, x.Host
	switch r.Action {
	case "update", "maintenance":
		switch r.Target {
		case "cli":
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
		return "Remove the Stacksmith CLI from " + host + "?", "remove"
	case "join":
		server := r.Target
		if server == "" {
			server = "the configured server"
		}
		return "Let " + server + " manage Docker on " + host + "?", "join"
	case "init":
		switch r.Target {
		case "server":
			return "Install Portainer Server and Traefik on " + host + "?", "install"
		case "combined":
			return "Install Portainer Server, Agent and Traefik on " + host + "?", "install"
		case "filter":
			return "Install the Docker socket filter on " + host + "?", "install"
		}
	case "adopt":
		if len(x.Impact.Changes) == 0 {
			return "Check the saved baselines on " + host + "?", ""
		}
		if r.Target == "" || r.Target == "all" {
			return "Record baselines for all recognized components on " + host + "?", ""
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
	question, word := decisionPrompt(x)
	if question == "" {
		g.diag.warn("Cannot confirm this change here. The plan is saved. Nothing has started.")
		return applyFailed
	}
	var buf bytes.Buffer
	p := g.p
	p.guided, p.out = true, &buf
	p.review(x, options{})
	p.raw("")
	p.text("Press Enter to decide later.")
	for {
		if word == "" {
			p.title(question + " [y/N]")
		} else {
			p.title(question)
			p.text("Type " + word + " to continue.")
		}
		s, err := g.readDecision(&buf)
		answer := strings.ToLower(s)
		if err != nil || answer == "" || answer == "n" || answer == "no" {
			g.p.text("Plan saved. The change has not started.")
			g.p.text(`In the Linux menu on this host, choose "` + savedWorkLabel + `".`)
			return err
		}
		if word == "" && answer != "y" && answer != "yes" {
			g.diag.warn("Answer y for yes or n for no. Enter means no.")
			continue
		}
		if word != "" && s != word {
			g.diag.warn("Type " + word + " or press Enter to decide later.")
			continue
		}
		if now := time.Now(); now.Before(x.Created) || !now.Before(x.Expires) {
			g.diag.warn("This plan expired. The change has not started. Review a new plan.")
			return applyFailed
		}
		// The answer never supplies the target or ID. Apply reloads and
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
		label = "Check managed files"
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
