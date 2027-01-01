package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestUninstallScopeAndProtectedArguments(t *testing.T) {
	id := strings.Repeat("b", 64)
	for _, command := range []string{
		"uninstall", "uninstall cli", "uninstall services", "uninstall all", "uninstall all --purge",
		"plan uninstall services", "uninstall all --purge --plan", "plan uninstall all --purge",
		"uninstall cli --reconciled " + id,
	} {
		args := strings.Fields(command)
		o, err := parse(args)
		if err != nil {
			t.Fatal(command, err)
		}
		canonical, err := o.operatorArgs(true)
		if err != nil || !slices.Equal(args, canonical) {
			t.Fatal(command, canonical, err)
		}
	}
	for _, command := range []string{
		"uninstall --plan", "uninstall --purge", "uninstall purge", "uninstall all --yes", "uninstall cli --purge",
		"uninstall services --purge", "uninstall all --reconciled " + id, "uninstall services --reconciled " + id,
		"uninstall all --host cedar", "plan uninstall services --fleet", "uninstall all --purge --inventory hosts",
		"uninstall all --purge --erase cedar", "apply --plan " + id + " --purge", "apply --plan " + id + " --erase X/Y",
		"apply --plan " + id + " --erase cedar --host cedar", "apply --plan " + id + " --erase cedar --erase cedar",
		"apply --plan " + id + " --erase cedar --fleet", "apply --erase cedar", "update --purge",
	} {
		if _, err := parse(strings.Fields(command)); err == nil {
			t.Fatal("accepted unsafe scope", command)
		}
	}
	o, err := parse([]string{"apply", "--plan", id, "--erase", "cedar"})
	if err != nil || o.id != id || o.erase != "cedar" {
		t.Fatal(o, err)
	}
	if _, err := o.operatorArgs(true); err == nil {
		t.Fatal("forwarded approval to a different process")
	}
}

func TestRemovalRequiresASeparateFreshDecision(t *testing.T) {
	for _, tc := range []struct{ target, answer string }{
		{"services", "remove services"}, {"all", "remove all"}, {"purge", "erase Cedar"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: tc.target}, discovery.Snapshot{Host: "Cedar"}, nil,
				plan.Impact{Changes: []string{"Review target here"}}.WithReview("Review target here"))
			var out bytes.Buffer
			g := simulatedTask(t, &out, tc.answer+"\n", freshAnswer{"Review target here", "y\n" + tc.answer + "\n"},
				freshAnswer{"Type " + tc.answer, "remove\n" + tc.answer + "\n"},
				freshAnswer{"Type " + tc.answer, tc.answer + "\n"})
			calls := 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"apply"}) || o.id != x.ID || (o.erase == x.Host) != (tc.target == "purge") {
					t.Fatal(o)
				}
				calls++
				return appliedReceipt(x), 0, nil
			}
			if code := g.directReview(x); code != 0 || calls != 1 {
				t.Fatal(code, calls, out.String())
			}
			text := out.String()
			if strings.Contains(text, "/var/lib/stacksmith/operations.jsonl") != (tc.target == "all") ||
				strings.Contains(text, "apply --plan") || strings.Contains(text, "stacksmith-recover") ||
				strings.Contains(text, x.ID) || strings.Contains(text, "sudo grep") || strings.Contains(text, "ls -ld") ||
				strings.Count(text, "Type "+tc.answer+" to continue.") != 3 ||
				strings.Contains(text, control.ErasureDirectory(x.ID)+"/receipt.json") != (tc.target == "purge") {
				t.Fatal(text)
			}
		})
	}
}

func TestDeferredReconciledRemovalDistinguishesOldAndNewIDs(t *testing.T) {
	prior := strings.Repeat("b", 64)
	x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "cli", Reconciled: []string{prior}}, discovery.Snapshot{Host: "cedar"}, nil,
		plan.Impact{Changes: []string{"Reviewed CLI"}, Verification: []string{prior}})
	var out bytes.Buffer
	g := simulatedTask(t, &out, "remove\n", freshAnswer{"Reviewed CLI", "\n"})
	if code := g.directReview(x); code != 0 {
		t.Fatal(code, out.String())
	}
	text := out.String()
	for _, line := range []string{"Review the interruptions with the owner", "with work ID", "work discard ID", "sudo stacksmith apply --plan " + x.ID} {
		if !strings.Contains(strings.Join(strings.Fields(text), " "), line) || strings.Count(text, x.ID) != 1 {
			t.Fatal(line, text)
		}
	}
	if strings.Contains(text, "apply --plan "+prior) || strings.Contains(text, "stacksmith resume") {
		t.Fatal(text)
	}
}

