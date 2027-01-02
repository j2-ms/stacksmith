package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

// Inject input only after the corresponding prompt has been displayed.
// Anything else in the reader, including an earlier "yes", is stale.
type freshAnswer struct{ prompt, input string }

func simulatedTask(t *testing.T, out *bytes.Buffer, input string, answers ...freshAnswer) *guide {
	t.Helper()
	p := printer{out: out, width: 80, ascii: true, guided: true}
	g := newGuide(t.Context(), strings.NewReader(input), p, p, options{})
	g.run = func(_ context.Context, o options) (any, int, error) {
		t.Fatal("unexpected dispatch", o)
		return nil, 1, nil
	}
	g.recheck = func(_ context.Context, id, _ string) (plan.Plan, error) {
		t.Fatal("unexpected recheck", id)
		return plan.Plan{}, nil
	}
	last := 0
	g.fresh = func() error {
		if len(answers) == 0 || !strings.Contains(out.String()[last:], answers[0].prompt) {
			t.Fatalf("unexpected decision prompt: %s", out.String()[last:])
		}
		last = out.Len()
		g.input.Reset(strings.NewReader(answers[0].input))
		answers = answers[1:]
		return nil
	}
	t.Cleanup(func() {
		if len(answers) != 0 && !t.Failed() {
			t.Errorf("missing prompt %q: %s", answers[0].prompt, out.String())
		}
	})
	return g
}

func appliedReceipt(x plan.Plan) control.Receipt {
	return control.Receipt{SchemaVersion: 1, Host: x.Host, Action: x.Request.Action, Target: x.Request.Target,
		ID: x.ID, Time: time.Now().UTC(), Status: "applied"}
}

func TestAdoptionOffersOnlyObservedComponents(t *testing.T) {
	empty := discovery.Snapshot{Host: "cedar", Docker: true}
	known := empty
	known.Containers = []discovery.Container{{Kind: "portainer"}, {Kind: "other"}, {Kind: "other"}}
	incomplete := known
	incomplete.Issues = []string{"maintenance.timer-unknown"}
	unverified := empty
	unverified.Maintenance.Installed = true
	verified := unverified
	verified.Maintenance.TimerKnown, verified.Maintenance.ConfigKnown, verified.Maintenance.ScriptSHA256 = true, true, "observed"
	for _, tc := range []struct {
		name                       string
		s                          discovery.Snapshot
		input, target, want, avoid string
		err                        error
	}{
		{"empty", empty, "all\n", "", "No plan saved.", "> ", back},
		{"only unknown maintenance", unverified, "all\n", "", "sudo stacksmith status", "> ", applyFailed},
		{"verify before maintenance", unverified, "maintenance\n", "", "stacksmith adopt --component maintenance --plan", "> ", applyFailed},
		{"verified maintenance", verified, "", "all", "Found only maintenance", "> ", nil},
		{"complete", known, "\n", "all", "portainer, applications", "applications, applications", nil},
		{"absent component", known, "agent\napplications\n", "applications", "Choose a listed component.", "or press Enter", nil},
		{"partial", incomplete, "all\nmaintenance\nportainer\n", "portainer", "Maintenance checks are incomplete", "Enter for all", nil},
		{"partial cancelled", incomplete, "\n", "", "Enter cancels.", "Enter for all", back},
		{"change of mind", known, "b\n", "", "portainer, applications", "Checking all", back},
		{"quit", known, "quit\n", "", "portainer, applications", "Checking all", quit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			g := simulatedTask(t, &out, tc.input)
			g.p.width = 44
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"status"}) {
					t.Fatal("unexpected task", o)
				}
				return tc.s, 0, nil
			}
			args, err := g.chooseBaseline()
			var want []string
			if tc.target != "" {
				want = []string{"plan", "adopt", tc.target}
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			if !errors.Is(err, tc.err) || !slices.Equal(args, want) || !strings.Contains(text, tc.want) || strings.Contains(out.String(), tc.avoid) {
				t.Fatal(args, err, out.String())
			}
		})
	}
}

