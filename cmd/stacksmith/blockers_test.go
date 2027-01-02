package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func TestBlockedPreviewKeepsTheHostAndTheSelection(t *testing.T) {
	for _, test := range []struct {
		task  string
		cause error
		want  string
	}{
		{"plan adopt agent", control.ErrAdministrator, "authorized administrator"},
		{"plan adopt agent", adopt.ErrNoComponent, "sudo stacksmith discover"},
		{"plan init server", fleet.ErrPreview, "sudo stacksmith init server --check"},
		{"plan join admin.mydomain.test --config /srv/agent.yml", base.ErrAgentSettings, "/srv/agent.yml"},
		{"plan maintenance disable", maintenance.ErrNoTimer, "sudo stacksmith status"},
		{"plan update server", maintenance.ErrUpdaterFiles, "sudo stacksmith maintenance"},
		{"plan maintenance update-server", maintenance.ErrUpdaterFiles, "sudo stacksmith maintenance"},
		{"plan backup notes", recovery.MissingSettingsFor("notes"), "/etc/stacksmith/recovery/notes.json"},
		{"plan prepare notes --catalog /srv/app", fleet.ErrPreview, "sudo stacksmith verify notes --catalog /srv/app"},
		{"plan egress init", egress.ErrAccountMissing, ironGuide},
		{"plan egress init", &control.InventoryError{OS: "linux"}, "sudo stacksmith status"},
	} {
		for _, dest := range []string{" --host worker", " --fleet"} {
			o, err := parse(strings.Fields(test.task + dest))
			if err != nil || len(o.previewDiagnostics()) == 0 {
				t.Fatal(test.task, dest, err)
			}
			rows := []fleet.Result{{Name: "worker", Role: "agent", Code: 1, Error: "PRIVATE", PreviewFailure: test.cause}}
			if o.all {
				second := rows[0]
				second.Name = "second"
				rows = append(rows, second)
			}
			for _, verbose := range []bool{false, true} {
				o.verbose = verbose
				for _, width := range []int{20, 44, 80} {
					var out bytes.Buffer
					p := printer{out: &out, width: width, ascii: true}
					p.fleet(rows, o)
					got := strings.Join(strings.Fields(out.String()), " ")
					if strings.Count(got, test.want) != 1 || strings.Count(got, "Preview blocked on worker") != 1 ||
						strings.Contains(got, "second") != o.all || strings.Contains(got, "PRIVATE") ||
						strings.Contains(got, "apply --plan") || strings.Contains(got, "--fleet") || strings.Contains(got, "--host") {
						t.Fatal(test.task, dest, verbose, width, out.String())
					}
					if test.cause == maintenance.ErrUpdaterFiles && (!strings.Contains(got, "terminal on the affected host") ||
						!strings.Contains(out.String(), "\nsudo stacksmith maintenance\n") || strings.Contains(got, "maintenance install")) {
						t.Fatal("check maintenance on the affected host before recommending installation", out.String())
					}
				}
			}
			o.asJSON = true
			if o.previewDiagnostics() != nil {
				t.Fatal("machine response requested human advice")
			}
		}
	}
}

