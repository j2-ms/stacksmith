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

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func savedItem(x plan.Plan) control.WorkItem {
	return control.WorkItem{
		ID: x.ID, Host: x.Host, Action: x.Request.Action, Target: x.Request.Target, Created: x.Created, Expires: x.Expires,
		Tag: x.Request.Tag, Candidate: x.Request.Candidate, PublishedStable: x.Request.PublishedStable,
		Status: "unused", Marker: "absent", Journal: "absent", Impact: &x.Impact,
	}
}

func savedList(items ...control.WorkItem) control.WorkReport {
	return control.WorkReport{SchemaVersion: 1, Host: items[0].Host, State: "present", Items: items}
}

func withChangedInputs(x plan.Plan) plan.Plan {
	return plan.New(x.Created, x.Request, discovery.Snapshot{Host: x.Host}, "changed inputs", x.Impact)
}

func TestSetupWithSeveralSavedRolesAlwaysNumbersItsChoices(t *testing.T) {
	var choices []control.WorkItem
	for _, role := range []string{"server", "combined"} {
		choices = append(choices, savedItem(plan.New(time.Now(), plan.Request{Action: "init", Target: role},
			discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})))
	}
	for _, guided := range []bool{false, true} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "2\n", freshAnswer{"Recheck on cedar?", "\n"})
		g.direct, g.p.guided = !guided, guided
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"work", choices[1].ID}) {
				t.Fatal(o.args)
			}
			return savedList(choices[1]), 0, nil
		}
		if err := g.chooseWork(savedList(choices...)); err != nil {
			t.Fatal(err)
		}
		before, _, ok := strings.Cut(out.String(), "Enter a record number")
		if !ok || !strings.Contains(before, "\n1. ") || !strings.Contains(before, "\n2. ") ||
			!strings.Contains(before, "Server setup (Portainer gets direct Docker access)") ||
			!strings.Contains(before, "Combined setup (a local Agent gets Docker access)") ||
			strings.Contains(before, "read only") || strings.Contains(before, "sudo ") || g.p.guided != guided {
			t.Fatal(out.String())
		}
	}
}

func TestResumeRechecksCurrentServicesWithoutConsumingPreview(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil,
		plan.Impact{}.WithResult("Traefik 3.5.1"))
	saved := savedItem(x)
	saved.Impact = &plan.Impact{} // Disk evidence alone cannot finish the check.
	var out bytes.Buffer
	g := simulatedTask(t, &out, "1\ny\n", freshAnswer{"Recheck on cedar?", "yes\ny\n"})
	g.run = func(_ context.Context, o options) (any, int, error) {
		if !slices.Equal(o.args, []string{"work", x.ID}) {
			t.Fatal("unexpected change", o)
		}
		return savedList(saved), 0, nil
	}
	rechecked := false
	g.recheck = func(_ context.Context, id, _ string) (plan.Plan, error) {
		if rechecked || id != x.ID {
			t.Fatal("unexpected recheck", id)
		}
		rechecked = true
		return x, nil
	}
	if err := g.chooseWork(savedList(saved)); err != nil || !rechecked ||
		!strings.Contains(out.String(), "All managed services are up to date.") ||
		strings.Contains(out.String(), "review is still available") || strings.Contains(out.String(), "Type details for the full review") {
		t.Fatal(err, out.String())
	}
}

