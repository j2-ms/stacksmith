package control

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestWorkDetailRecognizesOtherInterruptionsWithoutChangingItsStatus(t *testing.T) {
	empty := journalRecord{}
	started := journalRecord{start: &Receipt{Status: "started"}}
	finished := journalRecord{start: started.start, final: &Receipt{Status: "failed"}}
	for _, tc := range []struct {
		files workFiles
		entry journalRecord
		want  bool
	}{
		{workFiles{plan: true}, empty, false},
		{workFiles{plan: true, discarded: true}, empty, false},
		{workFiles{plan: true, used: true}, finished, false},
		{workFiles{plan: true, used: true}, empty, true},
		{workFiles{plan: true, used: true}, started, true},
		{workFiles{plan: true}, finished, true},
		{workFiles{}, finished, true},
		{workFiles{plan: true, used: true, discarded: true}, finished, true},
		{workFiles{plan: true}, journalRecord{conflict: true}, true},
	} {
		if tc.files.incomplete(tc.entry) != tc.want {
			t.Fatal(tc)
		}
	}
	report := WorkReport{Host: "cedar", Items: []WorkItem{{Status: "unused"}}}
	before := line(t, report)
	report.OtherWorkIncomplete = true
	if report.Incomplete() || line(t, report) != before {
		t.Fatal("other work affected the selected status or JSON")
	}
}

func TestCompetingReviewsFollowOperationsNotTheClock(t *testing.T) {
	created := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	s := discovery.Snapshot{Host: "cedar"}
	for _, tc := range []struct {
		draft, other scope
		replaced     bool
	}{
		{scope{"join", "server.example"}, scope{"init", "combined"}, true},
		{scope{"prepare", "one"}, scope{"prepare", "one"}, true},
		{scope{"prepare", "one"}, scope{"prepare", "two"}, false},
		{scope{"restore", "app@one"}, scope{"recover", "app@two"}, true},
		{scope{"upgrade", ""}, scope{"maintenance", "agent-v2.99.2"}, true},
		{scope{"update", "server"}, scope{"update", "cli"}, true},
		{scope{"update", "cli"}, scope{"uninstall", "cli"}, true},
		{scope{"backup", "app"}, scope{"uninstall", "services"}, true},
		{scope{"backup", "app"}, scope{"backup", "portainer"}, false},
	} {
		r := plan.Request{Action: tc.draft.action, Target: tc.draft.target}
		p := plan.New(created, r, s, "same after rollback", plan.Impact{})
		start := Receipt{SchemaVersion: 1, ID: plan.Digest([]string{tc.other.action, tc.other.target}), Host: s.Host, Action: tc.other.action, Target: tc.other.target, Status: "started", Time: created.Add(-time.Hour)}
		end := start
		end.Status = "failed"
		for _, journal := range []string{line(t, start), line(t, start) + line(t, end)} {
			records, err := scanJournal(t.Context(), strings.NewReader(journal), "")
			if err != nil {
				t.Fatal(err)
			}
			ops := operationsByScope(records)
			current := ops.bind(p)
			item := WorkItem{Action: r.Action, Target: r.Target, Status: "unused"}
			ops.classify(&item)
			if (p.Verify(created.Add(30*time.Hour), p.ID, current) != nil) != tc.replaced || (item.Status == "superseded") != tc.replaced {
				t.Fatal(tc, item)
			}
			item.Status, item.history = "unused", current.History
			ops.classify(&item)
			if item.Status != "unused" || current.Verify(created.Add(48*time.Hour), current.ID, ops.bind(p)) != nil {
				t.Fatal("new review of the current state rejected")
			}
		}
	}
}

func TestDiscardCannotConcealAnAttempt(t *testing.T) {
	now := time.Now().UTC()
	p := plan.New(now, plan.Request{Action: "backup", Target: "app"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
	start := Receipt{SchemaVersion: 1, Action: p.Request.Action, Target: p.Request.Target, Host: p.Host, ID: p.ID, Status: "started", Time: now.Add(36 * time.Hour)}
	if !start.matches(p) {
		t.Fatal("valid overnight marker rejected")
	}
	for _, tc := range []struct{ discard, marker, journal, want string }{
		{"", "", "", "unused"},
		{p.ID + "\n", "", "", "discarded"},
		{"wrong\n", "", "", "uncertain"},
		{p.ID + "\n", line(t, start), "", "uncertain"},
		{p.ID + "\n", "", line(t, start), "uncertain"},
		{p.ID + "\n", line(t, start), line(t, start), "uncertain"},
	} {
		records, err := scanJournal(t.Context(), strings.NewReader(tc.journal), "")
		item, interrupted := inspectItem(p.ID, records[p.ID], err == nil, now.Add(40*time.Hour), true, func(path string) ([]byte, error) {
			if strings.HasSuffix(path, ".json") {
				return json.Marshal(p)
			}
			if strings.HasSuffix(path, ".used") && tc.marker != "" {
				return []byte(tc.marker), nil
			}
			if path == discarded(p.ID) && tc.discard != "" {
				return []byte(tc.discard), nil
			}
			return nil, os.ErrNotExist
		})
		if item.Status != tc.want || interrupted != nil {
			t.Fatal(tc, item)
		}
	}
}
