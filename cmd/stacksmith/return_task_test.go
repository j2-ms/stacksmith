package main

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestPrivateSettingsInSavedAndRemotePlans(t *testing.T) {
	const path = catalog.ServiceBase + "/demo/secrets.env"
	const save = "Save private Portainer handoff " + path + " (0600)"
	for _, target := range []string{"demo", "other"} {
		verify := "After apply, verify the private handoff " + catalog.ServiceBase + "/" + target + "/secrets.env"
		i := plan.Impact{Changes: []string{save}, Verification: []string{verify}}
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			p.impact(plan.Request{Action: "prepare", Target: "demo"}, i, false)
			s := strings.Join(strings.Fields(out.String()), " ")
			if strings.Count(out.String(), "\n"+path+"\n") != 1 ||
				(target == "demo" && (!strings.Contains(s, "Save private settings (0600)") || !strings.Contains(s, "Check the private settings file"))) ||
				(target == "other" && (!strings.Contains(s, save) || !strings.Contains(s, verify))) {
				t.Fatalf("target %s, width %d:\n%s", target, width, out.String())
			}
			if i.Changes[0] != save || i.Verification[0] != verify {
				t.Fatal("display changed the original plan")
			}
		}
	}
}

func TestInspectSameMinuteChoicesAndReturnToOriginalList(t *testing.T) {
	created := time.Now().UTC().Truncate(time.Minute)
	for _, task := range []string{"init", "prepare", "update"} {
		makeChoice := func(label string) control.WorkItem {
			item := control.WorkItem{
				Host: "cedar", ID: plan.Digest(label), Created: created,
				Status: "unused", Marker: "absent", Journal: "absent", Action: task,
			}
			switch task {
			case "init":
				item.Target = "combined"
				item.Source.Config = "/private files/" + label + ".yml"
			case "prepare":
				item.Target = "demo"
				item.Source.Catalogs = []string{"/srv/team " + label + "/apps"}
			case "update":
				item.Target, item.Tag = "cli", "v1.2.3"
				item.Source.Commit = strings.Repeat(label, 40)
			}
			return item
		}
		a, b := makeChoice("a"), makeChoice("b")
		previous := makeChoice("c")
		previous.Status = "applied"
		list := savedList(previous, a, b)
		raw, err := json.Marshal(list)
		if err != nil || bytes.Contains(raw, []byte("/private files/")) || bytes.Contains(raw, []byte("/srv/team")) || bytes.Contains(raw, []byte(strings.Repeat("a", 40))) {
			t.Fatal("a private source escaped into the JSON list", err, string(raw))
		}
		for _, width := range []int{44, 80} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "view 2\nlist\n1\n", freshAnswer{"Recheck on cedar?", "back\n2\n"}, freshAnswer{"Recheck on cedar?", "\n"})
			g.p.width = width
			var opened []string
			g.run = func(_ context.Context, o options) (any, int, error) {
				if len(o.args) != 2 || o.args[0] != "work" {
					t.Fatal("unexpected change or recheck", o)
				}
				opened = append(opened, o.args[1])
				item := a
				if o.args[1] == b.ID {
					item = b
				}
				item.Impact = &plan.Impact{Changes: []string{"Example effect"}}
				item.Config, item.Catalogs = item.Source.Config, item.Source.Catalogs
				return savedList(item), 0, nil
			}
			if err := g.chooseWork(list); err != nil || !slices.Equal(opened, []string{b.ID, a.ID, b.ID}) {
				t.Fatal(task, err, opened, out.String())
			}
			first, _, ok := strings.Cut(out.String(), "Enter a record")
			if !ok || !strings.Contains(first, "History") || strings.Contains(first, a.ID) || strings.Contains(first, b.ID) ||
				strings.Count(out.String(), "Enter a record") != 4 || strings.Count(out.String(), "Ready to review") != 3 ||
				strings.Contains(out.String(), "apply --plan") || strings.Contains(out.String(), "work discard") || list.Items[0].ID != previous.ID {
				t.Fatal(task, "a read changed the choices or invited an apply", out.String())
			}
			for _, item := range []control.WorkItem{a, b} {
				for _, path := range append(slices.Clone(item.Source.Catalogs), item.Source.Config, item.Source.Commit) {
					if path != "" && !strings.Contains(first, "\n"+path+"\n") {
						t.Fatal(task, "missing a distinguishing source", first)
					}
				}
			}
		}
	}
}

