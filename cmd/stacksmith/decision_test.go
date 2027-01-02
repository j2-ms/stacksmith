package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestPrivatePasswordRefusalEndsWithOneSafeNextStep(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			for _, test := range []struct {
				err  error
				want string
				code int
			}{
				{errHiddenUnavailable, "private Linux terminal", 1},
				{errTerminalRestore, "Reconnect before typing again", 1},
				{errors.New("private-answer"), "", 1},
				{io.EOF, "", 1}, {context.Canceled, "", 1}, {nil, "", 0}, {back, "", 0}, {quit, "", 0},
			} {
				var b bytes.Buffer
				p := printer{out: &b, width: width, ascii: true}
				g := guide{p: p, diag: p, local: true, defaults: options{verbose: verbose}}
				code := directExit(g.stopBeforePassword(plan.Request{Action: "init", Target: "server"}, test.err), p)
				got := strings.Join(strings.Fields(b.String()), " ")
				if code != test.code || !strings.Contains(got, test.want) || strings.Contains(got, "private-answer") ||
					strings.Contains(got, "review was interrupted") || strings.Contains(got, "Settings saved") ||
					strings.Count(got, "Installation has not started. The review is saved.") != 1 ||
					!strings.HasSuffix(b.String(), "\nstacksmith setup\n") {
					t.Fatal(test.err, code, b.String())
				}
			}
		}
	}
}

func TestDeferredInstallationKeepsTheReviewWithoutClaimingASettingsWrite(t *testing.T) {
	for _, request := range []plan.Request{
		{Action: "init", Target: "server"},
		{Action: "init", Target: "combined", Config: "/trusted/combined settings.yml"},
		{Action: "join", Target: "admin.mydomain.test"},
		{Action: "join", Target: "admin.mydomain.test", Config: "/trusted/agent settings.yml"},
	} {
		x := plan.New(time.Now(), request, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "yes\n", freshAnswer{"Type details", "details\n"}, freshAnswer{"Single-use plan ID", "\n"})
			g.local, g.defaults.verbose = true, verbose
			g.p.width = 44
			if g.directReview(x) != 0 {
				t.Fatal(request, out.String())
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			cmd := "stacksmith setup"
			if request.Config != "" {
				cmd = "stacksmith resume"
			}
			if strings.Count(text, "Enter keeps the review for later.") != 2 ||
				strings.Count(text, "Kept the review on cedar. No services started.") != 1 ||
				strings.Contains(text, "Settings saved") || strings.Contains(text, "apply --plan") ||
				!strings.HasSuffix(out.String(), "\n"+cmd+"\n") {
				t.Fatal(request, out.String())
			}
		}
	}
}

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
	expired := legacyReview(plan.New(time.Now().Add(-2*plan.Lifetime), valid.Request, discovery.Snapshot{Host: valid.Host}, nil, valid.Impact))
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
	// A missing changes list alone cannot turn a migration into a check.
	x := plan.Plan{Request: plan.Request{Action: "upgrade"}, Impact: plan.Impact{BackupRequired: true}}
	if question, word := decisionPrompt(x); !strings.Contains(question, "Portainer Server") || word != "upgrade" {
		t.Fatal(question, word)
	}
}

func TestInstalledFilterReviewAsksAboutServiceStartup(t *testing.T) {
	x := plan.Plan{Host: "cedar", Request: plan.Request{Action: "init", Target: "filter"}}
	if question, word := decisionPrompt(x); question != "Test the existing Docker filter on cedar?" || word != "" {
		t.Fatal(question, word)
	}
}