func TestAdoptionDoesNotTreatUnavailableDockerAsEmpty(t *testing.T) {
	var out bytes.Buffer
	var answers []freshAnswer
	if os.Geteuid() != 0 {
		answers = []freshAnswer{{"Check again with sudo", "\n"}}
	}
	g := simulatedTask(t, &out, "yes\n", answers...)
	g.run = func(_ context.Context, o options) (any, int, error) {
		if !slices.Equal(o.args, []string{"status"}) {
			t.Fatal("unexpected task", o)
		}
		return discovery.Snapshot{Host: "cedar"}, 2, nil
	}
	args, err := g.chooseBaseline()
	if err == nil || args != nil || !strings.Contains(out.String(), "number of containers is unknown") ||
		strings.Contains(out.String(), "No components") || strings.Contains(out.String(), "Enter for all") {
		t.Fatal(args, err, out.String())
	}
	if os.Geteuid() != 0 {
		out.Reset()
		retry := simulatedTask(t, &out, "\n", freshAnswer{"review all components on cedar?", "yes\n"})
		retry.run = g.run
		args, err = retry.chooseBaseline()
		if err != nil || !slices.Equal(args, []string{"plan", "adopt", "all"}) {
			t.Fatal(args, err, out.String())
		}
	}
}

func TestAdoptionKeepsTheOnlyChoiceWhenChecksAreIncomplete(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", Docker: true, Containers: []discovery.Container{{Kind: "agent"}},
		Issues: []string{"maintenance.timer-unknown"}}
	for _, tc := range []struct {
		input string
		err   error
	}{
		{"\n", back}, {"b\n", back}, {"q\n", quit}, {"agent", io.EOF}, {"all\nagent\n", nil},
	} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, tc.input)
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"status"}) {
				t.Fatal("unexpected inspection", o)
			}
			return s, 2, nil
		}
		args, err := g.chooseBaseline()
		if !errors.Is(err, tc.err) || err == nil && !slices.Equal(args, []string{"plan", "adopt", "agent"}) ||
			err != nil && args != nil || !strings.Contains(out.String(), "Enter cancels") || strings.Contains(out.String(), "Enter for all") {
			t.Fatal(args, err, out.String())
		}
	}
}

func TestUpgradeStaysLocalAndPreviewOnlyWhenRequested(t *testing.T) {
	for _, args := range []string{"upgrade server", "upgrade --host test", "upgrade --fleet", "plan upgrade --fleet",
		"upgrade --inventory fleet.yml", "upgrade --config settings", "upgrade --catalog /tmp"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Error("accepted", args)
		}
	}
	for _, args := range []string{"upgrade", "plan upgrade", "upgrade --plan", "upgrade --json", "plan update", "update server"} {
		o, err := parse(strings.Fields(args))
		if err != nil || o.routeUpdate(true) != nil || o.offerDecision() != (args == "upgrade" || args == "update server") {
			t.Fatal(args, o, err)
		}
		if action, _ := o.localCommand(); (action == "upgrade") != strings.Contains(args, "upgrade") {
			t.Fatal(args, o)
		}
	}
}

func legacyTimerDigest(t *testing.T) string {
	t.Helper()
	legacy, err := os.ReadFile("../../internal/maintenance/assets/maintain.py")
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(bytes.ReplaceAll(legacy, []byte("\r\n"), []byte("\n"))))
}

