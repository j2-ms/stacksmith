package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestMaintenanceOnlyOffersUnprivilegedStatus(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		g := guide{diag: printer{out: &out, width: width, ascii: true}}
		err := g.returnProblem(control.ErrStatusOnly)
		if !errors.Is(err, applyFailed) || !strings.HasSuffix(out.String(), "\nstacksmith status\n") ||
			strings.Contains(out.String(), "sudo") || strings.Contains(out.String(), "journal") {
			t.Fatal(err, out.String())
		}
	}
}

func TestReinstallNeedsFreshPermissionToContactTheExistingServer(t *testing.T) {
	const name = "admin.mydomain.test"
	for _, role := range []string{"server", "agent", "combined"} {
		for _, width := range []int{20, 44, 80} {
			for _, tc := range []struct {
				input string
				check bool
				err   error
			}{
				{"\n", false, nil}, {"no\n", false, nil}, {"y", false, io.EOF},
				{"q\n", false, quit}, {"yes\n", true, nil}, {"Y\n", true, nil},
			} {
				var out bytes.Buffer
				g := simulatedTask(t, &out, "yes\n", freshAnswer{"[y/N]", "typo\ny\n"}, freshAnswer{"[y/N]", tc.input})
				g.p.width = width
				login := "https://" + name
				if role == "combined" {
					login += ":9443"
				} else if role == "agent" {
					login = ""
				}
				checked := false
				err := g.resumeManagement("cedar", role, name, login, func(context.Context) (string, error) {
					if checked || !strings.Contains(out.String(), name) {
						t.Fatal("contact before review or duplicate check", out.String())
					}
					checked = true
					return "2.33.1", nil
				})
				text := strings.Join(strings.Fields(out.String()), " ")
				if !errors.Is(err, tc.err) || checked != tc.check || !strings.Contains(text, "is already running on cedar.") ||
					!strings.Contains(text, "Resume managing it here? [y/N]") || strings.Contains(text, "apply --plan") ||
					strings.Contains(text, "answered over HTTPS") != tc.check ||
					strings.Contains(text, "No Server contacted") == tc.check ||
					strings.Contains(text, "https://") != (tc.check && role != "agent") ||
					tc.check && login != "" && !strings.Contains(out.String(), "\n"+login+"\n") {
					t.Fatal(role, width, tc, err, out.String())
				}
			}
		}
	}
}

func TestReturnPreservesTheOriginalPlanAndAsksBeforeCheckingAnAgent(t *testing.T) {
	for _, request := range []plan.Request{
		{Action: "init", Target: "server"},
		{Action: "init", Target: "combined"},
		{Action: "join", Target: "admin.mydomain.test"},
	} {
		item := plan.New(time.Now(), request, discovery.Snapshot{Host: "cedar"}, "first review", plan.Impact{})
		if request.Action == "join" {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "yes\n", freshAnswer{"Recheck this plan", "\n"})
			if err := g.resumeSetup(savedItem(item)); err != nil || !strings.Contains(out.String(), request.Target+" over HTTPS") {
				t.Fatal(err, out.String())
			}
		}
		var answers []freshAnswer
		if request.Action == "join" {
			answers = append(answers, freshAnswer{"Recheck this plan", "y\njoin\n"})
		}
		answers = append(answers, freshAnswer{"cedar", "\n"})
		var out bytes.Buffer
		g := simulatedTask(t, &out, "install\n", answers...)
		rechecks := 0
		g.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
			if id != item.ID || build != version || request.Action == "join" && !strings.Contains(out.String(), request.Target) {
				t.Fatal("wrong recheck", id, build, out.String())
			}
			rechecks++
			return item, nil
		}
		wantSummary := 0
		if request.Action == "init" {
			wantSummary = 1
		}
		if err := g.resumeSetup(savedItem(item)); err != nil || rechecks != 1 || strings.Contains(out.String(), "apply --plan") ||
			strings.Count(out.String(), "Settings saved. Installation hasn't started.") != wantSummary {
			t.Fatal(err, rechecks, out.String())
		}
	}
}

func TestChangedSetupCannotClaimAValidPlan(t *testing.T) {
	item := plan.New(time.Now(), plan.Request{Action: "init", Target: "server"}, discovery.Snapshot{Host: "cedar"}, "first review", plan.Impact{})
	var out bytes.Buffer
	g := simulatedTask(t, &out, "yes\n")
	g.recheck = func(context.Context, string, string) (plan.Plan, error) {
		return plan.Plan{}, errors.New("The executable changed.")
	}
	if err := g.resumeSetup(savedItem(item)); !errors.Is(err, applyFailed) || strings.Contains(out.String(), "Settings saved.") ||
		!strings.Contains(out.String(), "sudo stacksmith work") || !strings.Contains(out.String(), "stacksmith setup") {
		t.Fatal(err, out.String())
	}
}
