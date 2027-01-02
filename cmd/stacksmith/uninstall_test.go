package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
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

func TestRemovalPickerKeepsOnlyChoicesUnaffectedByLocalJobs(t *testing.T) {
	const job = "A local cron job references Stacksmith. Hand it off before removal"
	for _, want := range []string{"cli", "services", "neither"} {
		for _, verbose := range []bool{false, true} {
			for _, width := range []int{20, 44, 80} {
				x := control.RemovalReport{Host: "cedar", State: "present", LocalChecksPassed: want == "cli", AllBlocked: true}
				if want != "cli" {
					x.Blockers = []string{job, job}
				}
				if want != "services" {
					x.ServicesBlocked, x.ServiceJobs = true, []string{job, job}
				}
				var answers []freshAnswer
				if want != "neither" {
					answers = []freshAnswer{{"Type " + want, "all\n"}, {"Warning:", "\n"}}
				}
				var out bytes.Buffer
				g := simulatedTask(t, &out, "", answers...)
				g.p.width, g.diag.width, g.defaults.verbose = width, width, verbose
				err := g.chooseRemoval(x)
				text := strings.Join(strings.Fields(out.String()), " ")
				if (err == applyFailed) != (want == "neither") || (err != nil && err != applyFailed) ||
					strings.Count(text, job) != 1 || (want != "neither" && strings.Count(text, "Type "+want+" to review") != 2) ||
					strings.Contains(text, "Remove just the command") != (want == "cli") ||
					strings.Contains(text, "Keep the CLI.") != (want == "services") || strings.Contains(text, "--purge") ||
					strings.Contains(text, "Remove those services") || strings.Contains(text, "apply --plan") ||
					!strings.Contains(text, x.Host) || strings.Contains(text, "What do you want") {
					t.Fatal(want, verbose, width, err, text)
				}
			}
		}
	}
}

func TestRemovalGroupsOnlyMatchingUnitHandoffs(t *testing.T) {
	const socket = "filter socket present. Hand off Traefik discovery before CLI removal"
	const handoff = " present. Hand off its consumers and retire the unit separately"
	const unavailable = "Cannot check local cron jobs. Have their owner inspect scheduled callers"
	const preview = "stacksmith uninstall all --purge --plan"
	units := []string{"stacksmith-filter.socket", "stacksmith-filter.service", "stacksmith-observer.timer", "stacksmith-observer.service"}
	checks := cliupdate.RemovalChecks{Blockers: []string{socket}, Unavailable: []string{unavailable, unavailable}}
	for _, unit := range units {
		checks.Blockers = append(checks.Blockers, unit+handoff)
	}
	original := checks.Err().Error()
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			t.Run(fmt.Sprintf("%d/verbose=%t", width, verbose), func(t *testing.T) {
				var out bytes.Buffer
				g := simulatedTask(t, &out, "", freshAnswer{"Type a choice", "\n"})
				g.p.width, g.diag.width, g.defaults.verbose = width, width, verbose
				p := printer{out: &out, width: width, ascii: true}
				report := control.RemovalReport{Host: "cedar", State: "present", RemovalChecks: checks}
				check := func(stage string, rollout, picker bool) {
					t.Helper()
					raw := out.String()
					out.Reset()
					text := strings.Join(strings.Fields(raw), " ")
					for _, unit := range units {
						if strings.Count(raw, unit) != 1 || !strings.Contains(raw, "\n"+unit+"\n") {
							t.Fatal(stage, unit, raw)
						}
					}
					if strings.Count(text, socket) != 1 || strings.Count(text, unavailable) != 1 ||
						strings.Count(text, "Retire each unit separately.") != 1 || strings.Contains(text, "Hand off its consumers") ||
						strings.Contains(raw, "\nsudo stacksmith rollout status\n") != rollout ||
						strings.Contains(raw, "\n"+preview+"\n") != picker || strings.Contains(raw, "> ") != picker ||
						strings.Contains(text, "private record") || strings.Contains(text, "Remove just the command") ||
						strings.Contains(text, "--erase") || strings.Contains(text, "apply --plan") {
						t.Fatal(stage, raw)
					}
				}
				for _, cmd := range []string{"uninstall cli", "plan uninstall cli"} {
					p.failure(options{args: strings.Fields(cmd), verbose: verbose}, errors.Join(nil, checks.Err()))
					if strings.Count(out.String(), "\nsudo stacksmith work removal\n") != 1 {
						t.Fatal(cmd, out.String())
					}
					check(cmd, false, false)
				}
				x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: report.Host}, nil, plan.Impact{})
				g.recheck = func(context.Context, string, string) (plan.Plan, error) { return x, checks.Err() }
				if err := g.recheckPlan(savedItem(x)); err != applyFailed || !strings.Contains(out.String(), "\nsudo stacksmith work removal\n") {
					t.Fatal(err, out.String())
				}
				check("resume", false, false)
				p.removal(report)
				check("work removal", false, false)
				if err := g.chooseRemoval(report); err != nil {
					t.Fatal(err)
				}
				check("menu", false, true)
				report.ServicesBlocked = true
				report.Unavailable = []string{control.UnreadableRollout, unavailable}
				if err := g.chooseRemoval(report); err != applyFailed {
					t.Fatal(err)
				}
				check("blocked menu", true, false)
				// A direct request can join the installation failure to a
				// separate rollout finding. Keep both, without the wrapper.
				blocked := &cliupdate.WorkBlockers{Reasons: slices.Concat([]string{control.UnreadableRollout}, checks.Blockers, checks.Unavailable), Cause: report.Err()}
				p.failure(options{args: []string{"uninstall", "cli"}, verbose: verbose}, fmt.Errorf("private record: %w", blocked))
				check("blocked CLI", true, false)
				if checks.Err().Error() != original {
					t.Fatal("changed the underlying blockers")
				}
			})
		}
	}
}

