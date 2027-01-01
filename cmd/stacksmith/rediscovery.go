package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// Only an explicit setup in a local Linux terminal looks for private state.
// A new host keeps the normal choice of roles before any access request.
func (g *guide) rediscover(o options) (bool, error) {
	if !g.local {
		return false, nil
	}
	if !control.SetupEvidence() {
		if g.child {
			g.diag.warn("I can no longer find the saved work. Check this host before continuing.")
			return true, applyFailed
		}
		return false, nil
	}
	if os.Geteuid() != 0 {
		// setup requested a local check. The protected task still needs a
		// separate decision for Server contact, private writes or installation.
		err := g.requestAccess(o)
		if err != nil && !errors.Is(err, applyFailed) && !errors.Is(err, quit) && !errors.Is(err, changeGoal) {
			g.diag.warn(explanation(err.Error()))
			g.diag.text("To check saved work again on this host")
			g.diag.shell("stacksmith setup")
			return true, applyFailed
		}
		if errors.Is(err, changeGoal) {
			return false, nil
		}
		return true, err
	}
	g.diag.text("Checking saved work and local services.")
	x, err := control.InspectSetup(g.returnContext())
	if err != nil {
		return true, g.returnProblem(err)
	}
	if len(x.EarlierCustom) > 0 {
		useDefault, err := g.earlierSettings(x)
		if !useDefault || err != nil {
			return true, g.savedResult(err)
		}
	}
	if x.OlderReviews && len(x.Pending) > 0 {
		g.p.text("Showing the latest review for each role using the default settings. For earlier reviews")
		g.p.shell("stacksmith resume")
	}
	switch {
	case x.Installed.Target.Host() != "":
		return true, g.resumeManagement(x.Host, x.Role, x.Installed.Target.Host(), x.Installed.LoginURL, x.Reconnect)
	case len(x.Pending) > 1:
		for _, item := range x.Pending {
			if item.Action == "init" {
				g.p.text("Server gives Portainer direct Docker access. Combined gives that access to a local Agent.")
				break
			}
		}
		return true, g.savedResult(g.chooseWork(control.WorkReport{Host: x.Host, Items: x.Pending}))
	case len(x.Pending) == 1:
		return true, g.savedResult(g.resumeSetup(x.Pending[0]))
	case x.Role == "agent":
		if x.SecretOnly {
			g.p.text("The Agent settings file is missing.")
		}
		return true, g.savedResult(g.task([]string{"join"}))
	case x.ChooseServerRole || x.Role == "server" || x.Role == "combined":
		if x.SecretOnly {
			g.p.text("Found a Cloudflare token without a settings file. If it was for apps on an Agent, quit and restore the Agent settings first.")
		} else if x.ChooseServerRole {
			g.p.text("Found private Server settings. They don't say which service gets Docker access.")
		}
		if x.ChooseServerRole {
			role, err := g.savedServerRole(x.Host)
			if err != nil {
				g.p.text("Kept the saved settings. No services started.")
				return true, err
			}
			x.Role = role
		} else if x.Role == "combined" {
			g.p.text("Rechecking combined setup with a local Agent.")
		} else {
			g.p.text("Rechecking Server setup with direct Docker access.")
		}
		return true, g.savedResult(g.task([]string{"init", x.Role, "--setup"}))
	default:
		g.p.text("No prior Portainer setup in the saved work.")
		if g.child {
			return true, changeGoal
		}
		return false, nil
	}
}

// An old custom review can identify settings without granting permission
// to use them. Opening one is read-only. A different setup has a separate
// path and must still review its own Server or Agent access.
func (g *guide) earlierSettings(x control.SetupState) (bool, error) {
	var view bytes.Buffer
	p := g.p
	p.out = &view
	p.title("Earlier setup choices on " + x.Host)
	p.text("No services started. Choose a number for the command to review those settings again.")
	for i, item := range x.EarlierCustom {
		p.title(strconv.Itoa(i+1) + ". " + savedTaskName(item))
		p.workSources(item)
	}
	for {
		p.heading("Choose a number or type default for the usual settings. Enter stops.")
		answer, err := g.readDecision(&view)
		if err != nil || answer == "" {
			return false, err
		}
		if answer == "default" {
			return true, nil
		}
		n, err := strconv.Atoi(answer)
		if err != nil || n < 1 || n > len(x.EarlierCustom) || strconv.Itoa(n) != answer {
			g.diag.warn("Use a number from the list or type default.")
			continue
		}
		item := x.EarlierCustom[n-1]
		return false, g.openWork(control.WorkReport{Host: x.Host, Items: x.EarlierCustom}, item)
	}
}

func (g *guide) savedServerRole(host string) (string, error) {
	for {
		var view bytes.Buffer
		p := g.p
		p.out = &view
		p.heading("Which service should manage Docker on " + host + "?")
		p.text("Both choices run Portainer here after you approve installation.")
		p.text("1. Server (s). Portainer gets direct Docker access.")
		p.text("2. Combined (c). A local Agent gets Docker access. Register it in Portainer.")
		p.heading("Choose 1 or 2. Enter keeps the settings and quits.")
		answer, err := g.readDecision(&view)
		if err != nil || answer == "" {
			return "", backOr(err)
		}
		switch strings.ToLower(answer) {
		case "1", "s", "server":
			return "server", nil
		case "2", "c", "combined":
			return "combined", nil
		}
		g.diag.warn("Choose 1 for Server or 2 for Combined.")
	}
}

