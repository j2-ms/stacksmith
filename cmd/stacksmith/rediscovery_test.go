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

func TestEarlierCustomSetupCanOpenTheOriginalCommandOrLeaveIt(t *testing.T) {
	const source = "/private/combined.yml"
	item := control.WorkItem{Host: "cedar", ID: strings.Repeat("d", 64), Action: "init", Target: "combined", Status: "expired",
		Config: source, Marker: "absent", Journal: "absent"}
	for _, answer := range []string{"\n", "default\n", "1\n"} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "1\n", freshAnswer{source, answer})
		calls := 0
		g.run = func(_ context.Context, o options) (any, int, error) {
			calls++
			if len(o.args) != 2 || o.args[0] != "work" || o.args[1] != item.ID {
				t.Fatal(o)
			}
			return savedList(item), 0, nil
		}
		useDefault, err := g.earlierSettings(control.SetupState{Host: item.Host, EarlierCustom: []control.WorkItem{item}})
		opened := answer == "1\n"
		if err != nil || useDefault != (answer == "default\n") || (calls == 1) != opened || calls > 1 ||
			strings.Contains(out.String(), "sudo stacksmith init combined --config "+source+" --plan") != opened ||
			strings.Contains(out.String(), "apply --plan") {
			t.Fatal(answer, calls, err, out.String())
		}
	}
}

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
				input   string
				check   bool
				err     error
				verbose bool
			}{
				{"\n", false, nil, false}, {"no\n", false, nil, false}, {"y", false, io.EOF, false},
				{"q\n", false, quit, false}, {"yes\n", true, nil, false}, {"Y\n", true, nil, false},
				{"\n", false, nil, true}, {"yes\n", true, nil, true},
			} {
				var out bytes.Buffer
				g := simulatedTask(t, &out, "yes\n", freshAnswer{"[y/N]", "typo\ny\n"}, freshAnswer{"[y/N]", tc.input})
				g.p.width = width
				g.defaults.verbose = tc.verbose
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
					!strings.Contains(text, "Check "+name+"? [y/N]") || !strings.Contains(text, "once over HTTPS without credentials") ||
					strings.Contains(text, "apply --plan") || strings.Contains(text, "stacksmith doctor") ||
					strings.Contains(text, "answered over HTTPS") != tc.check ||
					strings.Contains(text, "No Server contacted") == tc.check ||
					strings.Contains(text, "https://"+name) != (tc.check && role != "agent") ||
					strings.Contains(text, bootstrapGuide+"complete-sign-in") != (tc.check && role != "agent") ||
					strings.Contains(text, "Use admin and the temporary password.") != (tc.check && role != "agent") ||
					strings.Contains(text, "your existing account") != (tc.check && role != "agent") ||
					strings.Contains(text, "On Home, open local.") != (tc.check && role == "server") ||
					strings.Contains(text, bootstrapGuide+"register-the-agent") != (tc.check && role != "server") ||
					strings.Contains(text, "Never add it twice.") != (tc.check && role != "server") ||
					strings.Contains(text, "portainer_agent:9001") != (tc.check && role == "combined") ||
					strings.Contains(text, "private route to the Agent") != (tc.check && role == "agent") ||
					strings.Contains(text, "Hostname must be cedar.") != tc.check ||
					tc.check && login != "" && !strings.Contains(out.String(), "\n"+login+"\n") {
					t.Fatal(role, width, tc, err, out.String())
				}
				firstLogin := tc.check && role != "agent"
				if strings.Contains(text, "/etc/stacksmith/core/admin-password") != (firstLogin && tc.verbose) ||
					strings.Contains(text, "Environment Wizard?") != (tc.check && role == "server" && tc.verbose) ||
					firstLogin && (strings.Index(text, "First sign-in?") < 0 || strings.Index(text, "My account") > strings.Index(text, "On Home, open")) ||
					firstLogin && strings.Index(text, "Environment Wizard?") > strings.Index(text, "My account") ||
					tc.check && !strings.HasSuffix(text, "stop before deploying.") {
					t.Fatal(role, width, tc, out.String())
				}
				if tc.check && width >= 44 && !tc.verbose {
					_, result, ok := strings.Cut(out.String(), "cedar: Portainer")
					if !ok {
						t.Fatal("missing result", out.String())
					}
					checkReceiptRows(t, "cedar: Portainer"+result, width)
				}
			}
		}
	}
}

func TestReturnSeparatesJoinedFindings(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	g := guide{p: p, diag: p}
	err := g.returnProblem(errors.Join(errors.New("Settings disagree."), control.ErrSetupHistory))
	if !errors.Is(err, applyFailed) || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Settings disagree. Cannot confirm earlier work.") ||
		!strings.Contains(out.String(), "sudo stacksmith work") {
		t.Fatal(err, out.String())
	}
}

