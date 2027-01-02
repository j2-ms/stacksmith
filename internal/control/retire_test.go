package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

func savedWork() (plan.Plan, Receipt) {
	p := plan.New(time.Date(2026, 12, 25, 15, 4, 0, 0, time.UTC),
		plan.Request{Action: "uninstall", Target: "cli"}, discovery.Snapshot{Host: "compute"}, nil, plan.Impact{Recovery: "Retain state"})
	// Use a genuine pre-migration document for the legacy evidence table.
	p.SchemaVersion, p.Expires, p.ID = 1, p.Created.Add(plan.Lifetime), ""
	p.ID = plan.Digest(p)
	return p, Receipt{SchemaVersion: 1, ID: p.ID, Action: p.Request.Action, Target: p.Request.Target, Host: p.Host, Status: "started", Time: p.Created.Add(time.Minute)}
}

func line(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func TestWorkEvidence(t *testing.T) {
	p, r := savedWork()
	saved := line(t, p)
	start := line(t, r)
	r.Time = r.Time.Add(time.Minute)
	r.Status = "applied"
	finish := line(t, r)
	r.Status = "failed"
	failed := line(t, r)
	other := strings.Replace(start, "compute", "other", 1)
	batch := `{"action":"rollout","progress":{"schemaVersion":1,"status":"complete"}}` + "\n"

	for _, tc := range []struct {
		name, saved, marker, journal string
		now                          time.Time
		status                       string
		reviewable                   bool
	}{
		{"deferred", saved, "", "", p.Created, "unused", false},
		{"expired", saved, "", batch, p.Expires, "expired", false},
		{"future", saved, "", "", p.Created.Add(-1), "uncertain", false},
		{"applied", saved, start, start + finish, p.Expires, "applied", false},
		{"failed", saved, start, start + batch + failed, p.Expires, "failed", false},
		{"marker only", saved, start, "", p.Expires, "uncertain", true},
		{"missing receipt", saved, start, start + batch, p.Created, "uncertain", true},
		{"no plan", "", start, start + finish, p.Created, "uncertain", false},
		{"changed plan", strings.Replace(saved, "compute", "other", 1), start, start + finish, p.Created, "uncertain", false},
		{"missing marker", saved, "", start + finish, p.Created, "uncertain", false},
		{"malformed marker", saved, "{}", start + finish, p.Created, "uncertain", false},
		{"wrong marker host", saved, other, start + finish, p.Created, "uncertain", false},
		{"wrong marker status", saved, finish, "", p.Created, "uncertain", false},
		{"conflicting start", saved, start, other, p.Created, "uncertain", false},
		{"conflicting start time", saved, start, strings.Replace(start, "15:05", "15:06", 1), p.Created, "uncertain", false},
		{"conflicting start action", saved, start, strings.Replace(start, "uninstall", "update", 1), p.Created, "uncertain", false},
		{"conflicting final", saved, start, start + strings.Replace(finish, "compute", "other", 1), p.Created, "uncertain", false},
		{"conflicting final action", saved, start, start + strings.Replace(finish, "uninstall", "restore", 1), p.Created, "uncertain", false},
		{"marker but no start", saved, start, finish, p.Created, "uncertain", false},
		{"duplicate start", saved, start, start + start + finish, p.Created, "uncertain", false},
		{"duplicate receipt", saved, start, start + finish + finish, p.Created, "uncertain", false},
		{"invalid status", saved, start, start + strings.Replace(finish, "applied", "bad", 1), p.Created, "uncertain", false},
		{"torn receipt", saved, start, start + strings.TrimSpace(finish), p.Created, "uncertain", false},
		{"malformed journal", saved, "", "{}\n", p.Created, "uncertain", false},
		{"malformed rollout", saved, "", `{"action":"rollout"}` + "\n", p.Created, "uncertain", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(path string) ([]byte, error) {
				data := map[string]string{plans + "/" + p.ID + ".json": tc.saved, plans + "/" + p.ID + ".used": tc.marker}[path]
				if data == "" {
					return nil, os.ErrNotExist
				}
				return []byte(data), nil
			}
			records, err := scanJournal(t.Context(), strings.NewReader(tc.journal), "")
			for _, detail := range []bool{false, true} {
				item, interrupted := inspectItem(p.ID, records[p.ID], err == nil, tc.now, detail, read)
				if item.Status != tc.status || (interrupted != nil) != tc.reviewable {
					t.Fatalf("item %+v, interrupted %v, journal error %v", item, interrupted, err)
				}
				if tc.saved == saved && ((item.Impact != nil) != detail || item.Host != p.Host || !item.Expires.Equal(p.Expires)) {
					t.Fatal("lost original scope or exposed impact in summary", item)
				}
				if tc.status == "failed" && !strings.Contains(item.Explanation, "may have changed") {
					t.Fatal("failure implied no change", item)
				}
				if tc.status == "unused" && (!strings.Contains(item.Explanation, "Apply rechecks the host, executable and inputs") ||
					!strings.Contains(item.Explanation, "If any have changed, review a fresh plan")) {
					t.Fatal("unused plan did not explain the recheck", item)
				}
				if tc.status == "uncertain" && item.Explanation == "" {
					t.Fatal("no reason for uncertainty")
				}
			}
		})
	}
}

