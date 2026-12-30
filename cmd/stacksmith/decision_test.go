package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestDirectConfirmationScope(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"update cli", true}, {"uninstall cli", true}, {"init server --setup", true},
		{"maintenance disable", true}, {"plan update cli", false}, {"update cli --plan", false},
		{"update cli --json", false}, {"update --host compute --plan", false},
		{"update --fleet", false}, {"apply --plan " + strings.Repeat("a", 64), false},
		{"init server --check", false}, {"work", false}, {"update cli --help", false},
	} {
		o, err := parse(strings.Fields(tc.command))
		if err != nil || o.offerDecision() != tc.want {
			t.Errorf("%q: offer decision %v, error %v", tc.command, o.offerDecision(), err)
		}
	}
}

type disconnectedDisplay struct{}

func (disconnectedDisplay) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestReviewStopsBeforeApproval(t *testing.T) {
	valid := testPlan()
	changed := valid
	changed.Host = "elsewhere"
	expired := plan.New(time.Now().Add(-2*plan.Lifetime), valid.Request, discovery.Snapshot{Host: valid.Host}, nil, valid.Impact)
	unsafe := func(request plan.Request) plan.Plan {
		return plan.New(time.Now(), request, discovery.Snapshot{Host: valid.Host}, nil, valid.Impact)
	}
	for _, tc := range []struct {
		name string
		x    plan.Plan
		out  io.Writer
	}{
		{"expired", expired, io.Discard},
		{"wrong host", changed, io.Discard},
		{"unrecognized operation", unsafe(plan.Request{Action: "future"}), io.Discard},
		{"hidden config", unsafe(plan.Request{Action: "init", Target: "server", Config: "/settings\tfile"}), io.Discard},
		{"hidden catalogue", unsafe(plan.Request{Action: "prepare", Catalogs: []string{"/a\u202eb"}}), io.Discard},
		{"unreadable terminal", valid, io.Discard},
		{"disconnected display", valid, disconnectedDisplay{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGuide(t.Context(), strings.NewReader("y\n"), printer{out: tc.out, width: 44}, printer{out: io.Discard}, options{})
			g.fresh = func() error {
				if tc.name != "unreadable terminal" {
					t.Fatal("asked for a decision on an invalid or undisplayed review")
				}
				return errors.New("no fresh input")
			}
			g.run = func(context.Context, options) (any, int, error) {
				t.Fatal("unexpected dispatch")
				return nil, 1, nil
			}
			if g.directReview(tc.x) != 1 {
				t.Fatal("expected the review to stop")
			}
		})
	}
}

func TestDecisionDoesNotPromiseChangesWhenOnlyVerifying(t *testing.T) {
	for _, r := range []plan.Request{
		{Action: "maintenance", Target: "disable"}, {Action: "prepare", Target: "paperless"},
		{Action: "adopt", Target: "all"}, {Action: "egress", Target: "init"},
	} {
		question, word := decisionPrompt(plan.Plan{Host: "compute", Request: r})
		if !strings.HasPrefix(question, "Check ") || !strings.Contains(question, "compute") || word != "" {
			t.Errorf("%s %s with no changes: %q %q", r.Action, r.Target, question, word)
		}
	}
}

func TestLocalDecisionNamesTheChangeAndRepeatsAfterATypo(t *testing.T) {
	for _, tc := range []struct{ action, target, question, word string }{
		{"update", "cli", "Update Stacksmith to v0.4.0 on compute?", ""},
		{"update", "", "Run routine service updates on compute?", ""},
		{"maintenance", "disable", "Pause scheduled maintenance on compute?", ""},
		{"maintenance", "install", "Install the updater on compute with scheduling off?", ""},
		{"prepare", "paperless", "Prepare files for paperless on compute?", ""},
		{"uninstall", "cli", "Remove the Stacksmith CLI from compute?", "remove"},
		{"update", "server", "Update Portainer Server on compute?", "update"},
		{"maintenance", "update-server", "Update Portainer Server on compute?", "update"},
		{"join", "admin.mydomain.test", "Let admin.mydomain.test manage Docker on compute?", "join"},
		{"join", "", "Let the configured server manage Docker on compute?", "join"},
		{"init", "server", "Install Portainer Server and Traefik on compute?", "install"},
		{"init", "combined", "Install Portainer Server, Agent and Traefik on compute?", "install"},
		{"init", "filter", "Install the Docker socket filter on compute?", "install"},
	} {
		t.Run(tc.action+" "+tc.target, func(t *testing.T) {
			r := plan.Request{Action: tc.action, Target: tc.target}
			if r.Action == "update" && r.Target == "cli" {
				r.Tag = "v0.4.0"
			}
			x := plan.New(time.Now(), r, discovery.Snapshot{Host: "compute"}, nil, plan.Impact{Changes: []string{"Example change"}})
			input, prompt := "yes please\nY\n", tc.question+" [y/N]"
			if tc.word != "" {
				input, prompt = "yes\n"+tc.word+"\n", tc.question+" Type "+tc.word+" to continue."
			}
			var out, diag bytes.Buffer
			g := newGuide(t.Context(), strings.NewReader(input), printer{out: &out, width: 44}, printer{out: &diag, width: 44}, options{})
			attempts, applied := 0, 0
			g.fresh = func() error {
				attempts++
				if strings.Count(strings.Join(strings.Fields(out.String()), " "), prompt) != attempts {
					t.Fatalf("missing question on attempt %d: %s", attempts, out.String())
				}
				return nil
			}
			g.run = func(_ context.Context, o options) (any, int, error) {
				if attempts != 2 || o.id != x.ID || !slices.Equal(o.args, []string{"apply"}) {
					t.Fatalf("unexpected dispatch after %d prompts: %+v", attempts, o)
				}
				applied++
				return control.Receipt{Status: "applied", Action: r.Action, Target: r.Target, Host: x.Host}, 0, nil
			}
			if code := g.directReview(x); code != 0 || applied != 1 || diag.Len() == 0 {
				t.Fatal(code, applied, out.String(), diag.String())
			}
		})
	}
}

