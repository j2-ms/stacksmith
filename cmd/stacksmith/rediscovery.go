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
	"github.com/j2-ms/stacksmith/internal/discovery"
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
		host, err := discovery.LocalHostname()
		if err != nil {
			return true, g.taskError(o, err)
		}
		yes, err := g.confirmReturn([]string{
			"I found saved work on " + host + ".",
			"sudo may ask for your password. Nothing will be installed yet.",
		}, "Check it with sudo?")
		if err != nil || !yes {
			g.p.text("Saved work unchecked. Nothing changed.")
			return true, err
		}
		err = g.requestAccess(o)
		if err != nil && !errors.Is(err, applyFailed) && !errors.Is(err, quit) && !errors.Is(err, changeGoal) {
			g.diag.warn("I couldn't confirm the result on " + host + ".")
			g.diag.text(explanation(err.Error()))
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
		g.p.text("For the same role and default settings, I'm showing the latest review. To see earlier reviews, run")
		g.p.raw("stacksmith resume")
	}
	switch {
	case x.Installed.Target.Host() != "":
		return true, g.resumeManagement(x.Host, x.Role, x.Installed.Target.Host(), x.Installed.LoginURL, x.Reconnect)
	case len(x.Pending) > 1:
		g.p.text("I found several setup choices. Open the one you want to check.")
		for _, item := range x.Pending {
			if item.Action == "init" {
				g.p.text("Server gives Portainer direct Docker access. Combined gives access to a local Agent.")
				break
			}
		}
		return true, g.savedResult(g.chooseWork(control.WorkReport{Host: x.Host, Items: x.Pending}))
	case len(x.Pending) == 1:
		return true, g.savedResult(g.resumeSetup(x.Pending[0]))
	case x.Role == "agent":
		if x.SecretOnly {
			g.p.text("Found an Agent secret. I'll keep it. The Agent settings file is missing.")
		} else {
			g.p.text("Found private Agent settings. I'll keep them.")
		}
		return true, g.savedResult(g.task([]string{"join"}))
	case x.ChooseServerRole || x.Role == "server" || x.Role == "combined":
		if x.SecretOnly {
			g.p.text("Found a Cloudflare token without a settings file. I'll keep the token. If it was for apps on an Agent, quit and restore the Agent settings first.")
		} else {
			g.p.text("Found private Server settings. I'll keep them.")
		}
		if x.ChooseServerRole {
			role, err := g.savedServerRole(x.Host)
			if err != nil {
				g.p.text("Kept the saved settings. No services started.")
				return true, err
			}
			x.Role = role
		} else if x.Role == "combined" {
			g.p.text("I'll recheck the previous choice to let a local Agent manage Docker.")
		} else {
			g.p.text("I'll recheck the previous choice to let Portainer manage Docker directly.")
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
	p.text("No services started from these reviews. Choose a number to see how to review those settings again.")
	for i, item := range x.EarlierCustom {
		p.title(strconv.Itoa(i+1) + ". " + savedTaskName(item))
		p.workSources(item)
	}
	for {
		p.title("Enter a number or type default for ordinary setup. Enter stops.")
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
		p.title("Which service should manage Docker on " + host + "?")
		p.text("Both choices run Portainer Server here. You'll review installation separately.")
		p.text("1. Server (s). Portainer gets direct Docker access.")
		p.text("2. Combined (c). A local Agent gets Docker access. Register it in Portainer.")
		p.title("Choose 1 or 2. Enter keeps the settings and quits.")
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
		g.p.raw("https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md#reuse-retained-data")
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
	yes, err := g.confirmReturn([]string{
		service + " is already running on " + host + ".",
		"I'll keep its settings, identity, ownership and access rules.",
		"This checks " + server + " over HTTPS without credentials. No services will restart.",
	}, "Resume managing it here?")
	if err != nil || !yes {
		g.p.text("No Server contacted. Nothing changed.")
		return err
	}
	g.diag.text("Rechecking the installation and Portainer status.")
	observed, err := reconnect(g.returnContext())
	if err != nil {
		return g.returnProblem(err)
	}
	g.p.title(host + g.p.sep() + "Portainer " + observed + " answered over HTTPS")
	if role == "agent" {
		g.p.text("In your browser, sign in to " + server + " using your usual administrator address.")
	} else {
		if strings.HasSuffix(login, ":9443") {
			g.p.text("For remote sign-in, verify your restricted forward to 127.0.0.1:9443 first.")
		} else {
			g.p.text("In your browser on an allowed device, sign in with your existing account.")
		}
		g.p.raw(login)
		g.p.text("For first sign-in, use admin and the temporary password you set or the one Stacksmith generated. Change it under My account. Keep the file mounted.")
		g.p.raw(bootstrapGuide + "complete-sign-in")
		if role == "server" {
			g.p.environmentWizard()
		}
	}
	if role == "server" {
		g.p.text("On Home, open the local Docker environment.")
	} else {
		g.p.text("Check Home for the existing environment first. Never add it twice.")
		g.p.text("If registration never started, check the private connection and register the running Agent.")
		g.p.raw(bootstrapGuide + "register-the-agent")
	}
	g.p.verifyDockerHost(host)
	g.p.text("Check sign-in from another device.")
	g.p.text("To check local health")
	g.p.raw(sudoCLI + "doctor")
	return nil
}