func TestSavedCLISelectionStaysOutOfWorkJSON(t *testing.T) {
	for _, request := range []plan.Request{
		{Action: "update", Target: "cli", Tag: "v1.2.3", PublishedStable: true},
		{Action: "update", Target: "cli", Tag: "v1.2.4", Candidate: true},
		{Action: "update", Target: "cli", Tag: "v1.2.2", Commit: strings.Repeat("b", 40)},
	} {
		x := plan.New(time.Now(), request, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
		for _, detail := range []bool{false, true} {
			item, _ := inspectItem(x.ID, journalRecord{}, true, x.Created, detail, func(path string) ([]byte, error) {
				if path == plans+"/"+x.ID+".json" {
					return []byte(line(t, x)), nil
				}
				return nil, os.ErrNotExist
			})
			if item.Status != "unused" || item.Tag != request.Tag || item.Candidate != request.Candidate || item.PublishedStable != request.PublishedStable {
				t.Fatal(item)
			}
			raw := line(t, item)
			item.Tag, item.Candidate, item.PublishedStable = "", false, false
			if raw != line(t, item) {
				t.Fatal("display fields changed the work report", raw)
			}
		}
	}
}

func TestLongJournal(t *testing.T) {
	line := `{"action":"rollout","progress":{"schemaVersion":1,"status":"complete","verified":["` + strings.Repeat("a", 1<<16) + `"]}}` + "\n"
	if _, err := scanJournal(t.Context(), strings.NewReader(strings.Repeat(line, 128)), ""); err != nil {
		t.Fatal(err)
	}
}

func TestRemovalChecksKeepEveryBlocker(t *testing.T) {
	p, r := savedWork()
	current, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	h := history{
		WorkReport: WorkReport{Items: []WorkItem{
			{ID: current, Status: "unused", Expires: p.Expires},
			{ID: other, Status: "unused", Expires: p.Expires},
			{ID: p.ID, Status: "uncertain"},
			{ID: strings.Repeat("c", 64), Status: "uncertain", Explanation: "Conflicting records."},
			{Status: "expired"}, {Status: "failed"}, {Status: "applied"},
		}, Unavailable: []string{"unfinished write"}},
		interrupted: map[string]Receipt{p.ID: r},
	}
	checks := h.blockers(nil)
	if len(checks.Blockers) != 1 || len(checks.Unavailable) != 2 || checks.Err() == nil {
		t.Fatal(checks)
	}
	// Ordinary unused previews never block removal. An interruption still needs reconciliation.
	checks = h.blockers(h.interrupted)
	if len(checks.Blockers) != 0 || len(checks.Unavailable) != 2 {
		t.Fatal(checks)
	}
}

func TestRolloutsGuardUpdatesAndRetirement(t *testing.T) {
	agent := WorkItem{Action: "maintenance", Target: "agent-v2.99.2", Status: "unused"}
	for _, tc := range []struct {
		name, progress, want string
		items                []WorkItem
	}{
		{"ordinary previews", "", "", []WorkItem{{Action: "maintenance", Target: "update", Status: "unused"}, {Action: "update", Target: "cli", Status: "unused"}}},
		{"unused Agent review", "", "work discard ID", []WorkItem{agent}},
		{"withdrawn batch still has an Agent review", `{"schemaVersion":1,"status":"discarded"}`, "work discard ID", []WorkItem{agent}},
		{"approval", `{"schemaVersion":1,"status":"approval-required"}`, "rollout discard:ID", nil},
		{"lost reply", `{"schemaVersion":1,"status":"verification-required","pending":"cedar"}`, "pending verification", nil},
		{"between batches", `{"schemaVersion":1,"status":"verified"}`, "stop between verified batches with rollout discard:ID", nil},
		{"unconfirmed", `{"schemaVersion":1,"status":"verified","pending":"cedar"}`, "pending verification", nil},
		{"damaged", "{", "cannot read rollout", nil},
		{"pending after discard", `{"schemaVersion":1,"status":"discarded","pending":"cedar"}`, "cannot read rollout progress", nil},
		{"finished", `{"schemaVersion":1,"status":"complete"}`, "", nil},
		{"withdrawn", `{"schemaVersion":1,"status":"discarded"}`, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := history{WorkReport: WorkReport{State: "present", Items: tc.items}}
			read := func(path string) ([]byte, error) {
				if path != state.Home+"/rollout.json" {
					t.Fatal("unexpected read", path)
				}
				if tc.progress == "" {
					return nil, os.ErrNotExist
				}
				return []byte(tc.progress), nil
			}
			check := func(err error) {
				t.Helper()
				if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("want %q, got %v", tc.want, err)
				}
			}
			// CLI-only, service retirement and erasure share these checks.
			removal := h.blockers(nil)
			checkRollout(&removal, read)
			check(removal.Err())
			for _, r := range []plan.Request{
				{Action: "update", Target: "cli", PublishedStable: true},
				{Action: "update", Target: "cli", Candidate: true},
				{Action: "update", Target: "cli", Tag: "v1.2.3"},
				{Action: "upgrade"},
				{Action: "update"},
				{Action: "update", Target: "server"},
				{Action: "maintenance", Target: "update"},
				{Action: "maintenance", Target: "update-server"},
				{Action: "maintenance", Target: "enable"},
			} {
				got := h.checkUpdate(r, read)
				check(got)
				if got != nil {
					blocked, ok := errors.AsType[*cliupdate.WorkBlockers](got)
					if !ok || !slices.Equal(blocked.Reasons, slices.Concat(removal.Blockers, removal.Unavailable)) || got.Error() != removal.Err().Error() {
						t.Fatalf("lost rollout findings for %v: %v", r, got)
					}
				}
			}
		})
	}
}