func TestRemovalKeepsSingleAndUnrecognizedUnitFindings(t *testing.T) {
	const known = "stacksmith-filter.socket present. Hand off its consumers and retire the unit separately"
	const unfamiliar = "stacksmith-extra.service present. Hand off its consumers and retire the unit separately"
	const changed = "stacksmith-observer.service present. Hand off its consumers and retire the unit separately after review"
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.removalReasons([]string{known}, false)
		if got := strings.Join(strings.Fields(out.String()), " "); got != known+"." {
			t.Fatal(got)
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	p.removalReasons([]string{known, unfamiliar, changed}, false)
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, finding := range []string{known, unfamiliar, changed} {
		if !strings.Contains(text, finding+".") {
			t.Fatal(text)
		}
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

func TestRolloutBlocksRemovalUntilTheOwnerChecksProgress(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			t.Run(fmt.Sprintf("%d/verbose=%t", width, verbose), func(t *testing.T) {
				checkBlockedRemoval(t, width, verbose, control.OpenAgentReview, "An Agent rollout is open")
				checkBlockedRemoval(t, width, verbose, control.UnreadableRollout, "Cannot read rollout progress")
				checkBlockedRemoval(t, width, verbose, control.RolloutBetweenBatches, "between verified batches")
				checkBlockedRemoval(t, width, verbose, control.RolloutAwaitingApproval, "batch awaiting review")
				checkBlockedRemoval(t, width, verbose, control.RolloutNeedsVerification, "Do not repeat the approval")
				checkSavedAgentReview(t, width, verbose)
			})
		}
	}
}

func checkRolloutSteps(t *testing.T, stage, text string, agent bool) {
	t.Helper()
	words := strings.Join(strings.Fields(text), " ")
	if !strings.Contains(words, "original inventory") || !strings.Contains(words, "coordinator") ||
		strings.Count(text, "\nsudo stacksmith rollout status\n") != 1 ||
		strings.Contains(text, "\nsudo stacksmith work --verbose\n") != agent ||
		strings.Contains(words, "Leave unmatched reviews alone.") != agent {
		t.Fatal(stage, text)
	}
	for _, forbidden := range []string{"private record", "approve:", "discard", "apply --plan", "rollout next", "rollout resume", "--erase", "uninstall services", "want to review"} {
		if strings.Contains(words, forbidden) {
			t.Fatal(stage, forbidden, text)
		}
	}
}

func checkBlockedRemoval(t *testing.T, width int, verbose bool, reason, fact string) {
	t.Helper()
	x := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
	var out bytes.Buffer
	g := simulatedTask(t, &out, "all\nremove\n")
	g.p.width, g.diag.width, g.defaults.verbose = width, width, verbose
	direct := printer{out: &out, width: width, ascii: true}
	report := control.RemovalReport{Host: x.Host, State: "present"}
	report.ServicesBlocked = true
	report.Blockers = []string{"filter socket present"}
	if reason == control.UnreadableRollout {
		report.Unavailable = []string{reason}
	} else {
		report.Blockers = append(report.Blockers, reason)
	}
	blocked := &cliupdate.WorkBlockers{Reasons: slices.Concat(report.Blockers, report.Unavailable), Cause: report.Err()}
	cause := fmt.Errorf("private record %s: %w", x.ID, blocked)
	check := func(stage, want string, details bool) {
		t.Helper()
		text := out.String()
		out.Reset()
		checkRolloutSteps(t, stage, text, reason == control.OpenAgentReview)
		words := strings.Join(strings.Fields(text), " ")
		filter := strings.Index(words, "filter socket present")
		if !strings.Contains(words, fact) || !strings.Contains(words, want) || strings.Contains(words, x.ID) ||
			filter < 0 || stage != "work removal" && filter < strings.Index(words, "rollout status") ||
			strings.Contains(words, "without contacting Agents") != details || strings.Contains(text, "> ") {
			t.Fatal(stage, fact, want, text)
		}
	}
	for _, task := range []string{"uninstall cli", "plan uninstall all", "maintenance enable", "apply"} {
		direct.failure(options{args: strings.Fields(task), verbose: verbose}, cause)
		want := ""
		if task == "apply" {
			want = "Change did not start."
		}
		check(task, want, verbose)
	}
	g.recheck = func(context.Context, string, string) (plan.Plan, error) { return x, cause }
	if err := g.recheckPlan(savedItem(x)); err != applyFailed {
		t.Fatal(err)
	}
	check("resume", "No change started.", verbose)
	direct.removal(report)
	check("work removal", "Read only.", false)
	if err := g.chooseRemoval(report); err != applyFailed {
		t.Fatal(err)
	}
	check("picker", "Removal blocked on cedar", verbose)
	if reason == control.OpenAgentReview {
		report.Unavailable = []string{control.UnreadableRollout}
		direct.removal(report)
		check("both roles", "Unavailable evidence Cannot read rollout progress", false)
	}
}

func checkSavedAgentReview(t *testing.T, width int, verbose bool) {
	t.Helper()
	x := plan.New(time.Now(), plan.Request{Action: "maintenance", Target: "agent-v2.1.0"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
	item := savedItem(x)
	list := savedList(item)
	var out bytes.Buffer
	g := simulatedTask(t, &out, "yes\n")
	g.p.width, g.diag.width, g.defaults.verbose = width, width, verbose
	g.run = func(_ context.Context, o options) (any, int, error) {
		if !slices.Equal(o.args, []string{"work", x.ID}) || o.verbose != verbose {
			t.Fatal("unexpected dispatch", o)
		}
		return list, 0, nil
	}
	p := printer{out: &out, width: width, ascii: true}
	p.workReport(list, true, verbose)
	checkRolloutSteps(t, "work ID", out.String(), true)
	for _, view := range []bool{false, true} {
		out.Reset()
		if err := g.inspectChoice(list, item, view); err != nil {
			t.Fatal(err)
		}
		checkRolloutSteps(t, "resume", out.String(), true)
	}
	list.Items[0].Created = time.Now().Add(time.Hour)
	out.Reset()
	if err := g.openWork(list, item); err != nil {
		t.Fatal(err)
	}
	checkRolloutSteps(t, "changed clock", out.String(), false)
	if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Check the host clock.") {
		t.Fatal(out.String())
	}
	item.Status, item.Marker, item.Journal = "uncertain", "present", "started"
	out.Reset()
	p.workReport(savedList(item), true, verbose)
	checkRolloutSteps(t, "interrupted Agent", out.String(), false)
	if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Do not replay") {
		t.Fatal(out.String())
	}
	list.Host = "other"
	out.Reset()
	p.workReport(list, true, verbose)
	if strings.Contains(out.String(), "rollout status") || strings.Contains(out.String(), "work --verbose") {
		t.Fatal("wrong host", out.String())
	}
}

func TestRolloutAdviceStaysLocalAndBeforeDispatch(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	blocked := &cliupdate.WorkBlockers{Reasons: []string{control.OpenAgentReview}, Cause: errors.New("private record")}
	if p.localBlocker(options{host: "remote"}, blocked) || p.localBlocker(options{all: true}, blocked) ||
		p.localBlocker(options{}, errors.Join(blocked, &control.ApplyError{Dispatched: true})) ||
		p.localBlocker(options{}, errors.New(control.OpenAgentReview)) || out.Len() != 0 {
		t.Fatal(out.String())
	}
}