func TestResumedStableReviewStillAsksAndKeepsEvidenceOnRequest(t *testing.T) {
	c, x := stableReviewFixture(t)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out, diag bytes.Buffer
			g := newGuide(t.Context(), strings.NewReader("\n"), printer{out: &out, width: width, ascii: true}, printer{out: &diag, width: width}, options{verbose: verbose})
			var review string
			g.fresh = func() error { review = out.String(); return nil }
			if g.directReview(x) != 0 || diag.Len() != 0 || !strings.Contains(out.String(), "\nstacksmith resume\n") {
				t.Fatal(out.String(), diag.String())
			}
			plain := strings.Join(strings.Fields(review), " ")
			for _, want := range []string{"cedar", c.Current, c.Tag, "sudo stacksmith-recover", "previous CLI", "Services stay up.",
				"Press Enter to decide later.", "Update Stacksmith to v1.2.4 on cedar? [y/N]"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("missing %q at %d columns: %s", want, width, review)
				}
			}
			for _, evidence := range []string{c.Before, c.After, c.Previous(), x.ID, "sudo stacksmith-recover export", "SHA-256"} {
				if strings.Contains(review, evidence) {
					t.Fatalf("unexpected evidence at %d columns, verbose=%v: %s", width, verbose, review)
				}
			}
			if strings.Contains(review, c.Commit) != verbose ||
				!strings.Contains(review, "\nsudo stacksmith-recover\n") ||
				strings.Contains(plain, "Signed release verified") != verbose || !strings.Contains(plain, "Type details") ||
				strings.Contains(plain, "apply --plan") || strings.ContainsAny(review, "\x1b·") {
				t.Fatal(review)
			}
			if !verbose && width >= 44 && rowsUsed(review, width) > 24 {
				t.Fatalf("decision takes %d rows at %d columns: %s", rowsUsed(review, width), width, review)
			}
		}
	}
}

func legacyReview(p plan.Plan) plan.Plan {
	p.SchemaVersion, p.Expires, p.ID = 1, p.Created.Add(plan.Lifetime), ""
	p.ID = plan.Digest(p)
	return p
}

func TestDetailsKeepOnePlanAndRequireFreshInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hash := strings.Repeat("a", 64)
		x := plan.New(time.Now().Add(-time.Minute), plan.Request{Action: "uninstall", Target: "cli"},
			discovery.Snapshot{Host: "cedar"}, nil, cliupdate.Removal{Digest: hash}.Impact())
		var out bytes.Buffer
		g := simulatedTask(t, &out, "remove\n",
			freshAnswer{"Type details for the full review.", "details\nremove\n"},
			freshAnswer{"Single-use plan ID", "typo\nremove\n"},
			freshAnswer{"Type remove to continue.", "details\nremove\n"},
			freshAnswer{"Single-use plan ID", "remove\n"})
		fresh, prompts, calls := g.fresh, 0, 0
		g.fresh = func() error {
			if prompts == 0 && (strings.Contains(out.String(), hash) || strings.Contains(out.String(), x.ID) ||
				!strings.Contains(out.String(), cliupdate.InstalledPath) || strings.Contains(out.String(), "to decide as of")) {
				t.Fatal(out.String())
			}
			prompts++
			time.Sleep(12 * time.Hour)
			return fresh()
		}
		g.run = func(_ context.Context, o options) (any, int, error) {
			calls++
			if prompts != 4 || !slices.Equal(o.args, []string{"apply"}) || o.id != x.ID {
				t.Fatal(prompts, o)
			}
			return appliedReceipt(x), 0, nil
		}
		if g.directReview(x) != 0 || calls != 1 || strings.Count(out.String(), "\n"+x.ID+"\n") != 2 ||
			strings.Count(out.String(), hash) != 2 || strings.Count(out.String(), "Type remove to continue.") != 4 ||
			strings.Contains(out.String(), "Expires") || strings.Contains(out.String(), "to decide as of") ||
			!strings.Contains(out.String(), "cedar: Removed the CLI only.") {
			t.Fatal(out.String())
		}
	})
}

func TestExpiredReviewCannotBeRenewedWithDetails(t *testing.T) {
	for _, answer := range []string{"details", "y", "typo"} {
		t.Run(answer, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				x := legacyReview(testPlan())
				var out bytes.Buffer
				g := simulatedTask(t, &out, "", freshAnswer{x.ID, "details\n"}, freshAnswer{x.ID, answer + "\n"})
				fresh, prompts := g.fresh, 0
				g.fresh = func() error {
					prompts++
					if prompts == 2 {
						time.Sleep(plan.Lifetime)
					}
					return fresh()
				}
				if g.directReview(x) != 1 || !strings.Contains(out.String(), "expired") || prompts != 2 {
					t.Fatal(out.String())
				}
			})
		})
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
		{"init", "server", "Install Portainer and Traefik on compute now?", ""},
		{"init", "combined", "Install Portainer, Agent and Traefik on compute now?", ""},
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
		if strings.Count(out.String(), "\nsudo stacksmith plan "+action) != 1 ||
			strings.Contains(out.String(), "\nsudo stacksmith "+action) ||
			strings.Contains(out.String(), "\nstacksmith "+action) ||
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