func TestDeferralUsesTheShortestApplicableReturn(t *testing.T) {
	for _, tc := range []struct {
		request plan.Request
		local   bool
		want    string
	}{
		{plan.Request{Action: "init", Target: "server"}, true, "setup"},
		{plan.Request{Action: "init", Target: "combined"}, true, "setup"},
		{plan.Request{Action: "join", Target: "hub.orchard.test"}, true, "setup"},
		{plan.Request{Action: "init", Target: "server", Config: "/private/setup.yml"}, true, "resume"},
		{plan.Request{Action: "join", Target: "hub.orchard.test", Config: "/private/setup.yml"}, true, "resume"},
		{plan.Request{Action: "init", Target: "filter"}, true, "resume"},
		{plan.Request{Action: "update", Target: "cli"}, true, "resume"},
		{plan.Request{Action: "init", Target: "server"}, false, "resume"},
	} {
		var out bytes.Buffer
		g := guide{local: tc.local, p: printer{out: &out, width: 44, ascii: true}}
		g.continueLater(tc.request)
		if !strings.HasSuffix("\n"+out.String(), "\nstacksmith "+tc.want+"\n") {
			t.Fatal(tc, out.String())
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
			g := simulatedTask(t, &out, "yes\n", freshAnswer{"Recheck on", "\n"})
			if err := g.resumeSetup(savedItem(item)); err != nil || !strings.Contains(out.String(), request.Target+" over HTTPS") {
				t.Fatal(err, out.String())
			}
		}
		var answers []freshAnswer
		if request.Action == "join" {
			answers = append(answers, freshAnswer{"Recheck on", "y\njoin\n"})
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
			strings.Contains(out.String(), "Settings saved.") ||
			strings.Count(out.String(), "Installation hasn't started.") != wantSummary {
			t.Fatal(err, rechecks, out.String())
		}
		got := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(got, "setup saved on cedar: "+item.Created.UTC().Format("2 Jan 2006 15:04:05 UTC")) ||
			strings.Contains(got, "Type back for the list") ||
			request.Target == "combined" && !strings.Contains(got, "Combined setup saved") ||
			request.Target == "server" && !strings.Contains(got, "Server setup saved") {
			t.Fatal(got)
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

func TestStaleAgentReviewOffersOnlyAnExplicitNewPreview(t *testing.T) {
	const server = "admin.mydomain.test"
	for _, tc := range []struct {
		name, config string
		changed      bool
		err          error
	}{
		{"default", "", false, plan.ErrChanged},
		{"custom forwarding", "/private/agent settings.yml", false, plan.ErrChanged},
		{"different review", "", true, plan.ErrChanged},
		{"already consumed", "/private/agent settings.yml", false, errors.New("plan already consumed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := plan.Request{Action: "join", Target: server, Config: tc.config}
			impact := plan.Impact{}
			if tc.config != "" {
				impact.Changes = []string{"Forward Tailscale TCP 9001."}
			}
			x := plan.New(time.Now(), req, discovery.Snapshot{Host: "cedar"}, "previous review", impact)
			item := savedItem(x)
			item.Config, item.Source = tc.config, req
			var out bytes.Buffer
			g := simulatedTask(t, &out, "yes\n", freshAnswer{"Recheck on cedar?", "y\njoin\ny\n"})
			reads, checks := 0, 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				reads++
				if tc.config == "" || reads != 1 || len(o.args) != 2 || o.args[0] != "work" || o.args[1] != item.ID {
					t.Fatal("unexpected dispatch", o)
				}
				return savedList(item), 0, nil
			}
			g.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
				checks++
				if id != item.ID || build != version || !strings.Contains(out.String(), server+" over HTTPS") {
					t.Fatal("recheck without the original destination", id, out.String())
				}
				if tc.changed {
					return withChangedInputs(x), tc.err
				}
				return x, tc.err
			}
			if err := g.resumeSetup(item); !errors.Is(err, applyFailed) || checks != 1 || (reads == 1) != (tc.config != "") {
				t.Fatal(err, checks, reads, out.String())
			}
			got := out.String()
			if strings.Contains(got, "stacksmith setup") || strings.Contains(got, "apply --plan") {
				t.Fatal(got)
			}
			if tc.changed || !errors.Is(tc.err, plan.ErrChanged) {
				if strings.Contains(got, "stacksmith join") || !strings.Contains(got, "sudo stacksmith work "+item.ID) {
					t.Fatal(got)
				}
				return
			}
			want := "sudo stacksmith join " + server
			if tc.config != "" {
				want += " --config '" + tc.config + "'"
			}
			if !strings.Contains(got, "\n"+want+" --plan\n") || !strings.Contains(got, "save a new Agent review") {
				t.Fatal(got)
			}
		})
	}
}