func TestScheduleReviewUsesObservedState(t *testing.T) {
	digest := legacyTimerDigest(t)
	for _, tc := range []struct {
		name          string
		change        func(*discovery.Maintenance)
		issue, action string
	}{
		{"paused", nil, "", "enable"},
		{"running normally", func(m *discovery.Maintenance) {
			m.TimerState, m.TimerFileState, m.Active, m.Enabled = "active", "enabled", true, true
		}, "", "disable"},
		{"restricted", nil, "maintenance.config-unreadable", ""},
		{"missing files", nil, "maintenance.partial", ""},
		{"invalid settings", nil, "maintenance.config-invalid", ""},
		{"legacy", func(m *discovery.Maintenance) { m.ScriptSHA256 = digest }, "", ""},
		{"unverified", func(m *discovery.Maintenance) { m.NextRunKnown = false }, "", ""},
		{"missing", func(m *discovery.Maintenance) {
			m.Installed = false
			m.TimerState, m.ServiceState = "absent", "absent"
		}, "", ""},
		{"partial", func(m *discovery.Maintenance) { m.TimerState = "absent" }, "", ""},
		{"pending", func(m *discovery.Maintenance) { m.Pending = []string{"agent"} }, "", ""},
		{"policy", func(m *discovery.Maintenance) { m.PortainerAutoUpdate = true }, "", ""},
		{"active work", func(m *discovery.Maintenance) { m.ServiceState = "activating" }, "", ""},
		{"failed service", func(m *discovery.Maintenance) { m.ServiceState = "failed" }, "", ""},
		{"failed timer", func(m *discovery.Maintenance) { m.TimerState = "failed" }, "", ""},
		{"enabled failed timer", func(m *discovery.Maintenance) {
			m.TimerState, m.TimerFileState, m.Enabled = "failed", "enabled", true
		}, "", ""},
		{"runtime only", func(m *discovery.Maintenance) {
			m.TimerState, m.TimerFileState, m.Active, m.Enabled = "active", "enabled-runtime", true, true
		}, "", ""},
		{"unknown script", func(m *discovery.Maintenance) { m.ScriptSHA256 = strings.Repeat("a", 64) }, "", ""},
		{"no timer during recovery", func(m *discovery.Maintenance) {
			m.Installed, m.TimerState, m.ServiceState, m.Pending = false, "absent", "absent", []string{"agent"}
		}, "", ""},
		{"failed run", func(m *discovery.Maintenance) { m.ServiceResult = "exit-code" }, "", ""},
		{"pause only", func(m *discovery.Maintenance) {
			m.ServiceState, m.TimerState, m.TimerFileState = "active", "active", "enabled"
			m.Active, m.Enabled, m.Pending = true, true, []string{"agent"}
		}, "", "disable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := discovery.Maintenance{Installed: true, TimerKnown: true, NextRunKnown: true, TimerState: "inactive",
				TimerFileState: "disabled", ServiceState: "inactive"}
			if tc.change != nil {
				tc.change(&m)
			}
			s := discovery.Snapshot{Host: "compute", OS: "linux", Role: "server", Docker: true, Maintenance: m}
			if tc.name == "missing" {
				s.Docker = false
			}
			if tc.issue != "" {
				s.Issues = []string{tc.issue}
				if tc.issue == "maintenance.config-unreadable" {
					s.Issues = append(s.Issues, "maintenance.partial")
				}
			}
			action, why := maintenance.ScheduleChoice(s)
			if action != tc.action || why == "" {
				t.Fatal(action, why)
			}
			var out bytes.Buffer
			g := simulatedTask(t, &out, "\n")
			checks := 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"status"}) || o.id != "" {
					t.Fatal(o)
				}
				checks++
				return s, 2, nil
			}
			if _, err := g.scheduleTask(); !errors.Is(err, back) || checks != 1 ||
				strings.Contains(out.String(), "Type resume") != (action == "enable") ||
				strings.Contains(out.String(), "Type pause") != (action == "disable") ||
				strings.Contains(out.String(), "maintenance install --plan") {
				t.Fatal(checks, err, out.String())
			}
			for _, width := range []int{20, 44, 80} {
				out.Reset()
				p := printer{out: &out, width: width, ascii: true}
				p.snapshot(s, options{args: []string{"status"}}, 0)
				got := strings.Join(strings.Fields(out.String()), " ")
				if strings.Contains(got, "maintenance disable --plan") != (tc.name == "pause only") ||
					strings.Contains(got, "maintenance enable --plan") ||
					strings.Contains(got, "maintenance install --plan") ||
					tc.name == "unknown script" && !strings.Contains(got, "unrecognized") ||
					tc.name == "restricted" && (os.Geteuid() == 0 && !strings.Contains(got, "/etc/stacksmith-maintenance.json") ||
						os.Geteuid() != 0 && !strings.Contains(got, "administrator")) ||
					tc.name == "enabled failed timer" && !strings.Contains(got, "timer failed") ||
					tc.name == "runtime only" && !strings.Contains(got, "until reboot") {
					t.Fatal(out.String())
				}
			}
		})
	}
}