func TestDeferredRemovalCanBeResumedByNumber(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: "compute"}, nil,
		plan.Impact{Changes: []string{"Remove only the local executable"}, Preserves: []string{"All services"}})
	var out bytes.Buffer
	// A queued "remove" at the original review, at the record and after a
	// generic "yes" must never substitute for the final deliberate answer.
	g := simulatedTask(t, &out, "y\nremove\n", freshAnswer{x.ID, "\n"})
	g.direct = true
	var calls []string
	g.run = func(_ context.Context, o options) (any, int, error) {
		call := strings.Join(o.args, " ")
		calls = append(calls, call)
		if o.host != "" || o.all || len(o.reconciled) > 0 {
			t.Fatal("unexpected scope", o)
		}
		switch call {
		case "uninstall cli":
			return x, 0, nil
		case "work":
			item := savedItem(x)
			item.Impact = nil
			return savedList(item), 0, nil
		case "work " + x.ID:
			return savedList(savedItem(x)), 0, nil
		case "apply":
			if o.id != x.ID {
				t.Fatal("wrong approval", o)
			}
			return appliedReceipt(x), 0, nil
		}
		t.Fatal(o)
		return nil, 1, nil
	}
	g.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
		if id != x.ID || build != version {
			t.Fatal(id, build)
		}
		calls = append(calls, "recheck")
		return x, nil
	}
	want := []string{"uninstall cli", "work", "work " + x.ID, "recheck", "apply"}
	if err := g.perform(options{args: []string{"uninstall", "cli"}}); err != nil || !slices.Equal(calls, want[:1]) {
		t.Fatal(err, calls, out.String())
	}
	var resumed bytes.Buffer
	resume := simulatedTask(t, &resumed, "1\ny\nremove\n",
		freshAnswer{"Type remove", "yes\nremove\n"},
		freshAnswer{"Type remove", "remove\n"})
	resume.run, resume.recheck = g.run, g.recheck
	if code := startGuideTask(t, resume, "resume", false); code != 0 || !slices.Equal(calls, want) {
		t.Fatal(code, calls, resumed.String())
	}
	if strings.Count(resumed.String(), "Remove only the local executable") != 1 {
		t.Fatal("expected one impact review", resumed.String())
	}
	out.Write(resumed.Bytes())
	if strings.Contains(out.String(), "apply --plan") || strings.Contains(out.String(), "Recheck on") || strings.Contains(out.String(), "Are external callers") {
		t.Fatal(out.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, part := range []string{"Review Stacksmith removal", "Saved the review on", "No change started.",
		"stacksmith resume", "Saved work", "Review Stacksmith removal", "Remove only the local executable", "Type remove", "Removed the CLI only"} {
		var found bool
		_, text, found = strings.Cut(text, part)
		if !found {
			t.Fatalf("missing or out of order %q: %s", part, out.String())
		}
	}
}

func TestConcurrentResumeSessionsKeepTheirRowsAndRejectConsumedWork(t *testing.T) {
	x := testPlan()
	selected, alternate := savedItem(x), savedItem(withChangedInputs(x))
	// Both operators see an unused record, in different positions. The
	// second finishes it as the first begins a read-only recheck.
	var first, second bytes.Buffer
	a := simulatedTask(t, &first, "2\n")
	b := simulatedTask(t, &second, "1\nyes\n", freshAnswer{x.ID, "yes\n"})
	reads, checks, applies := 0, 0, 0
	a.run = func(_ context.Context, o options) (any, int, error) {
		if slices.Equal(o.args, []string{"work", x.ID}) && o.id == "" {
			reads++
			return savedList(selected), 0, nil
		}
		if slices.Equal(o.args, []string{"apply"}) && o.id == x.ID && applies == 0 && checks == 2 {
			applies++
			return appliedReceipt(x), 0, nil
		}
		t.Fatal("unexpected lookup or apply", o)
		return nil, 1, nil
	}
	b.run = a.run
	a.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
		if id != x.ID || build != version {
			t.Fatal(id, build)
		}
		checks++
		if checks == 1 {
			if err := b.chooseWork(savedList(selected, alternate)); err != nil {
				t.Fatal(err, second.String())
			}
		}
		if applies > 0 {
			return plan.Plan{}, errors.New("Plan already consumed. Do not replay.")
		}
		return x, nil
	}
	b.recheck = a.recheck
	if err := a.chooseWork(savedList(alternate, selected)); !errors.Is(err, applyFailed) || reads != 2 || checks != 2 || applies != 1 ||
		!strings.Contains(first.String(), "already consumed") || strings.Contains(first.String(), "Single-use plan ID") ||
		!strings.Contains(second.String(), "Saved and verified maintenance baseline") {
		t.Fatal(err, reads, checks, applies, first.String(), second.String())
	}
}

