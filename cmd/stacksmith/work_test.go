package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestSavedChecksShowPastResultsWithoutNewDecisions(t *testing.T) {
	for _, tc := range []struct {
		action, target string
		impact         plan.Impact
		want           []string
		extra          string
	}{
		{"maintenance", "disable", plan.Impact{Preserves: []string{
			"legacy stacksmith-maintenance.timer is already disabled. Apply only verifies it",
			"The service is active. An in-flight update can still change workloads",
			"Last service failure retained. Review its journal",
			"Pending recovery remains for agent",
			"Maintenance journal unreadable. Recovery status remains unknown",
		}}, []string{"legacy timer was inactive", "Only its owner", "service was active", "still change workloads", "Last service failure", "Recovery was pending for agent", "status was unknown"}, "missed run"},
		{"upgrade", "", plan.Impact{Preserves: []string{
			"Portainer Agent 2.33.1 is current.", "Traefik 3.4.1 image and Compose settings are current.",
		}, Verification: []string{"Confirm authenticated connectivity separately in Portainer."}},
			[]string{"Agent 2.33.1 was current.", "Traefik 3.4.1 image and Compose settings were current."}, "Confirm Agent access"},
		{"egress", "init", plan.Impact{Preserves: []string{"Portainer deployment stays manual. IRON_PROXY_CONFIG_DIR=/srv/iron-proxy IRON_PROXY_UID=981 IRON_PROXY_GID=982"}},
			[]string{"certificate, signing key, policy and file permissions"}, "IRON_PROXY_UID=981"},
		{"uninstall", "services", plan.Impact{Preserves: []string{"/etc/stacksmith", "The installed Stacksmith CLI"}},
			[]string{"No managed services needed removal."}, "/etc/stacksmith"},
		{"adopt", "all", plan.Impact{Preserves: []string{"workloads", "agent baseline", "applications baseline"}},
			[]string{"Matched baselines: agent, applications"}, ""},
	} {
		item := control.WorkItem{Action: tc.action, Target: tc.target, Impact: &tc.impact}
		before := plan.Digest(tc.impact)
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				p.earlierCheck(item, verbose)
				body := strings.Join(strings.Fields(out.String()), " ")
				for _, want := range tc.want {
					if strings.Count(body, want) != 1 {
						t.Fatal(tc.action, width, want, out.String())
					}
				}
				if tc.extra != "" && strings.Contains(body, tc.extra) != verbose ||
					strings.Contains(body, "Apply") || strings.Contains(body, "resume --") ||
					strings.Contains(body, "Original plan") || plan.Digest(tc.impact) != before {
					t.Fatal(tc.action, width, verbose, out.String())
				}
			}
		}
	}
}

func TestWorkOffersFullIDsOnlyWhenSomeAreMissing(t *testing.T) {
	pending := control.WorkItem{ID: strings.Repeat("a", 64), Action: "prepare", Target: "demo", Status: "unused"}
	done := control.WorkItem{ID: strings.Repeat("b", 64), Action: "prepare", Target: "demo", Status: "applied"}
	for _, tc := range []struct {
		report        control.WorkReport
		omitted       int
		verbose, hint bool
	}{
		{savedList(pending), 0, false, false},
		{savedList(pending), 1, false, true},
		{savedList(pending, done), 0, false, true},
		{savedList(pending, done), 0, true, false},
	} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true}
		tc.report.Omitted = tc.omitted
		p.workReport(tc.report, false, tc.verbose)
		body := out.String()
		if strings.Contains(body, "sudo stacksmith work --verbose") != tc.hint ||
			!strings.Contains(body, pending.ID) || !strings.Contains(body, "sudo stacksmith work ID") {
			t.Fatal(body)
		}
	}
}

func TestWorkReasonsAndExpiry(t *testing.T) {
	for _, reason := range []string{"Consumed marker unreadable or inconsistent with the saved plan.",
		"Consumed marker and journal start disagree.", "Journal entry without a consumed marker.", "Consumed marker without a final receipt."} {
		if strings.Contains(workReason(reason), "marker") || workReason(reason+" More detail") != reason+" More detail" {
			t.Fatal(reason)
		}
	}
	for _, state := range []string{"applied", "failed", "discarded", "uncertain", "expired", "unused"} {
		var out bytes.Buffer
		item := savedItem(testPlan())
		item.Status, item.Expires = state, item.Created.Add(time.Hour)
		p := printer{out: &out, width: 44, ascii: true}
		p.workReport(savedList(item), true, true)
		if strings.Contains(out.String(), "Approval expiry") != (state == "unused" || state == "expired") {
			t.Fatal(state, out.String())
		}
	}
}