func TestLocalBlockerNamesAFirstStep(t *testing.T) {
	id := strings.Repeat("b", 64)
	for _, test := range []struct {
		task                 string
		cause                error
		fact, command, extra string
	}{
		{"adopt", adopt.ErrNoComponent, "No matching components", "sudo stacksmith discover", ""},
		{"uninstall cli", control.ErrReconciliation, "interrupted operation", "sudo stacksmith work --verbose", "/var/lib/stacksmith/operations.jsonl"},
		{"plan maintenance install", maintenance.ErrNoManagedRole, "Portainer Server or Agent", "sudo stacksmith status", ""},
		{"maintenance update-server", maintenance.ErrAgentOnlyServerUpdate, "host running Portainer Server", "sudo stacksmith update server --plan", ""},
		{"update server", maintenance.ErrAgentOnlyServerUpdate, "host running Portainer Server", "sudo stacksmith update server --plan", ""},
		{"maintenance install", maintenance.ErrPython, "Python 3.10", "/usr/bin/python3 --version", ""},
		{"maintenance disable", maintenance.ErrNoTimer, "No maintenance timer", "sudo stacksmith status", ""},
		{"update", maintenance.ErrUpdaterFiles, "incorrect ownership", "sudo stacksmith maintenance", "/etc/stacksmith-maintenance.json"},
		{"upgrade", maintenance.ErrStatusFile, "Cannot read the Portainer status URL", "/etc/stacksmith/status-url", ""},
		{"backup notes", recovery.MissingSettingsFor("notes"), "Check the app ID.", "/etc/stacksmith/recovery/notes.json", ""},
		{"recover notes", recovery.PasswordFileError("/etc/stacksmith/recovery/notes.password"), "original password on one line", "/etc/stacksmith/recovery/notes.password", ""},
		{"join cedar.example", base.ErrAgentSettings, "forwardAgent", "", bootstrapGuide + "join-an-agent"},
		{"egress init", egress.ErrAccountMissing, "matching private group", ironGuide, "getent passwd stacksmith-iron"},
		{"egress verify", egress.ErrAccountMismatch, "matching private group", ironGuide, "getent group stacksmith-iron"},
		{"rollout start:cedar", rollout.ErrSettings, "coordinator settings", "/etc/stacksmith/rollout.json", "0600"},
		{"rollout next", rollout.ErrToken, "Portainer access token", "/etc/stacksmith/rollout-key", "0600"},
		{"restore notes", recovery.ErrNoReceipt, "independent receipt", "sudo stacksmith recover notes@SNAPSHOT --plan", ""},
		{"apply", recovery.ErrBackupRequired, "Change did not start.", "sudo stacksmith backup portainer --plan", ""},
		{"apply", maintenance.ErrStatusFile, "Change did not start.", "/etc/stacksmith/status-url", ""},
		{"apply", recovery.MissingSettingsFor("notes"), "Change did not start.", recovery.ProvisionGuide, ""},
		{"apply", control.ErrUsedReview, "Do not replay.", "sudo stacksmith work " + id, ""},
		{"apply", control.ErrJournalReview, "Do not replay.", "sudo stacksmith work " + id, ""},
		{"apply", control.ErrUnreadableReview, "Change did not start.", "sudo stacksmith work --verbose", ""},
		{"work " + id, control.ErrWorkNotFound, "No record for that ID", "sudo stacksmith work --verbose", ""},
		{"work short", control.ErrWorkID, "full 64-character ID", "sudo stacksmith work --verbose", ""},
		{"work discard", errDiscardID, "full 64-character ID", "sudo stacksmith work --verbose", ""},
		{"work discard " + id, control.ErrDiscardReview, "Only an unused review", "sudo stacksmith work " + id, ""},
	} {
		for _, verbose := range []bool{false, true} {
			for _, width := range []int{20, 44, 80} {
				var out bytes.Buffer
				o := options{args: strings.Fields(test.task), verbose: verbose}
				if test.task == "apply" {
					o.id = id
				}
				p := printer{out: &out, width: width, ascii: true}
				cause := fmt.Errorf("wrapped: %w", test.cause)
				if test.task == "apply" {
					cause = fmt.Errorf("Change did not start. %w", test.cause)
				}
				p.failure(o, cause)
				got := strings.Join(strings.Fields(out.String()), " ")
				if strings.Count(got, test.fact) != 1 || test.command != "" && strings.Count(out.String(), "\n"+test.command+"\n") != 1 ||
					test.extra != "" && strings.Contains(got, test.extra) != verbose || strings.Contains(got, "apply --plan") || strings.Contains(got, "--help") {
					t.Fatalf("%d %q verbose=%v: %s", width, test.task, verbose, out.String())
				}
				for _, remote := range []options{{args: o.args, host: "remote"}, {args: o.args, all: true}} {
					if p.localBlocker(remote, test.cause) {
						t.Fatal("local action on a remote request", test.task)
					}
				}
			}
		}
	}
}