func TestRolloutBlockersPreserveJoinedDiagnostics(t *testing.T) {
	h := history{WorkReport: WorkReport{Items: []WorkItem{{Action: "maintenance", Target: "agent-v2.99.2", Status: "unused"}}}}
	checks := h.blockers(nil)
	checkRollout(&checks, func(string) ([]byte, error) { return nil, errors.New("private coordinator record") })
	if !slices.Equal(checks.Blockers, []string{OpenAgentReview}) || !slices.Equal(checks.Unavailable, []string{UnreadableRollout}) {
		t.Fatal(checks)
	}
	historyErr := checks.Err()
	filter := progress.Failure("filter socket present")
	jobs := cliupdate.RemovalChecks{Blockers: []string{"cron caller", "systemd caller"}}.Err()
	for _, installation := range []error{nil, filter, jobs, errors.New("private installation record")} {
		err := removalErrors(historyErr, installation)
		want := []string{OpenAgentReview, UnreadableRollout}
		if installation == filter {
			want = append(want, filter.Error())
		} else if installation == jobs {
			want = append(want, "cron caller", "systemd caller")
		}
		blocked, ok := errors.AsType[*cliupdate.WorkBlockers](err)
		if !ok || !slices.Equal(blocked.Reasons, want) {
			t.Fatalf("human findings: %v, want %q", blocked, want)
		}
		if err.Error() != errors.Join(historyErr, installation).Error() || !errors.Is(err, historyErr) ||
			!errors.Is(err, progress.Failure(strings.Join([]string{OpenAgentReview, UnreadableRollout}, ". "))) ||
			installation != nil && !errors.Is(err, installation) {
			t.Fatalf("changed error or lost cause: %v", err)
		}
	}
	if removalErrors(nil, nil) != nil || !errors.Is(removalErrors(nil, filter), filter) {
		t.Fatal("changed installation-only result")
	}
}