func TestChangedCatalogueShowsEachOriginalPathOnce(t *testing.T) {
	item := savedItem(testPlan())
	item.Action, item.Target, item.Status = "prepare", "demo", "applied"
	item.Marker, item.Journal = "present", "applied"
	item.Catalogs = []string{"/srv/team apps", "/srv/second"}
	item.Source.Catalogs = item.Catalogs
	for _, verbose := range []bool{false, true} {
		var out bytes.Buffer
		p := printer{width: 44, out: &out, ascii: true, guided: true}
		p.workReport(savedList(item), true, verbose)
		got := out.String()
		for _, path := range item.Catalogs {
			if strings.Count(got, path) != 1 || strings.Contains(got, "stacksmith verify") ||
				!strings.Contains(strings.Join(strings.Fields(got), " "), "Cannot match the original catalogue") {
				t.Fatal(got)
			}
		}
	}
}

func TestSavedPreparationWithoutManagedFilesOffersOnlyPortainerInputs(t *testing.T) {
	item := control.WorkItem{Host: "cedar", ID: plan.Digest("inputs"), Action: "prepare", Target: "public",
		Status: "applied", Marker: "present", Journal: "applied", Catalogs: []string{"/srv/apps"},
		MatchedCatalog: &catalog.Preparation{FileStatus: catalog.FilesNone, Inputs: []string{"CONTACT"}},
		Impact:         &plan.Impact{Verification: []string{"No managed files declared.", "Supply privately in Portainer CONTACT"}}}
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			for _, view := range []bool{false, true} {
				var out bytes.Buffer
				g := simulatedTask(t, &out, "")
				g.p.width, g.defaults.verbose = width, verbose
				g.run = func(_ context.Context, o options) (any, int, error) {
					if !slices.Equal(o.args, []string{"work", item.ID}) {
						t.Fatal(o)
					}
					return savedList(item), 0, nil
				}
				if err := g.inspectChoice(savedList(item), item, view); err != nil {
					t.Fatal(err)
				}
				text := strings.Join(strings.Fields(out.String()), " ")
				for _, want := range []string{"No managed files declared.", "Supply privately in Portainer", "CONTACT",
					"Deployment and runtime health unchecked.", "/srv/apps"} {
					if strings.Count(text, want) != 1 {
						t.Fatalf("missing or repeated %q: %s", want, out.String())
					}
				}
				if strings.Contains(text, "stacksmith verify") || strings.Contains(text, "prepared files") ||
					strings.Contains(text, "Recheck on") || strings.Contains(text, "Original plan") != (view || verbose) {
					t.Fatal(text)
				}
			}
		}
	}
}