func TestWorkRejectsRemoteAndChangeOptions(t *testing.T) {
	cases := []string{
		"work --host probe --inventory should-not-open.yml", "work --fleet", "work removal --host probe",
		"work --catalog /private", "work --config /private", "work --plan", "work short",
		"work removal extra", "work discard", "work --reconciled " + strings.Repeat("b", 64),
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		cases = append(cases, "work", "work removal")
	}
	for _, tc := range cases {
		var out, diag bytes.Buffer
		code := execute(t.Context(), append(strings.Fields(tc), "--json"), &out, &diag)
		var failure struct {
			SchemaVersion int
			Error         struct{ Code string }
		}
		if code != 1 || json.Unmarshal(out.Bytes(), &failure) != nil || failure.SchemaVersion != 1 ||
			failure.Error.Code != "operation.failed" || diag.Len() != 0 || strings.Contains(out.String(), "should-not-open") {
			t.Fatalf("%s: %d %q %q", tc, code, out.String(), diag.String())
		}
	}
}

func startGuideTask(t *testing.T, g *guide, command string, workstation bool) int {
	t.Helper()
	o, err := parse(strings.Fields(command))
	if err != nil {
		t.Fatalf("cannot parse %q: %v", command, err)
	}
	return g.startTask(o, workstation)
}

func TestDeferralShowsResumeCommand(t *testing.T) {
	for _, width := range []int{44, 80} {
		for _, answer := range []string{"\n", "No\n"} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(answer)), p: p, diag: p, fresh: func() error { return nil }}
			if code := g.directReview(testPlan()); code != 0 {
				t.Fatal(code, out.String())
			}
			_, hint, ok := strings.Cut(out.String(), "Saved the review")
			if !ok || !strings.Contains(hint, "\nstacksmith resume\n") || strings.Contains(hint, "apply --plan") || strings.Contains(hint, "> ") {
				t.Fatalf("width=%d answer=%q: %s", width, answer, out.String())
			}
		}
	}
}

func TestResumeUsesListedIDAndCannotApplyBySelection(t *testing.T) {
	id := strings.Repeat("a", 64)
	item := control.WorkItem{ID: id, Host: "compute", Action: "update", Target: "cli", Status: "unused", Marker: "absent", Journal: "absent",
		Created: time.Now(), Expires: time.Now().Add(time.Minute)}
	for _, width := range []int{44, 80} {
		for _, tc := range []struct {
			input string
			want  []string
			code  int
		}{
			{"99\n1\n\n", []string{"work", "work " + id}, 0},
			{"1\ndetails\n\n", []string{"work", "work " + id}, 0},
			{"1\ntypo\ndetails\n\n", []string{"work", "work " + id}, 0},
			{"r\nb\nq\n0\n-1\n01\n+1\n\n", []string{"work"}, 0},
			{"\n", []string{"work"}, 0},
			{"1", []string{"work"}, 1},
			{"1\n", []string{"work", "work " + id}, 1},
		} {
			var out, diag bytes.Buffer
			var calls []string
			g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.input)), p: printer{out: &out, width: width, ascii: true}, diag: printer{out: &diag, width: width}}
			g.fresh = func() error { return nil }
			g.run = func(_ context.Context, o options) (any, int, error) {
				call := strings.Join(o.args, " ")
				calls = append(calls, call)
				x := item
				switch call {
				case "work":
				case "work " + id:
					x.Impact = &plan.Impact{Changes: []string{"Original impact"}, Recovery: "Preserve the original files"}
				default:
					t.Fatalf("unexpected action while reading saved work: %v", o)
				}
				return control.WorkReport{SchemaVersion: 1, Host: "compute", State: "present", Items: []control.WorkItem{x}}, 0, nil
			}
			if code := startGuideTask(t, &g, "resume", false); code != tc.code || !slices.Equal(calls, tc.want) {
				t.Fatalf("%q: exit %d calls %v, wanted %v, %s", tc.input, code, calls, tc.want, out.String())
			}
			text := out.String()
			if strings.Count(text, "compute: Saved work") != 1 || !strings.Contains(text, "Enter a record number") ||
				!strings.Contains(text, "Ready to review") || strings.Contains(text, "Saved work (read only)") {
				t.Fatal("resume must identify the host and explain how to open a record", text)
			}
			if strings.Contains(text, "\n"+id+"\n") != strings.Contains(tc.input, "details") || strings.Contains(text, "apply --plan") || strings.Contains(text, "Decision") ||
				strings.Count(text, "Type details for the saved review.") > 1 ||
				strings.Contains(text, "Type details for the saved review.") != slices.Contains(tc.want, "work "+id) ||
				strings.Contains(text, "Original impact") != strings.Contains(tc.input, "details") {
				t.Fatal(text)
			}
		}
	}
}