func TestRepeatedCallersAtFinalRemovalCheck(t *testing.T) {
	checks := cliupdate.RemovalChecks{Blockers: []string{"cron caller", "systemd caller", "cron caller"}}
	failure := applyFailure(Receipt{Action: "uninstall", Target: "all", StoppedBefore: "unlink"}, checks.Err())
	if strings.Count(failure.Error(), "cron caller") != 2 || strings.Count(failure.Detail(), "cron caller") != 1 ||
		!strings.Contains(failure.Detail(), "systemd caller") || !strings.Contains(failure.Detail(), retainedAfterRetirement) ||
		!strings.Contains(failure.Detail(), stopExplanation("unlink")) {
		t.Fatal(failure.Error(), failure.Detail())
	}
}

func TestRolloutGuardDistinguishesAnInterruptedCLIUpdate(t *testing.T) {
	absent := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	stable := plan.Request{Action: "update", Target: "cli", PublishedStable: true}
	trial := plan.Request{Action: "update", Target: "cli", Candidate: true}
	h := history{WorkReport: WorkReport{State: "present", Items: []WorkItem{{Action: "update", Target: "cli", Status: "uncertain"}}}}
	if h.checkUpdate(stable, absent) != nil || h.checkUpdate(trial, absent) == nil || h.checkUpdate(plan.Request{Action: "upgrade"}, absent) == nil {
		t.Fatal("lost the distinction between recovering the CLI and starting a trial or service upgrade")
	}
	h.Items[0] = WorkItem{Action: "maintenance", Target: "agent-v2.99.2", Status: "uncertain"}
	if h.checkUpdate(stable, absent) == nil || h.blockers(nil).Clear() {
		t.Fatal("interrupted Agent change did not block replacement and removal")
	}
	for _, status := range []string{"discarded", "superseded", "expired", "applied"} {
		h.Items[0].Status = status
		if h.checkUpdate(stable, absent) != nil || !h.blockers(nil).Clear() {
			t.Fatal("inactive Agent review stranded the CLI", status)
		}
	}
}

func TestUpdateMarkerMatchesTheSavedBackup(t *testing.T) {
	c := cliupdate.Change{Before: strings.Repeat("c", 64), Tag: "v0.2.0", Commit: strings.Repeat("a", 40)}
	p := plan.New(time.Now(), plan.Request{Action: "update", Target: "cli", Tag: c.Tag, Commit: c.Commit}, discovery.Snapshot{Host: "compute"}, nil, c.Impact())
	marker := Receipt{SchemaVersion: 1, Host: p.Host, Action: "update", Target: "cli", Tag: c.Tag, Commit: c.Commit, Previous: c.Previous(), Time: p.Created.Add(time.Minute)}
	if !marker.matches(p) {
		t.Fatal("valid backup refused")
	}
	for _, previous := range []string{"", "/tmp/private", c.Previous() + ".other", strings.Replace(c.Previous(), c.Before, strings.Repeat("a", 64), 1)} {
		marker.Previous = previous
		if marker.matches(p) {
			t.Fatalf("accepted %q", previous)
		}
	}
}

func TestRecentWorkRetainsOldUnfinishedRecords(t *testing.T) {
	r := WorkReport{}
	for range 12 {
		r.Items = append(r.Items, WorkItem{Status: "applied"})
	}
	r.Items = append(r.Items, WorkItem{Status: "uncertain"}, WorkItem{Status: "unused"})
	r.recent()
	if r.Omitted != 2 || len(r.Items) != 12 || !r.Incomplete() || r.Items[11].Status != "unused" {
		t.Fatal(r)
	}
}

func TestApplyErrorIncludesDispatchBoundary(t *testing.T) {
	cause := errors.New("private audit diagnostic")
	for _, dispatched := range []bool{false, true} {
		err := &ApplyError{Host: "compute", Dispatched: dispatched, step: "Journal write failed", cause: cause}
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "private") ||
			!strings.Contains(err.Error(), journalPath) || !strings.Contains(err.Error(), "compute") ||
			strings.Contains(err.Error(), "may have changed") != dispatched || strings.Contains(err.Error(), "No host action") == dispatched {
			t.Fatal(err)
		}
	}
}