func TestExplicitPlanHelpKeepsPreviewScope(t *testing.T) {
	for _, action := range []string{"update cli", "uninstall cli", "init server", "maintenance disable"} {
		var out, diag bytes.Buffer
		args := strings.Fields("plan " + action + " --help")
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 {
			t.Fatal(code, diag.String())
		}
		if strings.Count(out.String(), "\nsudo stacksmith plan "+action) != 2 ||
			strings.Contains(out.String(), "\nsudo stacksmith "+action) ||
			!strings.Contains(out.String(), "and stops.") {
			t.Fatal(out.String())
		}
	}
}

func TestLostReceiptStopsWithoutOfferingAnotherAction(t *testing.T) {
	var diag bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader("c\n"), printer{out: disconnectedDisplay{}, width: 44}, printer{out: &diag, width: 80}, options{})
	g.run = func(context.Context, options) (any, int, error) {
		t.Fatal("a display failure must stop the session")
		return nil, 1, nil
	}
	if err := g.afterChange(control.Receipt{Status: "applied"}, options{}); !errors.Is(err, applyFailed) ||
		!strings.Contains(diag.String(), "operation journal") {
		t.Fatal(err, diag.String())
	}
}

func TestPostChangeCheckUsesTheSelectedAppAndSource(t *testing.T) {
	var out bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader(""), printer{out: &out, width: 44, guided: true}, printer{out: io.Discard}, options{})
	x := control.Receipt{Action: "prepare", Target: "app", Host: "compute", Status: "applied", Catalogs: []string{"/catalogue one"}}
	g.run = func(_ context.Context, _ options) (any, int, error) {
		t.Fatal("receipt must not run another command")
		return nil, 1, nil
	}
	if err := g.afterChange(x, options{}); err != nil || !strings.Contains(out.String(), "\nsudo stacksmith verify app --catalog '/catalogue one'\n") {
		t.Fatal(err, out.String())
	}
}

func TestHelpNeverRunsTheExample(t *testing.T) {
	for _, args := range [][]string{{"--help", "--verbose"}, {"update", "cli", "--help"}, {"inspect", "--help", "--verbose"}, {"setup", "--help"}} {
		var out, diag bytes.Buffer
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 ||
			!strings.Contains(out.String(), "stacksmith ") || strings.Contains(out.String(), "> ") {
			t.Fatal(code, args, out.String(), diag.String())
		}
	}
}

func TestTaskNamesIdentifyEffectsAndKeepOldServiceHistoryDistinct(t *testing.T) {
	for _, tc := range []struct{ action, target, want string }{
		{"init", "server", "setup for Portainer Server and Traefik"},
		{"init", "combined", "setup for Portainer Server, Agent and Traefik"},
		{"adopt", "all", "baselines for all recognized components"},
		{"adopt", "maintenance", "maintenance baseline"},
		{"upgrade", "", "service upgrade"},
		{"update", "", "routine service update"},
		{"update", "cli", "Stacksmith update"},
		{"uninstall", "cli", "Stacksmith removal"},
		{"prepare", "notes", "file preparation for notes"},
	} {
		if got := taskName(tc.action, tc.target); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.action, tc.target, got, tc.want)
		}
	}
}