func TestUpgradeBackupNeedsSeparateFreshApprovals(t *testing.T) {
	s := discovery.Snapshot{Host: "compute", Role: "server"}
	backup := plan.New(time.Now(), plan.Request{Action: "backup", Target: "portainer"}, s, nil,
		plan.Impact{Changes: []string{"Save an encrypted snapshot"}})
	upgrade := plan.New(time.Now(), plan.Request{Action: "upgrade"}, s, nil,
		plan.Impact{Changes: []string{"Replace Portainer Server"}, BackupRequired: true, Verification: []string{"Verified snapshot"}})
	offer := freshAnswer{"Type backup", "backup\ny\n"}
	approve := freshAnswer{backup.ID, "yes\nupgrade\n"}
	want := []string{"upgrade", "backup portainer", "apply " + backup.ID, "upgrade", "apply " + upgrade.ID}
	for _, tc := range []struct {
		name    string
		answers []freshAnswer
		calls   int
		err     error
	}{
		{"refuse backup", []freshAnswer{{"Type backup", "\n\n"}}, 1, nil},
		{"correct backup choice", []freshAnswer{{"Type backup", "typo\nbackup\n"}, {"Type backup or press Enter", "\n"}}, 1, nil},
		{"quit", []freshAnswer{{"Type backup", "q\n"}}, 1, quit},
		{"defer backup", []freshAnswer{offer, {backup.ID, "n\n\n"}}, 2, nil},
		{"lost terminal", []freshAnswer{offer, {backup.ID, "yes"}}, 2, io.EOF},
		{"verification failed", []freshAnswer{offer, approve}, 3, applyFailed},
		{"wrong receipt", []freshAnswer{offer, approve}, 3, applyFailed},
		{"missing after backup", []freshAnswer{offer, {backup.ID, "yes\n\n"}}, 4, applyFailed},
		{"defer upgrade", []freshAnswer{offer, approve, {upgrade.ID, "\n\n"}}, 4, nil},
		{"cancel upgrade", []freshAnswer{offer, approve, {upgrade.ID, "upgrade"}}, 4, io.EOF},
		{"upgrade", []freshAnswer{offer, approve, {upgrade.ID, "y\nupgrade\n"}, {"Type upgrade", "upgrade\n\n"}}, 5, nil},
		{"details before upgrade", []freshAnswer{offer, approve, {"Verified until noon", "details\nupgrade\n"}, {upgrade.ID, "upgrade\n"}}, 5, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "upgrade\nbackup\ny\nupgrade\n", tc.answers...)
			var calls []string
			g.run = func(_ context.Context, o options) (any, int, error) {
				call := strings.TrimSpace(strings.Join(o.args, " ") + " " + o.id)
				if len(calls) >= tc.calls || call != want[len(calls)] || o.host != "" || o.all || o.preview {
					t.Fatalf("unexpected %q after %v: %s", call, calls, out.String())
				}
				calls = append(calls, call)
				switch len(calls) {
				case 1:
					return nil, 1, fmt.Errorf("No receipt. %w", recovery.ErrBackupRequired)
				case 2:
					return backup, 0, nil
				case 3:
					r := appliedReceipt(backup)
					r.Recovery = recovery.FollowUp{Snapshot: strings.Repeat("f", 64), Receipt: "/private/snapshot.json"}
					if tc.name == "verification failed" {
						r.Status = "failed"
						return r, 1, &control.ApplyError{Host: s.Host, Dispatched: true}
					}
					if tc.name == "wrong receipt" {
						r.ID = upgrade.ID
					}
					return r, 0, nil
				case 4:
					if !strings.Contains(out.String(), "Backup verified") || !strings.Contains(out.String(), "\n/private/snapshot.json\n") ||
						strings.Contains(out.String(), "stacksmith restore") {
						t.Fatal("rechecked before reporting the backup", out.String())
					}
					if tc.name == "missing after backup" {
						return nil, 1, recovery.ErrBackupRequired
					}
					if tc.name == "details before upgrade" {
						short := upgrade
						short.Impact = upgrade.Impact.WithReview("Verified until noon")
						return short, 0, nil
					}
					return upgrade, 0, nil
				default:
					r := appliedReceipt(upgrade)
					r.Components = []maintenance.Result{{Component: "portainer", Status: "changed"}, {Component: "traefik", Status: "current"}}
					return r, 0, nil
				}
			}
			err := g.task([]string{"upgrade"})
			if tc.name == "missing after backup" && (!strings.Contains(strings.Join(strings.Fields(out.String()), " "), "backup just verified") ||
				!strings.Contains(out.String(), sudoCLI+"work "+backup.ID) || strings.Contains(out.String(), "backup portainer --plan")) {
				t.Fatal("lost the fresh backup or suggested repeating it", out.String())
			}
			if tc.name == "correct backup choice" && strings.Count(out.String(), "Type backup to review") != 1 {
				t.Fatal("repeated the entire question after the correction", out.String())
			}
			if !errors.Is(err, tc.err) || !slices.Equal(calls, want[:tc.calls]) ||
				strings.Contains(out.String(), "Backup verified") != (tc.calls >= 4) ||
				strings.Contains(out.String(), "Portainer Server: changed") != (tc.calls == 5) ||
				strings.Contains(out.String(), "apply --plan") || g.backup != nil {
				t.Fatal(err, calls, out.String())
			}
		})
	}
}