func TestReturnProvidesOnlyTheOriginalSafeNextStep(t *testing.T) {
	const settings = "/etc/custom settings/host's choice.yml"
	roots := []string{"/srv/team apps", "/srv/operator's files"}
	windows := runtime.GOOS == "windows"
	for _, width := range []int{20, 44, 80} {
		item := control.WorkItem{ID: plan.Digest("review"), Host: "cedar", Action: "init", Target: "combined", Config: settings, Marker: "absent", Journal: "absent", Status: "expired"}
		render := func(ready bool) string {
			var out bytes.Buffer
			p := printer{width: width, out: &out, ascii: true}
			p.taskOutcome(item, "cedar", ready, false)
			return out.String()
		}
		for _, status := range []string{"expired", "superseded"} {
			item.Status = status
			want := "\nsudo stacksmith init combined --config " + quoteArg(settings, windows) + " --plan\n"
			if got := render(true); !strings.Contains(got, want) || strings.Contains(got, "apply --plan") || strings.Contains(render(false), "--config") {
				t.Fatal(got)
			}
		}
		item.Action, item.Target, item.Status = "prepare", "demo", "applied"
		item.Config, item.Catalogs, item.MatchedCatalog = "", roots, &catalog.Preparation{FileStatus: catalog.FilesProposed}
		want := "\nsudo stacksmith verify demo --catalog " + quoteArg(roots[0], windows) + " --catalog " + quoteArg(roots[1], windows) + "\n"
		if got := render(true); !strings.Contains(got, want) || strings.Contains(render(false), "stacksmith verify") {
			t.Fatal(got)
		}
		item.MatchedCatalog = nil
		if got := render(true); strings.Contains(got, "stacksmith verify") || !strings.Contains(got, "Warning:") {
			t.Fatal(got)
		}
		item.Status, item.Journal, item.MatchedCatalog = "uncertain", "started", &catalog.Preparation{FileStatus: catalog.FilesProposed}
		if got := render(false); strings.Contains(got, "stacksmith verify") || strings.Contains(got, "apply --plan") ||
			strings.Contains(got, "work "+item.ID) || !strings.Contains(got, "stacksmith doctor") || !strings.Contains(strings.Join(strings.Fields(got), " "), "journal confirms a start") {
			t.Fatal(got)
		}
		item.Action, item.Target = "update", "cli"
		if got := render(false); !strings.Contains(got, "\nsudo stacksmith-recover\n") ||
			strings.Contains(got, "stacksmith doctor") || strings.Contains(got, "stacksmith -v") {
			t.Fatal(got)
		}
		item.Action, item.Target = "uninstall", "all"
		item.Status, item.Journal, item.StoppedBefore = "failed", "failed", "unlink"
		if got := render(true); !strings.Contains(got, "\nsudo stacksmith work removal\n") ||
			!strings.Contains(got, "\nsha256sum /usr/local/bin/stacksmith\n") || strings.Contains(got, "apply --plan") ||
			strings.Contains(got, "work "+item.ID) || strings.Contains(render(false), "work removal") {
			t.Fatal(got)
		}
		item.Status, item.Journal, item.StoppedBefore = "uncertain", "started", ""
		if got := render(false); !strings.Contains(got, "sudo grep -F "+item.ID) ||
			!strings.Contains(got, "\nls -ld /usr/local/bin/stacksmith\n") || strings.Contains(got, "sudo stacksmith") {
			t.Fatal(got)
		}
	}
}

func TestReturningToAnErasurePreviewCanLocateIndependentEvidence(t *testing.T) {
	for _, status := range []string{"expired", "superseded", "discarded"} {
		item := control.WorkItem{
			ID: plan.Digest(status), Host: "cedar", Action: "uninstall", Target: "purge",
			Status: status, Marker: "absent", Journal: "absent",
		}
		path := control.ErasureDirectory(item.ID) + "/review.json"
		for _, view := range []bool{false, true} {
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				g := simulatedTask(t, &out, "")
				g.p.width, g.defaults.verbose = 44, verbose
				g.run = func(_ context.Context, o options) (any, int, error) {
					if !slices.Equal(o.args, []string{"work", item.ID}) {
						t.Fatal(o)
					}
					return savedList(item), 0, nil
				}
				if err := g.inspectChoice(savedList(item), item, view); err != nil ||
					strings.Count(out.String(), "\n"+path+"\n") != 1 || !strings.Contains(out.String(), "Check for") ||
					strings.Contains(out.String(), "apply --plan") || strings.Contains(out.String(), "receipt.json") {
					t.Fatal(status, view, verbose, err, out.String())
				}
			}
		}
	}
}

func TestBothWaysOfOpeningARecordKeepReadOnlyChecks(t *testing.T) {
	for _, tc := range []struct{ action, target, status, want string }{
		{"update", "cli", "applied", "-v"},
		{"maintenance", "update", "applied", "status"},
		{"adopt", "agent", "failed", "doctor"},
		{"update", "", "expired", "plan update --help"},
		{"update", "server", "expired", "update server --help"},
		{"update", "cli", "expired", "update cli --help"},
		{"maintenance", "update-server", "expired", "maintenance update-server --help"},
		{"uninstall", "purge", "expired", "uninstall all --purge --help"},
	} {
		for _, view := range []bool{false, true} {
			item := control.WorkItem{ID: plan.Digest(tc), Host: "cedar", Action: tc.action, Target: tc.target, Status: tc.status, Marker: "absent", Journal: "absent"}
			if tc.status != "expired" {
				item.Journal, item.Marker = tc.status, "present"
			}
			var out bytes.Buffer
			g := simulatedTask(t, &out, "")
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", item.ID}) {
					t.Fatal("unexpected change", o)
				}
				return savedList(item), 0, nil
			}
			if err := g.inspectChoice(savedList(item), item, view); err != nil ||
				strings.Count(out.String(), "\nstacksmith "+tc.want+"\n") != 1 ||
				strings.Contains(out.String(), "\nstacksmith update --help\n") || strings.Contains(out.String(), "apply --plan") {
				t.Fatal(tc, view, err, out.String())
			}
		}
	}
}