func TestSavedWorkEvidenceAloneCannotReachAReview(t *testing.T) {
	x := testPlan()
	for _, tc := range []struct{ name, status, hint string }{
		{"expired", "expired", "expired"},
		{"expired while open", "unused", "expired"},
		{"completed", "applied", "final receipt"},
		{"failed", "failed", "journal"},
		{"missing receipt", "uncertain", "Preserve the receipt and journal"},
		{"unavailable", "unused", "journal"},
		{"wrong ID", "unused", "Cannot confirm"},
		{"wrong host", "unused", "Cannot confirm"},
		{"changed target", "unused", "journal"},
		{"changed version", "unused", "journal"},
		{"changed channel", "unused", "journal"},
		{"consumed", "unused", "journal"},
		{"missing impact", "unused", "journal"},
		{"rollout", "unused", "coordinator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := savedItem(x)
			if tc.name == "rollout" {
				item.Action, item.Target = "maintenance", "agent-v2.1.0"
			}
			detail := savedList(item)
			current := &detail.Items[0]
			current.Status = tc.status
			switch tc.name {
			case "expired while open":
				current.Expires = time.Now().Add(-time.Minute)
			case "missing receipt":
				current.Marker, current.Journal = "present", "started"
				current.Explanation = "Consumed marker without a final receipt."
			case "wrong ID":
				current.ID = strings.Repeat("a", 64)
			case "wrong host":
				detail.Host = "other"
			case "changed target":
				current.Target = "other"
			case "changed version":
				current.Tag = "v9.8.7"
			case "changed channel":
				current.Candidate = true
			case "consumed":
				current.Marker = "present"
			case "unavailable":
				detail.Unavailable = []string{"Journal unavailable"}
			case "missing impact":
				current.Impact = nil
			}
			var out bytes.Buffer
			g := simulatedTask(t, &out, "1\ny\n")
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", x.ID}) || o.id != "" {
					t.Fatal(o)
				}
				return detail, 0, nil
			}
			var expected error
			if tc.name == "wrong ID" || tc.name == "wrong host" {
				expected = applyFailed
			}
			if err := g.chooseWork(savedList(item)); !errors.Is(err, expected) || !strings.Contains(out.String(), tc.hint) ||
				strings.Contains(out.String(), "Recheck on") || strings.Count(out.String(), "> ") != 1 {
				t.Fatal(err, out.String())
			}
		})
	}
}

func TestSavedWorkRechecksBeforeTakingFreshInput(t *testing.T) {
	x := testPlan()
	for _, name := range []string{"changed inputs", "different plan", "altered payload", "lost session", "declined"} {
		t.Run(name, func(t *testing.T) {
			var answer []freshAnswer
			expected := applyFailed
			switch name {
			case "lost session":
				answer = []freshAnswer{{"[y/N]", "yes"}}
				expected = io.EOF
			case "declined":
				answer = []freshAnswer{{"[y/N]", "\n"}}
				expected = nil
			}
			var out bytes.Buffer
			g := simulatedTask(t, &out, "1\nyes\n", answer...)
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", x.ID}) || o.id != "" {
					t.Fatal(o)
				}
				return savedList(savedItem(x)), 0, nil
			}
			rechecks := 0
			g.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
				rechecks++
				if id != x.ID || build != version {
					t.Fatal(id, build)
				}
				switch name {
				case "changed inputs":
					return plan.Plan{}, errors.New("Host inputs changed. Review a fresh plan.")
				case "different plan":
					return withChangedInputs(x), nil
				case "altered payload":
					changed := x
					changed.Impact.Recovery = "Altered"
					return changed, nil
				}
				return x, nil
			}
			if err := g.chooseWork(savedList(savedItem(x))); !errors.Is(err, expected) || rechecks != 1 ||
				strings.Contains(out.String(), "Recheck on") ||
				strings.Contains(out.String(), "Single-use plan ID") != (len(answer) > 0) ||
				strings.Contains(out.String(), "match the saved plan") ||
				strings.Contains(out.String(), "Saved the review") != (len(answer) > 0) {
				t.Fatal(err, rechecks, out.String())
			}
		})
	}
}