func TestLocalAgentUpgradeNeedsNoServerBackup(t *testing.T) {
	x := plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "worker", Role: "agent"}, nil,
		plan.Impact{Changes: []string{"Replace Portainer Agent"}, Restarts: []string{"Portainer Agent"}})
	var out bytes.Buffer
	g := simulatedTask(t, &out, "upgrade\n", freshAnswer{"Upgrade the reviewed services on worker? [y/N]", "yes\n\n"})
	g.ctx = progress.With(g.ctx, func(phase string) {
		if strings.Contains(phase, "backup") {
			t.Fatal("Agent upgrade never checks a Server backup", phase)
		}
	})
	plans, applies := 0, 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		if slices.Equal(o.args, []string{"upgrade"}) {
			plans++
			return x, 0, nil
		}
		if !slices.Equal(o.args, []string{"apply"}) || o.id != x.ID || o.host != "" || o.all {
			t.Fatal("unexpected command", o)
		}
		applies++
		r := appliedReceipt(x)
		r.Components = []maintenance.Result{{Component: "agent", Status: "changed"}}
		return r, 0, nil
	}
	if err := g.task([]string{"upgrade"}); err != nil || plans != 1 || applies != 1 ||
		!strings.Contains(out.String(), "Portainer Agent: changed") || strings.Contains(out.String(), "Type backup") {
		t.Fatal(err, plans, applies, out.String())
	}
}

func TestUpgradeStopsWithTheReportedComponentOutcomes(t *testing.T) {
	r := control.Receipt{Action: "upgrade", Status: "failed", Components: []maintenance.Result{
		{Component: "portainer", Status: "changed"}, {Component: "agent", Status: "unconfirmed"}, {Component: "traefik", Status: "skipped"},
	}}
	for _, asJSON := range []bool{false, true} {
		var out, diag bytes.Buffer
		o := options{args: []string{"apply"}, asJSON: asJSON}
		if displayUpgradeFailure(o, r, &control.ApplyError{Host: "compute", Dispatched: true}, printer{out: &diag, width: 80, ascii: true}, &out) != 1 {
			t.Fatal("unexpected success")
		}
		if asJSON {
			var reply struct {
				SchemaVersion int
				Components    []maintenance.Result
				Error         struct{ Code string }
			}
			if json.Unmarshal(out.Bytes(), &reply) != nil || reply.SchemaVersion != 1 || reply.Error.Code != "operation.failed" ||
				!slices.Equal(reply.Components, r.Components) || diag.Len() != 0 {
				t.Fatal(out.String(), diag.String())
			}
			continue
		}
		for _, label := range []string{"Portainer Server: changed", "Portainer Agent: unconfirmed", "Traefik: skipped", "Do not replay"} {
			if out.Len() != 0 || !strings.Contains(strings.Join(strings.Fields(diag.String()), " "), label) {
				t.Fatal(out.String(), diag.String())
			}
		}
	}
}

func TestUpgradeNeverOffersToReplaceUncertainEvidence(t *testing.T) {
	for _, args := range []string{"upgrade", "upgrade --plan", "plan upgrade",
		"update server", "update server --plan", "plan update server",
		"maintenance update-server", "maintenance update-server --plan", "plan maintenance update-server"} {
		for _, verbose := range []bool{false, true} {
			for _, missing := range []bool{false, true} {
				if missing && args == "upgrade" {
					continue // The interactive offer has separate fresh-decision tests.
				}
				var out, diag bytes.Buffer
				g := simulatedTask(t, &out, "backup\nupgrade\n")
				g.direct, g.p.guided, g.diag.guided = true, false, false
				g.diag.out, g.diag.width = &diag, 20
				o, err := parse(strings.Fields(args))
				if err != nil {
					t.Fatal(err)
				}
				o.verbose, g.defaults.verbose = verbose, verbose
				g.run = func(_ context.Context, o options) (any, int, error) {
					if missing {
						return nil, 1, fmt.Errorf("Missing receipt. %w", recovery.ErrBackupRequired)
					}
					return nil, 1, errors.New("Backup identity mismatch. Preserve the evidence.")
				}
				if code := directExit(g.perform(o), g.diag); code != 1 || out.Len() != 0 ||
					strings.Contains(diag.String(), "Type backup") || strings.Contains(diag.String(), "apply --plan") ||
					strings.Contains(diag.String(), "\nsudo stacksmith backup portainer --plan\n") != missing ||
					strings.Contains(diag.String(), "Preserve") == missing {
					t.Fatal(args, verbose, code, out.String(), diag.String())
				}
			}
		}
	}
}