func TestMixedWorkKeepsTheSelectedReceiptWithoutOfferingBlockedSteps(t *testing.T) {
	other := control.WorkItem{ID: plan.Digest("other"), Host: "cedar", Status: "uncertain"}
	for _, tc := range []struct{ action, target, status, want string }{
		{"init", "server", "applied", "applied (final receipt)"},
		{"init", "combined", "expired", "expired"},
		{"join", "server.example.test", "superseded", "superseded"},
		{"init", "server", "unused", "unused"},
		{"uninstall", "all", "failed", "sudo grep -F"},
		{"update", "cli", "failed", "sudo stacksmith-recover"},
		{"prepare", "demo", "applied", "sudo stacksmith verify demo --catalog /srv/apps"},
	} {
		item := control.WorkItem{ID: plan.Digest(tc), Host: other.Host, Action: tc.action, Target: tc.target, Status: tc.status,
			Marker: "absent", Journal: "absent", Created: time.Now(), Impact: &plan.Impact{}}
		if tc.status == "applied" || tc.status == "failed" {
			item.Marker, item.Journal = "present", tc.status
		}
		switch tc.action {
		case "uninstall":
			item.StoppedBefore = "unlink"
		case "join":
			item.Config = "/etc/custom.yml"
		case "prepare":
			item.MatchedCatalog, item.Catalogs = &catalog.Preparation{FileStatus: catalog.FilesProposed}, []string{"/srv/apps"}
		}
		for _, mode := range []string{"number", "verbose", "view", "work", "new interruption"} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "")
			g.defaults.verbose = mode == "verbose"
			list, detail := savedList(item, other), savedList(item)
			if mode == "work" || mode == "new interruption" {
				list = savedList(item)
				detail.OtherWorkIncomplete = true
			}
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", item.ID}) {
					t.Fatal("unexpected change", o)
				}
				return detail, 0, nil
			}
			g.recheck = func(context.Context, string, string) (plan.Plan, error) {
				t.Fatal("rechecked despite incomplete history")
				return plan.Plan{}, nil
			}
			if mode == "work" {
				p := printer{out: &out, width: 80, ascii: true}
				p.render(detail, options{args: []string{"work", item.ID}}, 0)
			} else if err := g.inspectChoice(list, item, mode == "view"); err != nil {
				t.Fatal(err, out.String())
			}
			screen := strings.Join(strings.Fields(out.String()), " ")
			if !strings.Contains(screen, tc.want) || strings.Count(screen, "Check unfinished work") != 1 ||
				strings.Contains(screen, "stacksmith setup") || strings.Contains(screen, "stacksmith resume") ||
				strings.Contains(screen, "work removal") || strings.Contains(screen, "--plan") || strings.Contains(screen, "Recheck on") {
				t.Fatal(tc, mode, out.String())
			}
		}
	}
}

func TestWorkReconciledRemovalKeepsOnlyTheNewDiscardCommand(t *testing.T) {
	item := control.WorkItem{ID: plan.Digest("removal"), Host: "cedar", Status: "unused", Action: "uninstall", Target: "cli",
		Marker: "absent", Journal: "absent", Impact: &plan.Impact{Verification: []string{plan.Digest("interruption")}}}
	item.Source.Reconciled = item.Impact.Verification
	x := savedList(item)
	x.OtherWorkIncomplete = true
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	p.render(x, options{args: []string{"work", item.ID}}, 0)
	screen := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(screen, "Never replay their IDs") || !strings.Contains(screen, "work discard "+item.ID) ||
		strings.Count(screen, "work discard") != 1 || strings.Contains(screen, "stacksmith resume") || strings.Contains(screen, "apply --plan") {
		t.Fatal(out.String())
	}
}