func TestResumeRequiresFreshPermissionBeforeRecheck(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil, testPlan().Impact)
	for _, tc := range []struct {
		name    string
		answers []freshAnswer
		want    error
	}{
		{"Enter", []freshAnswer{{"Recheck on", "\n"}}, nil},
		{"no", []freshAnswer{{"Recheck on", "NO\n"}}, nil},
		{"invalid", []freshAnswer{{"Recheck on", "c\ny\n"}, {"Recheck on", "n\n"}}, nil},
		{"details", []freshAnswer{{"Recheck on", "DETAILS\ny\n"}, {"Original plan", "\n"}}, nil},
		{"disconnect after details", []freshAnswer{{"Recheck on", "details\ny\n"}, {"Original plan", "yes"}}, io.EOF},
		{"lost terminal", []freshAnswer{{"Recheck on", "y"}}, io.EOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "1\ny\ny\n", tc.answers...)
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", x.ID}) {
					t.Fatal(o)
				}
				return savedList(savedItem(x)), 0, nil
			}
			if err := g.chooseWork(savedList(savedItem(x))); !errors.Is(err, tc.want) {
				t.Fatal(err, out.String())
			}
			text := out.String()
			details := strings.Contains(tc.name, "details")
			if strings.Contains(text, "Original plan") != details || strings.Contains(text, x.Impact.Recovery) != details ||
				strings.Contains(text, "0001-01-01") ||
				strings.Count(text, "Type details for the saved review.") != 1 ||
				strings.Count(text, "Enter or n stops here.") != 1+strings.Count(text, "Original plan") ||
				strings.Count(text, "Recheck on") != len(tc.answers) ||
				strings.Contains(text, "Single-use plan ID") || strings.Count(text, "> ") != 1+len(tc.answers) {
				t.Fatal(text)
			}
		})
	}
}