func TestResumeBlockersThroughThePicker(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{BackupRequired: true})
	for _, test := range []struct {
		err       error
		next      string
		uncertain bool
	}{
		{fmt.Errorf("The matching backup expired. %w", recovery.ErrBackupRequired), "sudo stacksmith backup portainer --plan", false},
		{&control.InventoryError{Host: "cedar", OS: "linux"}, "sudo stacksmith status", false},
		{control.ErrUsedReview, "sudo stacksmith work " + x.ID, true},
		{control.ErrJournalReview, "sudo stacksmith work " + x.ID, true},
	} {
		for _, verbose := range []bool{false, true} {
			for _, width := range []int{20, 44, 80} {
				var screen, out bytes.Buffer
				g := simulatedTask(t, &screen, "1\n", freshAnswer{"Recheck on cedar?", "y\n"})
				g.p.width, g.diag.width, g.diag.out = width, width, &out
				g.run = func(_ context.Context, o options) (any, int, error) {
					if o.args[0] != "work" {
						t.Fatal(o)
					}
					return savedList(savedItem(x)), 0, nil
				}
				g.recheck = func(_ context.Context, id, _ string) (plan.Plan, error) {
					if id != x.ID {
						t.Fatal(id)
					}
					return x, test.err
				}
				if code := g.startTask(options{args: []string{"resume"}, verbose: verbose}, false); code != 1 {
					t.Fatal(code, screen.String(), out.String())
				}
				words := strings.Join(strings.Fields(out.String()), " ")
				if strings.Contains(words, "No change started.") == test.uncertain || strings.Contains(words, "Do not replay.") != test.uncertain ||
					strings.Count(out.String(), "\n"+test.next+"\n") != 1 || strings.Contains(out.String(), "apply --plan") {
					t.Fatal(out.String())
				}
			}
		}
	}
}

func TestAnotherSessionUsesTheReviewDuringTheDecision(t *testing.T) {
	for _, request := range []plan.Request{
		{Action: "update", Target: "cli", Tag: "v1.0.2", PublishedStable: true},
		{Action: "uninstall", Target: "cli"}, {Action: "uninstall", Target: "purge"},
		{Action: "uninstall", Target: "all"}, {Action: "uninstall", Target: "services"},
		{Action: "backup", Target: "notes"},
	} {
		x := plan.New(time.Now(), request, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{Changes: []string{"Example"}})
		_, answer := decisionPrompt(x)
		if answer == "" {
			answer = "y"
		}
		for _, cause := range []error{control.ErrUsedReview, control.ErrJournalReview} {
			for _, verbose := range []bool{false, true} {
				for _, width := range []int{20, 44, 80} {
					var screen, diag bytes.Buffer
					g := simulatedTask(t, &screen, "", freshAnswer{"", answer + "\n"})
					g.p.width, g.diag.width, g.diag.out, g.defaults.verbose = width, width, &diag, verbose
					g.run = func(_ context.Context, o options) (any, int, error) {
						if o.args[0] != "apply" || o.id != x.ID {
							t.Fatal(o)
						}
						return nil, 1, fmt.Errorf("Change did not start. %w", cause)
					}
					if g.directReview(x) != 1 || g.reviewed != nil {
						t.Fatal(screen.String())
					}
					got := diag.String()
					if !strings.Contains(strings.Join(strings.Fields(got), " "), "Do not replay.") ||
						strings.Contains(got, "\nsudo stacksmith-recover\n") != (request.Action == "update") ||
						strings.Contains(got, removalCheckGuide) != (request.Action == "uninstall") ||
						strings.Contains(got, "sudo stacksmith work "+x.ID) != (request.Action == "backup") {
						t.Fatal(request.Action, request.Target, got)
					}
				}
			}
		}
	}
}