func TestResumeVerboseIncludesOlderWorkInOneReport(t *testing.T) {
	recent := savedItem(testPlan())
	recent.Action, recent.Target = "update", ""
	older := recent
	older.ID, older.Status, older.Expires = strings.Repeat("a", 64), "expired", recent.Created.Add(-24*time.Hour)
	for _, command := range []string{"resume", "resume --verbose"} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "\n")
		all := command == "resume --verbose"
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"work"}) || o.verbose != all {
				t.Fatal(o)
			}
			if all {
				return savedList(recent, older), 0, nil
			}
			x := savedList(recent)
			x.Omitted = 1
			return x, 0, nil
		}
		if code := startGuideTask(t, g, command, false); code != 0 {
			t.Fatal(code, out.String())
		}
		text := out.String()
		if strings.Contains(text, recent.ID) || strings.Count(text, "> ") != 1 ||
			!strings.Contains(text, "routine service update") || strings.Contains(text, older.ID) ||
			strings.Contains(text, "2. ") != all || strings.Contains(text, "expired") != all ||
			strings.Contains(text, recent.Created.UTC().Format("15:04:05")) != all ||
			strings.Contains(text, "Approval expiry") != all || strings.Contains(text, "resume --verbose") == all {
			t.Fatal(command, text)
		}
	}
}

func TestWorkEvidenceIsAvailableWithoutInvitingUnsafeActions(t *testing.T) {
	_, x := stableReviewFixture(t)
	item := savedItem(x)
	item.Explanation = "Apply rechecks the host, executable and inputs. If any have changed, review a fresh plan."
	for _, width := range []int{20, 44, 80} {
		for _, state := range []string{"ready", "foreign", "blocked", "started", "missing plan", "failed", "applied", "discarded", "uncertain"} {
			record := savedList(item)
			current := &record.Items[0]
			switch state {
			case "foreign":
				current.Host = "old-host"
			case "blocked":
				record.Unavailable = []string{"Journal unavailable"}
			case "started":
				current.Marker, current.Journal = "present", "started"
			case "missing plan":
				current.Impact = nil
			case "ready":
			default:
				current.Status, current.Explanation = state, ""
			}
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			p.render(record, options{args: []string{"work", item.ID}}, 0)
			text := strings.Join(strings.Fields(out.String()), " ")
			outcome, _, original := strings.Cut(text, "Original plan")
			review := current.Status == "unused"
			if strings.Contains(text, item.ID) != (review || state == "failed" || state == "uncertain") ||
				strings.Contains(text, "Journal: absent") || strings.Contains(text, "apply --plan") ||
				original != (review && state != "missing plan") ||
				strings.Contains(text, "work discard "+item.ID) != (state == "ready") ||
				strings.Contains(text, "stacksmith resume") != (state == "ready") ||
				strings.Contains(outcome, "sudo stacksmith-recover") != (state == "failed" || state == "uncertain") ||
				strings.Contains(outcome, "stacksmith -v") != (state == "applied") {
				t.Fatal(state, out.String())
			}
			out.Reset()
			p.render(record, options{args: []string{"work", item.ID}, verbose: true}, 0)
			full := strings.Join(strings.Fields(out.String()), " ")
			if !strings.Contains(full, item.ID) || strings.Contains(full, "Original plan") != (state != "missing plan") ||
				strings.Contains(full, "Journal: started") != (state == "started") || strings.Contains(full, "apply --plan") {
				t.Fatal(state, out.String())
			}
		}
	}
}