// A partial setup has already selected the role. Backing out at its first
// missing field leaves those settings in place, even across a sudo boundary.
func (g *guide) savedResult(err error) error {
	if errors.Is(err, changeGoal) {
		g.p.text("Kept the saved settings. No services started.")
		return quit
	}
	return err
}

func (g *guide) returnContext() context.Context {
	if g.defaults.verbose {
		return g.ctx
	}
	return progress.With(g.ctx, func(string) {})
}

func (g *guide) returnProblem(err error) error {
	if errors.Is(err, control.ErrRetiredSetup) {
		g.p.text(err.Error())
		g.p.raw(removalGuide + "#reuse-retained-data")
		return nil
	}
	// Joined errors separate their messages with a newline. Keep a word
	// boundary when the terminal strips control characters.
	g.diag.warn(explanation(strings.ReplaceAll(err.Error(), "\n", " ")))
	g.diag.text("Keep the current services and settings in place.")
	switch {
	case errors.Is(err, control.ErrStatusOnly):
		g.diag.shell("stacksmith status")
	case errors.Is(err, control.ErrSetupHistory):
		g.diag.raw(sudoCLI + "work")
	default:
		g.diag.raw(sudoCLI + "doctor")
	}
	return applyFailed
}

func (g *guide) confirmReturn(lines []string, question string) (bool, error) {
	return g.confirm(cli.Question{
		Review: cli.Section{Text: lines}, Prompt: question, OnEnter: "leave things as they are",
	})
}

func (g *guide) resumeSetup(item control.WorkItem) error {
	if !item.Created.IsZero() {
		g.p.field("Review saved on "+item.Host, item.Created.UTC().Format("2 Jan 2006 15:04:05 UTC"))
	}
	if item.Action == "init" {
		if item.Target == "combined" {
			g.p.text("Combined setup gives a local Agent Docker access.")
		} else {
			g.p.text("Server setup gives Portainer direct Docker access.")
		}
	}
	if item.UsesCustomConfig() {
		return g.openWork(control.WorkReport{Host: item.Host, Items: []control.WorkItem{item}}, item)
	}
	if item.Action == "join" {
		var view bytes.Buffer
		p := g.p
		p.out = &view
		p.title("Saved Agent setup on " + item.Host)
		p.text("The Agent would let " + item.Target + " manage Docker on this host.")
		return g.offerRecheck(&view, item, false)
	}
	// A saved Server plan checks local readiness and management DNS only.
	// It still requires a fresh, separate decision before installation.
	return g.recheckPlan(item)
}

func (g *guide) resumeManagement(host, role, server, login string, reconnect func(context.Context) (string, error)) error {
	service := "Portainer"
	switch role {
	case "combined":
		service = "Portainer with a local Agent"
	case "agent":
		service = "The Portainer Agent"
	}
	yes, err := g.confirm(cli.Question{
		Review: cli.Section{
			Title: service + " is already running on " + host + ".",
			Text:  []string{"This checks status once over HTTPS without credentials. Services, settings and ownership stay unchanged."},
		},
		Prompt: "Check " + server + "?", OnEnter: "skip the Server check",
	})
	if err != nil || !yes {
		g.p.text("No Server contacted. Nothing changed.")
		return err
	}
	g.diag.text("Checking the installation and Portainer status.")
	observed, err := reconnect(g.returnContext())
	if err != nil {
		return g.returnProblem(err)
	}
	g.p.title(host + g.p.sep() + "Portainer " + observed + " answered over HTTPS")
	if role == "agent" {
		g.p.text("Sign in to " + server + " at your usual administrator address.")
	} else {
		if strings.HasSuffix(login, ":9443") {
			g.p.text("For remote access, verify the restricted forward to 127.0.0.1:9443 first.")
			g.p.text("Sign in with your existing account")
		} else {
			g.p.text("Sign in with your existing account on an allowed device")
		}
		g.p.raw(login)
	}
	if role == "server" {
		g.p.text("On Home, open local.")
	} else {
		g.p.text("On Home, open the existing environment. Never add it twice.")
		if role == "combined" {
			g.p.text("First registration only, use the local Agent")
			g.p.raw("portainer_agent:9001")
		} else {
			g.p.text("For a first registration, check the private route to the Agent")
		}
		g.p.raw(bootstrapGuide + "register-the-agent")
	}
	g.p.verifyDockerHost(host)
	if role != "agent" {
		g.p.heading("First sign-in?")
		g.p.text("Use admin and the temporary password. Change it under My account, then sign in again.")
		if g.defaults.verbose {
			g.p.text("If Stacksmith generated the password, read it privately as an administrator. Keep the file mounted.")
			g.p.raw("/etc/stacksmith/core/admin-password")
			if role == "server" {
				g.p.environmentWizard()
			}
		}
		g.p.raw(bootstrapGuide + "complete-sign-in")
	}
	return nil
}