func TestInterruptedWorkExplainsReplayOnce(t *testing.T) {
	for _, status := range []string{"failed", "uncertain"} {
		item := control.WorkItem{Host: "cedar", ID: plan.Digest(status), Status: status, Marker: "present",
			Journal: "started", Action: "update", Target: "cli"}
		if status == "failed" {
			item.Journal, item.StoppedBefore = "failed", "rename"
			item.Explanation = "Stopped before replacement. Plan consumed. Do not replay."
		}
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			p := printer{out: &out, width: 44}
			p.workReport(savedList(item), true, verbose)
			text := strings.Join(strings.Fields(out.String()), " ")
			if strings.Count(text, "Do not replay") != 1 || !strings.Contains(text, "sudo stacksmith-recover") ||
				strings.Contains(text, "Plan consumed") || (status == "failed") != strings.Contains(text, "Stopped before replacement.") {
				t.Fatal(text)
			}
		}
	}
}

func TestOfflineCheckTakesPriorityOverOtherWork(t *testing.T) {
	for _, task := range []struct{ action, target, offline string }{
		{"update", "cli", "sudo stacksmith-recover"},
		{"uninstall", "all", "sudo grep -F"},
		{"uninstall", "cli", "sudo grep -F"},
		{"uninstall", "purge", "receipt.json"},
	} {
		impact := plan.Impact{}
		if task.action == "update" {
			impact.Recovery = incompleteUpdateWarning + "\nPreserve the backup."
		}
		for _, status := range []string{"unused", "failed", "uncertain"} {
			item := control.WorkItem{Host: "cedar", ID: plan.Digest(task.action), Status: status, Action: task.action,
				Target: task.target, Impact: &impact, Marker: "present", Journal: "started"}
			if status == "unused" {
				item.Marker, item.Journal = "absent", "absent"
			}
			x := savedList(item)
			x.OtherWorkIncomplete = true
			before := plan.Digest(x)
			for _, width := range []int{20, 44, 80} {
				for _, verbose := range []bool{false, true} {
					var out bytes.Buffer
					p := printer{out: &out, width: width, ascii: true}
					p.render(x, options{args: []string{"work", item.ID}, verbose: verbose}, 0)
					raw := out.String()
					report := strings.Join(strings.Fields(raw), " ")
					if status == "unused" {
						if strings.Count(raw, "\nsudo stacksmith work\n") != 1 {
							t.Fatal(raw)
						}
					} else if !strings.Contains(report, task.offline) || strings.Contains(raw, "sudo stacksmith work") ||
						strings.Contains(report, "Add --verbose") || strings.Contains(report, "stacksmith resume") {
						t.Fatal(raw)
					}
					if task.action == "update" && (verbose || status == "unused") &&
						(!strings.Contains(report, "Earlier work was unconfirmed at preview.") || !strings.Contains(report, "Preserve the backup.")) {
						t.Fatal(raw)
					}
					if plan.Digest(x) != before {
						t.Fatal("changed saved evidence")
					}
				}
			}
		}
	}
}

func TestInterruptedRolloutOrChangedClockNeverInvitesAnotherAttempt(t *testing.T) {
	for _, scenario := range []string{"rollout", "clock"} {
		item := savedItem(testPlan())
		want := "Check the Agent rollout on its coordinator."
		if scenario == "rollout" {
			item.Action, item.Target = "maintenance", "agent-v2.1.0"
			item.Status, item.Marker, item.Journal = "uncertain", "present", "started"
		} else {
			item.Action, item.Target = "init", "server"
			item.Created = time.Now().Add(time.Hour)
			want = "Check the host clock."
		}
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "1\n")
			g.defaults.verbose = verbose
			list := savedList(item)
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"work", item.ID}) {
					t.Fatal(o)
				}
				return list, 0, nil
			}
			if err := g.chooseWork(list); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			if !strings.Contains(text, want) || !strings.Contains(text, "Do not replay") ||
				strings.Contains(text, "Resume an Agent") || strings.Contains(text, "stacksmith setup") ||
				strings.Contains(text, "expired") || list.Items[0].Status != item.Status {
				t.Fatal(text)
			}
		}
	}
}