func TestReviewShowsOneOfflineCheckAndRetainsTheEvidence(t *testing.T) {
	pin := strings.Repeat("a", 40)
	const prefix = "Other saved changes will need a new review.\nFor a private copy before updating\nsudo stacksmith-recover export\n"
	const restore = "\nsudo stacksmith-recover\nRollback restores the executable only."
	for _, candidate := range []bool{false, true} {
		label := "Check offline after a disconnect"
		if candidate {
			label = "Check even if the candidate cannot start"
		}
		impact := plan.Impact{
			Changes:  []string{"First effect", "After a disconnect, check this host offline", "sudo stacksmith-recover", "Source commit", pin, "Last effect"},
			Recovery: prefix + label + restore,
		}
		original := plan.Digest(impact)
		item := control.WorkItem{ID: strings.Repeat("b", 64), Action: "update", Target: "cli", Candidate: candidate,
			Host: "cedar", Tag: "v1.2.3", Source: plan.Request{Commit: pin}, Impact: &impact}
		for _, width := range []int{20, 44, 80} {
			for _, status := range []string{"unused", "failed", "uncertain", "applied"} {
				item.Status = status
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				p.workReport(savedList(item), true, true)
				report := out.String()
				before, _, _ := strings.Cut(report, "Original plan")
				flat := strings.Join(strings.Fields(report), " ")
				if strings.Count(report, "\nsudo stacksmith-recover\n") != 1 || strings.Count(report, pin) != 1 ||
					strings.Contains(before, "sudo stacksmith-recover") != (status == "failed" || status == "uncertain") ||
					!strings.Contains(report, "\nsudo stacksmith-recover export\n") || !strings.Contains(flat, "Other saved changes") ||
					!strings.Contains(flat, "Rollback restores the executable only.") || !strings.Contains(flat, "First effect") ||
					!strings.Contains(flat, "Last effect") || plan.Digest(impact) != original {
					t.Fatal(status, width, report)
				}
			}
		}
		out := cliRecoveryAdvice(impact, false)
		if !strings.Contains(out.Recovery, "disconnect") || strings.Contains(out.Recovery, "candidate cannot start") != candidate {
			t.Fatal(out)
		}
		impact.Recovery = "An earlier recovery procedure"
		if plan.Digest(cliRecoveryAdvice(impact, true)) != plan.Digest(impact) {
			t.Fatal("unknown procedure was altered")
		}
	}
}

func TestSavedWorkKeepsUncertainOutcomesAndReleaseChoicesVisible(t *testing.T) {
	record := func(id, status string) control.WorkItem {
		return control.WorkItem{ID: strings.Repeat(id, 64), Host: "cedar", Action: "update", Target: "cli",
			Status: status, Tag: "v1.2.4", Created: time.Date(2026, 12, 25, 0, 3, 8, 0, time.UTC)}
	}
	pinned, stable, trial := record("a", "unused"), record("b", "unused"), record("c", "unused")
	stable.PublishedStable, trial.Candidate = true, true
	failed, uncertain := record("d", "failed"), record("e", "uncertain")
	failed.Explanation = "A failed operation may have changed the host."
	uncertain.Explanation = "Consumed marker without a final receipt."
	uncertain.Created, uncertain.Host = time.Time{}, "old-host"
	completed, expired := record("f", "applied"), record("1", "expired")
	completed.Created = pinned.Created.Add(-time.Hour)
	expired.Created = completed.Created.Add(-time.Minute)
	x := savedList(pinned, stable, trial, failed, completed, expired, uncertain)
	x.Omitted = 2
	x.Unavailable = []string{"Pending write"}
	before, _ := json.Marshal(x)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			p := printer{out: &out, ascii: true, width: width}
			p.render(x, options{args: []string{"work"}, verbose: verbose}, 2)
			screen := strings.Join(strings.Fields(out.String()), " ")
			for _, part := range []string{"Pending write", "pinned CLI update v1.2.4", "stable CLI update v1.2.4", "CLI candidate v1.2.4",
				"failed", failed.Explanation, "uncertain", "old-host", "This review was used. No final receipt.", "Do not replay", "2 older records omitted",
				"/var/lib/stacksmith/operations.jsonl", "sudo stacksmith work --verbose"} {
				if !strings.Contains(screen, part) {
					t.Fatalf("missing %q at %d columns: %s", part, width, out.String())
				}
			}
			for _, item := range x.Items {
				wantID := verbose || item.Status != "applied" && item.Status != "expired"
				if strings.Contains(out.String(), "\n"+item.ID+"\n") != wantID {
					t.Fatal(item.Status, out.String())
				}
			}
			if !verbose && (strings.Count(screen, "Saved 25 Dec 2026 UTC") != 1 ||
				strings.Count(screen, "Saved 24 Dec 2026 UTC") != 1 || !strings.Contains(screen, "23:03 applied") ||
				!strings.Contains(screen, "Saved time unknown")) {
				t.Fatal(out.String())
			}
			if after, _ := json.Marshal(x); !bytes.Equal(before, after) || strings.Contains(screen, "apply --plan") || strings.Contains(out.String(), "> ") {
				t.Fatal("read-only report changed scope or evidence", out.String())
			}
		}
	}
}