func TestFailureBeforeDispatchOrCLIChange(t *testing.T) {
	preflight := errors.Join(cliupdate.ErrBeforeChange, progress.Failure("Check the installation"))
	for _, tc := range []struct {
		name, action, target string
		cancel               bool
		cause                error
		point, want          string
	}{
		{"cancelled before run", "adopt", "maintenance", true, nil, "dispatch", "No host action started"},
		{"failed probe", "update", "cli", false, preflight, "rename", "recovery copy may exist"},
		{"late dependency", "uninstall", "cli", false, preflight, "unlink", "did not attempt to remove"},
		{"cancelled in service", "update", "server", false, context.Canceled, "", "may have changed"},
		{"directory sync", "update", "cli", false, progress.Failure("CLI replaced but directory sync failed"), "", "may have changed"},
		{"unlink attempted", "uninstall", "cli", false, os.ErrPermission, "", "may have changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			r := Receipt{Host: "compute", Action: tc.action, Target: tc.target, Status: "started"}
			ran := false
			err := r.dispatch(ctx, func() error { ran = true; return tc.cause })
			if err == nil || ran == tc.cancel || r.Status != "failed" || r.StoppedBefore != tc.point {
				t.Fatalf("ran=%v receipt=%+v err=%v", ran, r, err)
			}
			failure := applyFailure(r, err)
			if failure.Dispatched != ran || failure.StoppedBefore != tc.point ||
				!strings.Contains(failure.Error(), tc.want) || !strings.Contains(failure.Error(), "Do not replay") ||
				strings.Contains(failure.Error(), "may have changed") != (tc.point == "") {
				t.Fatal(failure)
			}
		})
	}
}

func TestWorkOnlyTrustsConsistentStops(t *testing.T) {
	p, r := savedWork()
	start := line(t, r)
	r.Status = "failed"
	r.Time = r.Time.Add(time.Minute)
	for _, tc := range []struct {
		location, point, status string
	}{
		{"final", "unlink", "failed"},
		{"final", "dispatch", "failed"},
		{"final", "rename", "uncertain"},
		{"final", "other", "uncertain"},
		{"marker", "unlink", "uncertain"},
		{"start", "unlink", "uncertain"},
		{"applied", "unlink", "uncertain"},
	} {
		final := r
		final.StoppedBefore = tc.point
		marker, journal := start, start+line(t, final)
		switch tc.location {
		case "marker":
			marker, journal = strings.Replace(start, "{", `{"stoppedBefore":"unlink",`, 1), ""
		case "start":
			journal = strings.Replace(start, "{", `{"stoppedBefore":"unlink",`, 1)
		case "applied":
			final.Status = "applied"
			journal = start + line(t, final)
		}
		records, err := scanJournal(t.Context(), strings.NewReader(journal), p.ID)
		item, interrupted := inspectItem(p.ID, records[p.ID], err == nil, p.Expires, true, func(path string) ([]byte, error) {
			if strings.HasSuffix(path, ".discarded") {
				return nil, os.ErrNotExist
			}
			if strings.HasSuffix(path, ".used") {
				return []byte(marker), nil
			}
			return json.Marshal(p)
		})
		if item.Status != tc.status || interrupted != nil ||
			tc.status == "uncertain" && item.StoppedBefore != "" ||
			tc.status == "failed" && (item.StoppedBefore != tc.point || !strings.Contains(item.Explanation, "Do not replay")) {
			t.Fatalf("%+v: %+v, interrupted %v", tc, item, interrupted)
		}
	}
}

func TestApplyFailureShowsOnlyCuratedDiagnostics(t *testing.T) {
	r := Receipt{Action: "update", Host: "compute"}
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{errors.New("private output\x1b[31m"), "Apply failed during update"},
		{&os.PathError{Op: "open", Path: "/private/staging", Err: os.ErrPermission}, "Apply failed during update"},
		{progress.Failure("CLI replaced but directory sync failed"), "directory sync failed"},
		{context.Canceled, "Interrupted during update"},
	} {
		err := applyFailure(r, tc.cause)
		if !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "Do not replay") {
			t.Fatal(err)
		}
	}
}

