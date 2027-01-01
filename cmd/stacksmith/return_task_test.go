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

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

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

func TestReturnProvidesOnlyTheOriginalSafeNextStep(t *testing.T) {
	const settings = "/etc/custom settings/host's choice.yml"
	roots := []string{"/srv/team apps", "/srv/operator's files"}
	windows := runtime.GOOS == "windows"
	for _, width := range []int{20, 44, 80} {
		item := control.WorkItem{ID: plan.Digest("review"), Host: "cedar", Action: "init", Target: "combined", Config: settings, Marker: "absent", Journal: "absent", Status: "expired"}
		render := func(ready bool) string {
			var out bytes.Buffer
			p := printer{width: width, out: &out, ascii: true}
			p.taskOutcome(item, "cedar", ready)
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
		item.Config, item.Catalogs, item.CatalogMatches = "", roots, true
		want := "\nsudo stacksmith verify demo --catalog " + quoteArg(roots[0], windows) + " --catalog " + quoteArg(roots[1], windows) + "\n"
		if got := render(true); !strings.Contains(got, want) || strings.Contains(render(false), "stacksmith verify") {
			t.Fatal(got)
		}
		item.CatalogMatches = false
		if got := render(true); strings.Contains(got, "stacksmith verify") || !strings.Contains(got, "Warning:") {
			t.Fatal(got)
		}
		item.Status, item.Journal, item.CatalogMatches = "uncertain", "started", true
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