func TestErasurePreviewShowsOnlyTheBoundDecision(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "purge"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{Changes: []string{"Permanent loss"}})
	var out bytes.Buffer
	p := printer{out: &out, width: 40, ascii: true}
	p.review(x, options{args: []string{"uninstall", "all"}, purge: true})
	text := out.String()
	if strings.Count(text, "apply --plan") != 1 || !strings.Contains(text, "apply --plan "+x.ID+" --erase cedar") || strings.Contains(text, "stacksmith resume") {
		t.Fatal(text)
	}
}

func TestMissingHistoryBeforeChoosingRemoval(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		var out bytes.Buffer
		var answers []freshAnswer
		if !blocked {
			answers = append(answers, freshAnswer{"Type a choice", "\n"})
		}
		g := simulatedTask(t, &out, "", answers...)
		report := control.RemovalReport{Host: "cedar", State: "absent", LocalChecksPassed: !blocked}
		report.ServicesBlocked = blocked
		if blocked {
			report.Blockers = []string{"Check the caller first"}
		}
		err := g.chooseRemoval(report)
		text := strings.Join(strings.Fields(out.String()), " ")
		if (err != nil) != blocked || strings.Count(text, "No private state at this path") != 1 ||
			!strings.Contains(text, "locate the original state") || strings.Contains(text, "Type a choice") == blocked {
			t.Fatal(err, text)
		}
	}
}

func TestServiceChoiceRemainsWhenTheFilterNeedsTheCLI(t *testing.T) {
	var out bytes.Buffer
	g := simulatedTask(t, &out, "all\n", freshAnswer{"services", "cli\n"}, freshAnswer{"Resolve the CLI dependencies", "\n"})
	report := control.RemovalReport{Host: "cedar"}
	report.Blockers = []string{"filter socket installed"}
	if err := g.chooseRemoval(report); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Remove just the command") || !strings.Contains(out.String(), "Keep the CLI") {
		t.Fatal(out.String())
	}
}

func TestRemovalHelpNamesOnlyEligibleDecisions(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"uninstall", "For a preview, choose cli, services or all"},
		{"uninstall cli", "repeat --reconciled once per unresolved full ID"},
		{"plan uninstall cli", "repeat --reconciled once per unresolved full ID"},
		{"uninstall services", "stacksmith uninstall services --plan"},
		{"uninstall all", "stacksmith uninstall all --plan"},
		{"uninstall all --purge", "stacksmith uninstall all --purge --plan"},
		{"uninstall all --purge --plan", "sudo stacksmith plan uninstall all --purge"},
	} {
		o, err := parse(strings.Fields(tc.args + " --help"))
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			if err := (printer{out: &out, width: width, ascii: true}).commandHelp(o); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			if !strings.Contains(text, tc.want) || !strings.Contains(text, removalGuide) ||
				strings.Contains(text, "--reconciled") != strings.Contains(tc.args, "uninstall cli") ||
				o.purge && (!strings.Contains(text, "exact hostname") || strings.Contains(text, "apply --plan")) ||
				o.purge && o.preview && !strings.Contains(text, "preview removes nothing") {
				t.Errorf("%s at %d: %s", tc.args, width, out.String())
			}
		}
	}
}

func TestSharedRemovalBlockerStopsBeforeChoosingScope(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "all\n")
		g.p.width, g.diag.width = width, width
		report := control.RemovalReport{Host: "cedar", State: "present"}
		report.ServicesBlocked = true
		report.Blockers = []string{"unfinished rollout. Check rollout status on the coordinator"}
		g.p.removal(report)
		if err := g.chooseRemoval(report); err != applyFailed {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(out.String()), " ")
		if strings.Count(text, "rollout status") != 2 || !strings.Contains(text, "Removal blocked on cedar") ||
			strings.Contains(text, "choose") || strings.Contains(text, "uninstall services") ||
			strings.Contains(text, "want to review") || strings.Contains(text, "> ") {
			t.Fatal(text)
		}
	}
}