func TestExplicitRoutineUpdateHasNoSecondDecision(t *testing.T) {
	c, x := stableReviewFixture(t)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out, diag bytes.Buffer
			o := options{args: []string{"update", "cli"}, verbose: verbose, interactive: true}
			g := newGuide(t.Context(), strings.NewReader(""), printer{out: &out, width: width, ascii: true}, printer{out: &diag, width: width}, o)
			g.local, g.direct, g.binding = true, true, plan.Digest(c)
			checked, applied := 0, 0
			g.fresh = func() error {
				checked++
				if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Services stay up.") {
					t.Fatal(out.String())
				}
				return nil
			}
			g.run = func(_ context.Context, got options) (any, int, error) {
				applied++
				if checked != 1 || !got.requestedUpdate || got.id != x.ID || !slices.Equal(got.args, []string{"apply"}) || got.verbose != verbose {
					t.Fatal(checked, got)
				}
				return control.Receipt{Host: x.Host, ID: x.ID, Action: "update", Target: "cli", Tag: c.Tag, Status: "applied"}, 0, nil
			}
			if err := g.installRequested(o, x); err != nil || applied != 1 || diag.Len() != 0 {
				t.Fatal(err, applied, diag.String())
			}
			plain := strings.Join(strings.Fields(out.String()), " ")
			want := "Updating Stacksmith from v1.2.3 to v1.2.4. Services stay up. Stacksmith v1.2.4 installed."
			if !strings.HasPrefix(plain, want) || !verbose && plain != want || strings.Contains(plain, "sudo stacksmith-recover") != verbose {
				t.Fatal(out.String())
			}
			for _, noise := range []string{"> ", "plan", "approval", "export", "SHA-256", c.Commit, c.Before, x.ID, "--version", "stacksmith -v", "?"} {
				if strings.Contains(plain, noise) {
					t.Fatal(noise, plain)
				}
			}
		}
	}
}

func TestRoutineUpdateCannotCrossScopeOrTerminalBoundaries(t *testing.T) {
	c, x := stableReviewFixture(t)
	for _, name := range []string{"saved", "missing selection", "preview", "pinned", "candidate", "remote", "fleet", "json", "not interactive", "different host", "wrong request", "cancelled", "terminal", "display"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			x := x
			o := options{args: []string{"update", "cli"}, interactive: true}
			g := newGuide(ctx, strings.NewReader("yes\n"), printer{out: io.Discard}, printer{out: io.Discard}, o)
			g.local, g.direct, g.binding = true, true, plan.Digest(c)
			g.fresh = func() error { return nil }
			switch name {
			case "saved":
				g.direct = false
			case "missing selection":
				g.binding = ""
			case "preview":
				o.preview = true
			case "pinned":
				o.tag, o.commit = c.Tag, c.Commit
			case "candidate":
				o.candidate = true
			case "remote":
				o.host = "elm"
			case "fleet":
				o.all = true
			case "json":
				o.asJSON = true
			case "not interactive":
				o.interactive = false
			case "different host":
				x.Host = "other"
			case "wrong request":
				x.Request.PublishedStable = false
				x = x.After("")
			case "cancelled":
				cancel()
			case "terminal":
				g.fresh = func() error { return io.EOF }
			case "display":
				g.p.out = disconnectedDisplay{}
			}
			g.run = func(context.Context, options) (any, int, error) { t.Fatal("unexpected dispatch"); return nil, 1, nil }
			if !errors.Is(g.installRequested(o, x), applyFailed) {
				t.Fatal("expected refusal")
			}
		})
	}
}