func TestResumeRechecksLocalTasksAndAsksBeforeAdditionalAccess(t *testing.T) {
	for _, tc := range []struct{ action, target, extra string }{
		{"adopt", "maintenance", ""},
		{"init", "filter", ""},
		{"init", "server", "DNS"},
		{"init", "combined", "DNS"},
		{"join", "hub.orchard.test", "hub.orchard.test over HTTPS without credentials"},
		{"prepare", "demo", "selected catalogue"},
		{"upgrade", "", "Portainer over HTTPS and the image registry. If the Server needs replacing"},
		{"update", "", ""},
		{"update", "cli", "download the release and signatures from GitHub"},
		{"update", "server", "Portainer over HTTPS"},
		{"maintenance", "install", ""},
		{"maintenance", "enable", ""},
		{"maintenance", "disable", ""},
		{"maintenance", "update", ""},
		{"maintenance", "update-server", "Portainer over HTTPS"},
		{"backup", "portainer", "Portainer over HTTPS"},
		{"backup", "ledger", ""},
		{"restore", "ledger", ""},
		{"recover", "ledger@" + strings.Repeat("c", 64), ""},
		{"egress", "init", ""},
		{"egress", "verify", ""},
		{"uninstall", "cli", ""},
		{"uninstall", "services", ""},
		{"uninstall", "all", ""},
		{"uninstall", "purge", ""},
	} {
		t.Run(tc.action+" "+tc.target, func(t *testing.T) {
			request := plan.Request{Action: tc.action, Target: tc.target}
			x := plan.New(time.Now(), request, discovery.Snapshot{Host: "cedar"}, nil, testPlan().Impact)
			item := savedItem(x)
			question, word := decisionPrompt(x)
			prompt := "[y/N]"
			if word != "" {
				prompt = "Type " + word
			}
			if tc.extra != "" {
				prompt = "Recheck on cedar?"
			}
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				// No queued text can authorize a new connection or a change.
				g := simulatedTask(t, &out, "1\ny\n"+word+"\n", freshAnswer{prompt, "\n"})
				g.defaults.verbose = verbose
				g.run = func(_ context.Context, o options) (any, int, error) {
					if !slices.Equal(o.args, []string{"work", x.ID}) || o.id != "" {
						t.Fatal("unexpected change", o)
					}
					return savedList(item), 0, nil
				}
				checked := 0
				g.recheck = func(_ context.Context, id, _ string) (plan.Plan, error) {
					if tc.extra != "" || id != x.ID {
						t.Fatal("unexpected recheck", id)
					}
					checked++
					return x, nil
				}
				if err := g.chooseWork(savedList(item)); err != nil {
					t.Fatal(err, out.String())
				}
				text := strings.Join(strings.Fields(out.String()), " ")
				if strings.Count(out.String(), "> ") != 2 || strings.Contains(text, "Recheck on") != (tc.extra != "") ||
					tc.extra == "" && (checked != 1 || !strings.Contains(text, question)) ||
					tc.extra != "" && (!strings.Contains(text, tc.extra) || strings.Contains(text, x.ID) || strings.Contains(text, "Original plan")) {
					t.Fatal(verbose, checked, out.String())
				}
			}
		})
	}
}

func TestLegacyDetailsDoNotExtendTheRecheckWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := legacyReview(plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil, testPlan().Impact))
		var out bytes.Buffer
		g := simulatedTask(t, &out, "1\n",
			freshAnswer{"Recheck on", "details\ny\n"},
			freshAnswer{"Original plan", "yes\n"})
		next := g.fresh
		g.fresh = func() error {
			// Two minutes before asking for the record. The remaining
			// thirteen elapse while reading it, before the answer.
			if strings.Contains(out.String(), "Original plan") {
				time.Sleep(13 * time.Minute)
			} else {
				time.Sleep(2 * time.Minute)
			}
			return next()
		}
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"work", x.ID}) {
				t.Fatal(o)
			}
			return savedList(savedItem(x)), 0, nil
		}
		if err := g.chooseWork(savedList(savedItem(x))); !errors.Is(err, applyFailed) ||
			!strings.Contains(out.String(), x.Expires.Format(time.RFC3339)) ||
			!strings.Contains(out.String(), "outside its approval window") {
			t.Fatal(err, out.String())
		}
	})
}

func TestRemovalDependencyChecksCannotAccidentallySaveAPlan(t *testing.T) {
	for _, name := range []string{"blocked", "unavailable", "clear"} {
		t.Run(name, func(t *testing.T) {
			x := control.RemovalReport{Host: "compute", State: "present", ExternalReview: []string{"fleet callers"}}
			switch name {
			case "blocked":
				x.Blockers = []string{"filter socket"}
			case "unavailable":
				x.Unavailable = []string{"unreadable maintenance journal"}
			}
			x.LocalChecksPassed = x.Clear()
			var out bytes.Buffer
			g := simulatedTask(t, &out, "y\nremove\n")
			g.p.render(x, options{args: []string{"work", "removal"}}, 0)
			if strings.Contains(out.String(), "Are external callers") || strings.Contains(out.String(), "> ") ||
				strings.Count(out.String(), "Read only. Nothing saved or removed.") != 1 ||
				!strings.Contains(out.String(), "fleet callers") ||
				strings.Contains(out.String(), "Confirmed blockers") != (name == "blocked") ||
				strings.Contains(out.String(), "Unavailable evidence") != (name == "unavailable") {
				t.Fatal(out.String())
			}
		})
	}
}
