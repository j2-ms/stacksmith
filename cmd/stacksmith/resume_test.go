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

func savedItem(x plan.Plan) control.WorkItem {
	return control.WorkItem{
		ID: x.ID, Host: x.Host, Action: x.Request.Action, Target: x.Request.Target, Created: x.Created, Expires: x.Expires,
		Status: "unused", Marker: "absent", Journal: "absent", Impact: &x.Impact,
	}
}

func savedList(items ...control.WorkItem) control.WorkReport {
	return control.WorkReport{SchemaVersion: 1, Host: items[0].Host, State: "present", Items: items}
}

func withChangedInputs(x plan.Plan) plan.Plan {
	return plan.New(x.Created, x.Request, discovery.Snapshot{Host: x.Host}, "changed inputs", x.Impact)
}

func TestDeferredRemovalCanBeResumedByNumber(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: "compute"}, nil,
		plan.Impact{Changes: []string{"Remove only the local executable"}, Preserves: []string{"All services"}})
	var out bytes.Buffer
	// A queued "remove" at the original review, at the record and after a
	// generic "yes" must never substitute for the final deliberate answer.
	g := simulatedMenu(t, &out, "12\nplan\nremove\n",
		freshAnswer{x.ID, "\n\n13\n1\nc\nremove\n"},
		freshAnswer{"Type remove", "yes\nremove\n"},
		freshAnswer{"Type remove", "remove\n"})
	var calls []string
	g.run = func(_ context.Context, o options) (any, int, error) {
		call := strings.Join(o.args, " ")
		calls = append(calls, call)
		if o.host != "" || o.all || len(o.reconciled) > 0 {
			t.Fatal("unexpected scope", o)
		}
		switch call {
		case "work removal":
			return control.RemovalReport{Host: x.Host, State: "present", LocalChecksPassed: true, ExternalReview: []string{"Hand off external jobs"}}, 0, nil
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
	want := []string{"work removal", "uninstall cli", "work", "work " + x.ID, "recheck", "apply"}
	if code := g.home(false); code != 0 || !slices.Equal(calls, want) || strings.Contains(out.String(), "apply --plan") {
		t.Fatal(code, calls, out.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, part := range []string{"Read only. No plan saved.", "Hand off external jobs", "Type plan", "Review Stacksmith removal",
		"Plan saved.", "compute", "Time left to decide", savedWorkLabel, "Original plan", "Remove only the local executable",
		"Review Stacksmith removal", "Time left to decide", "Type remove", "Removed the CLI only"} {
		var found bool
		_, text, found = strings.Cut(text, part)
		if !found {
			t.Fatalf("missing or out of order %q: %s", part, out.String())
		}
	}
}

func TestTwoMenusKeepTheirRowsAndRejectConsumedWork(t *testing.T) {
	x := testPlan()
	selected, alternate := savedItem(x), savedItem(withChangedInputs(x))
	// Both operators see an unused record, in different positions. The
	// second finishes it as the first begins a read-only recheck.
	var first, second bytes.Buffer
	a := simulatedMenu(t, &first, "2\nc\n\n")
	b := simulatedMenu(t, &second, "1\nc\ny\n", freshAnswer{x.ID, "yes\n\n"})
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
	if err := a.chooseWork(savedList(alternate, selected)); err != nil || reads != 2 || checks != 2 || applies != 1 ||
		!strings.Contains(first.String(), "already consumed") || strings.Contains(first.String(), "[y/N]") {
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
			case "unavailable":
				detail.Unavailable = []string{"Journal unavailable"}
			case "missing impact":
				current.Impact = nil
			}
			var out bytes.Buffer
			g := simulatedMenu(t, &out, "1\nc\nq\n")
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", x.ID}) || o.id != "" {
					t.Fatal(o)
				}
				return detail, 0, nil
			}
			if err := g.chooseWork(savedList(item)); !errors.Is(err, quit) || !strings.Contains(out.String(), tc.hint) ||
				strings.Contains(out.String(), "c rechecks") {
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
			var expected error
			switch name {
			case "lost session":
				answer = []freshAnswer{{"[y/N]", "yes"}}
				expected = io.EOF
			case "declined":
				answer = []freshAnswer{{"[y/N]", "\n\n"}}
			}
			var out bytes.Buffer
			g := simulatedMenu(t, &out, "1\nc\nyes\n\n", answer...)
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
				strings.Contains(out.String(), "[y/N]") != (len(answer) > 0) ||
				strings.Contains(out.String(), "still match the saved plan") != (len(answer) > 0) {
				t.Fatal(err, rechecks, out.String())
			}
		})
	}
}

func TestRemovalDependencyChecksCannotAccidentallySaveAPlan(t *testing.T) {
	for _, name := range []string{"clear from saved work", "blocked", "unavailable", "cancel"} {
		t.Run(name, func(t *testing.T) {
			x := control.RemovalReport{Host: "compute", State: "present", LocalChecksPassed: true}
			input := "12\nplan\nq\n"
			switch name {
			case "clear from saved work":
				input = "13\nr\nplan\nq\n"
			case "blocked":
				x.Blockers = []string{"Deferred removal"}
			case "unavailable":
				x.Unavailable = []string{"Missing journal"}
			case "cancel":
				input = "12\n\nq\n"
			}
			var out bytes.Buffer
			g := simulatedMenu(t, &out, input)
			checked := 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				if slices.Equal(o.args, []string{"work"}) && name == "clear from saved work" {
					return control.WorkReport{Host: x.Host}, 0, nil
				}
				if !slices.Equal(o.args, []string{"work", "removal"}) || o.id != "" {
					t.Fatal(o)
				}
				checked++
				x.LocalChecksPassed = x.Clear()
				return x, 0, nil
			}
			if code := g.home(false); code != 0 || checked != 1 || !strings.Contains(out.String(), "Read only. No plan saved.") ||
				strings.Contains(out.String(), "Type plan") != (name == "cancel") {
				t.Fatal(code, checked, out.String())
			}
		})
	}
}