func TestJournalKeepsConflictsLocalAndChecksCancellation(t *testing.T) {
	p, marker := savedWork()
	start := line(t, marker)
	other := strings.Replace(start, p.ID, strings.Repeat("b", 64), 1)
	records, err := scanJournal(t.Context(), strings.NewReader(other+other+start), "")
	if err != nil || !records[strings.Repeat("b", 64)].conflict || records[p.ID].conflict {
		t.Fatal(records, err)
	}
	records, err = scanJournal(t.Context(), strings.NewReader(other+other+start), p.ID)
	if err != nil || len(records) != 1 || records[p.ID].start == nil {
		t.Fatal(records, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = scanJournal(ctx, strings.NewReader(start), ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInterruptedRemovalReviewAccountsForEveryReconciliation(t *testing.T) {
	p, marker := savedWork()
	h := removalHistory{Reviewed: map[string]Receipt{p.ID: marker}}
	impact := (cliupdate.Removal{Digest: strings.Repeat("b", 64)}).Impact()
	reviewed := h.reconciliation(impact, []string{p.ID})
	lines := strings.Join(reviewed.Review(), "\n")
	if strings.Count(lines, p.ID) != 1 || strings.Contains(lines, strings.Repeat("b", 64)) || !strings.Contains(lines, "independently") ||
		!strings.Contains(lines, "Interrupted uninstall cli on compute") || !strings.Contains(lines, "Hand off") {
		t.Fatal(lines)
	}
	if !strings.Contains(strings.Join(reviewed.Verification, " "), p.ID) || reviewed.Review() == nil {
		t.Fatal(reviewed)
	}
	reviewed.Verification = append(reviewed.Verification, "new risk")
	if reviewed.Review() != nil {
		t.Fatal("summary survived an unreviewed change")
	}
}

func TestMissingErasureReceiptKeepsOriginalFailure(t *testing.T) {
	err := applyFailure(Receipt{Action: "uninstall", Target: "purge"}, progress.Failure("Could not confirm container removal"))
	err.withRecordError(errors.New("private path"))
	for _, text := range []string{err.Error(), err.Detail()} {
		if strings.Contains(text, "private path") || !strings.Contains(text, "Could not confirm container removal") ||
			!strings.Contains(text, "independent removal receipt is unconfirmed") {
			t.Fatal(text)
		}
	}
}

func TestMissingErasureReceiptBeforeDispatch(t *testing.T) {
	err := applyFailure(Receipt{Action: "uninstall", Target: "purge", StoppedBefore: "dispatch"}, context.Canceled)
	if err.Detail() != "No host action started." {
		t.Fatal(err.Detail())
	}
	err.withRecordError(errors.New("private path"))
	for _, text := range []string{err.Error(), err.Detail()} {
		if strings.Contains(text, "private path") || !strings.Contains(text, "No host action started.") ||
			strings.Count(text, "independent removal receipt is unconfirmed") != 1 {
			t.Fatal(text)
		}
	}
}

func TestAfterRecoverySetupNeverPromisesAnUntouchedHost(t *testing.T) {
	cause := errors.New("sensitive path")
	for _, failure := range []*ApplyError{
		{Host: "cedar", step: "Could not confirm the journal start", preparedCLI: true, cause: cause},
		applyFailure(Receipt{Host: "cedar", Action: "update", Target: "cli", StoppedBefore: "dispatch"}, context.Canceled),
	} {
		for _, text := range []string{failure.Error(), failure.Detail()} {
			if !strings.Contains(text, "CLI replacement did not start") || !strings.Contains(text, "recovery tool or its records may have changed") ||
				strings.Contains(text, "No host action") || strings.Contains(text, "sensitive path") {
				t.Fatal(text)
			}
		}
	}
}

func TestReturningToInterruptedCLIPreparation(t *testing.T) {
	previous := "/usr/local/bin/stacksmith.previous-" + strings.Repeat("a", 64)
	p := plan.New(time.Now(), plan.Request{Action: "update", Target: "cli"}, discovery.Snapshot{Host: "cedar"}, nil,
		plan.Impact{Recovery: "Restore from " + previous})
	start := Receipt{SchemaVersion: 1, ID: p.ID, Action: "update", Target: "cli", Host: p.Host, Status: "started", Time: p.Created, Previous: previous}
	end := start
	end.Status, end.StoppedBefore = "failed", "dispatch"
	read := func(path string) ([]byte, error) {
		switch path {
		case plans + "/" + p.ID + ".json":
			return []byte(line(t, p)), nil
		case plans + "/" + p.ID + ".used":
			return []byte(line(t, start)), nil
		}
		return nil, os.ErrNotExist
	}
	item, _ := inspectItem(p.ID, journalRecord{start: &start, final: &end}, true, p.Created, true, read)
	if item.Status != "failed" || !strings.Contains(item.Explanation, beforeReplacement) || strings.Contains(item.Explanation, "No host action") {
		t.Fatal(item)
	}
}

func TestUpdateBindsOtherWorkWithoutReinterpretingEquivalentPreviews(t *testing.T) {
	c := cliupdate.Change{Current: "v1.2.3", Tag: "v1.2.4", Commit: strings.Repeat("a", 40), ReleaseID: "42",
		Before: strings.Repeat("b", 64), After: strings.Repeat("c", 64)}
	choice := WorkItem{ID: "selected", Status: "unused", Action: "update", Target: "cli", Tag: c.Tag, Source: plan.Request{Commit: c.Commit}}
	observe := func(items ...WorkItem) operation {
		h := history{WorkReport: WorkReport{State: "present", Items: append(items, choice)}}
		return h.replacement(c, choice.ID, t.Context())
	}
	fresh := observe()
	if fresh.inputs.(*replacement).otherWork || plan.Digest(fresh.impact) != plan.Digest(c.Impact()) {
		t.Fatal("counted the selection itself")
	}
	other := choice
	other.ID = "same-release"
	equivalent := observe(other)
	if !equivalent.inputs.(*replacement).otherWork || plan.Digest(equivalent.inputs) != plan.Digest(fresh.inputs) ||
		plan.Digest(equivalent.impact) != plan.Digest(fresh.impact) {
		t.Fatal("an equivalent preview needs a decision but cannot repoint or invalidate the selected ID")
	}
	p := plan.Plan{Request: plan.Request{Action: "update", Target: "cli", Tag: c.Tag, Commit: c.Commit, PublishedStable: true}, Impact: fresh.impact}
	// Neither fixture has the verified release payload. Only the second
	// also has evidence of another review. Never guess why a gate closed.
	if err := fresh.checkRoutineUpdate(t.Context(), p); err != plan.ErrChanged {
		t.Fatal("missing verification attributed to another task", err)
	}
	if err := equivalent.checkRoutineUpdate(t.Context(), p); !errors.Is(err, plan.ErrChanged) ||
		!strings.Contains(err.Error(), "other saved work") || !strings.HasSuffix(err.Error(), "\nsudo stacksmith work") {
		t.Fatal("missing handoff for another review", err)
	}
	other.Source.Commit = strings.Repeat("d", 40)
	app := WorkItem{ID: "unreportedId", Status: "unused", Action: "prepare", Target: "scanner"}
	uncertain := WorkItem{ID: "interrupted", Status: "uncertain", Action: "backup", Target: "portainer"}
	failed := WorkItem{ID: "unconfirmed", Status: "failed", Action: "uninstall", Target: "purge", finalOrder: 3}
	for _, w := range []WorkItem{other, app, uncertain, failed} {
		op := observe(w)
		lines := strings.Join(op.impact.Review(), " ")
		if !op.inputs.(*replacement).otherWork || plan.Digest(op.inputs) == plan.Digest(fresh.inputs) ||
			plan.Digest(op.impact) == plan.Digest(fresh.impact) || !strings.HasSuffix(op.impact.Recovery, c.Previous()) ||
			!strings.Contains(lines, "Services stay up") || strings.Contains(lines, w.ID) ||
			!strings.Contains(op.impact.Recovery, op.impact.Review()[0]) {
			t.Fatal(w, op.impact)
		}
	}
	both := observe(uncertain, app)
	if plan.Digest(both.inputs) != plan.Digest(observe(app, uncertain).inputs) || plan.Digest(both.inputs) == plan.Digest(observe(uncertain).inputs) {
		t.Fatal("bind the exact set of risks, independent of display order")
	}
	resolved := failed
	resolved.ID, resolved.Status, resolved.finalOrder = "resolved", "applied", 4
	if observe(failed, resolved).inputs.(*replacement).otherWork {
		t.Fatal("a later success already resolved the failed attempt")
	}
	resolved.finalOrder = 2
	if !observe(failed, resolved).inputs.(*replacement).otherWork {
		t.Fatal("an older success cannot resolve a later failure")
	}
}