func TestSharedCatalogueKeepsEachChoiceAndItsEvidence(t *testing.T) {
	when := time.Date(2026, 12, 25, 0, 0, 0, 240000000, time.UTC)
	const reason = "Another operation superseded this review. Check the latest outcome before starting again."
	const root = "/srv/team apps"
	var records []control.WorkItem
	for i := range 12 {
		item := control.WorkItem{Host: "cedar", Action: "prepare", Target: "notes", ID: plan.Digest(i),
			Created: when.Add(-time.Duration(i) * time.Millisecond), Status: "superseded", Explanation: reason,
			Source: plan.Request{Catalogs: []string{root}}}
		if i < 2 {
			item.Status, item.Explanation = "unused", ""
		}
		if i >= 10 {
			item.Source.Catalogs = []string{root, "/srv/old"}
		}
		records = append(records, item)
	}
	x := savedList(records...)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			g := simulatedTask(t, &out, "view 6\n\n")
			g.p.width, g.defaults.verbose = width, verbose
			g.run = func(_ context.Context, o options) (any, int, error) {
				item := records[5]
				if !slices.Equal(o.args, []string{"work", item.ID}) {
					t.Fatal("number lost its original record", o)
				}
				item.Catalogs = item.Source.Catalogs
				item.Impact = &plan.Impact{Changes: []string{"Original effect"}}
				return savedList(item), 0, nil
			}
			if err := g.chooseWork(x); err != nil {
				t.Fatal(err)
			}
			summary, detail, ok := strings.Cut(out.String(), "> ")
			plain := strings.Join(strings.Fields(summary), " ")
			copies := 10
			if !verbose {
				copies = 2
				if !strings.Contains(plain, "3-10. superseded") || !strings.Contains(plain, "11-12. superseded") ||
					width >= 44 && rowsUsed(summary, width) > 23 {
					t.Fatal("retired copies filled the screen", summary)
				}
			}
			if !ok || strings.Count(summary, "\n"+root+"\n") != 3 || strings.Count(summary, "\n/srv/old\n") != 1 ||
				!strings.Contains(plain, "records 1 to 2") || !strings.Contains(plain, "records 3 to 10") ||
				!strings.Contains(plain, "records 11 to 12") || strings.Count(plain, "superseded") != copies ||
				strings.Contains(summary, "Another operation") || width >= 44 && rowsUsed(summary, width) > 31 {
				t.Fatal(summary)
			}
			for _, item := range records {
				if strings.Contains(summary, item.ID) || (verbose || item.Status != "superseded") && !strings.Contains(summary, item.Created.Format("15:04:05.999")) {
					t.Fatal("ambiguous or private choice", summary)
				}
			}
			if !strings.Contains(detail, records[5].ID) || !strings.Contains(detail, "Original effect") ||
				!strings.Contains(strings.Join(strings.Fields(detail), " "), reason) || strings.Contains(detail, "Recheck on") {
				t.Fatal(detail)
			}
			out.Reset()
			p := printer{width: width, out: &out, ascii: true}
			p.render(x, options{args: []string{"work"}, verbose: verbose}, 0)
			if strings.Count(out.String(), "\n"+root+"\n") != 3 || strings.Contains(out.String(), "Another operation") ||
				strings.Contains(out.String(), records[5].ID) != verbose {
				t.Fatal(out.String())
			}
		}
	}
}
