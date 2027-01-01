package plan

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestSavedIntentSurvivesTheNightButApprovalAlwaysRebuilds(t *testing.T) {
	created := time.Date(2026, 12, 25, 17, 0, 0, 1, time.UTC)
	later := created.Add(48 * time.Hour)
	r := Request{Action: "init", Target: "combined", Config: "/etc/custom file"}
	s := discovery.Snapshot{Host: "cedar"}
	p := New(created, r, s, "settings A", Impact{Changes: []string{"start services"}})
	raw, err := json.Marshal(p)
	var saved Plan
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.SchemaVersion != 2 || !saved.Expires.IsZero() || !strings.Contains(string(raw), "\"expires\":\"0001-01-01T00:00:00Z\"") || saved.Verify(later, p.ID, p) != nil {
		t.Fatal(string(raw), err)
	}
	for name, fresh := range map[string]Plan{
		"host":       New(created, r, discovery.Snapshot{Host: "other"}, "settings A", p.Impact),
		"inputs":     New(created, r, s, "settings B", p.Impact),
		"effects":    New(created, r, s, "settings A", Impact{BackupRequired: true}),
		"superseded": p.After(Digest("another start")),
		"task":       New(created, Request{Action: "init", Target: "server"}, s, "settings A", p.Impact),
	} {
		err := saved.Verify(later, p.ID, fresh)
		if !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if p.Current(created.Add(-1)) || p.After("bad").Matches(p.After("bad").ID) {
		t.Fatal("accepted a bad time or history")
	}
}

func TestOldIDsNeverAcquireTheNewLifetime(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	v2 := New(now, Request{Action: "update"}, discovery.Snapshot{Host: "cedar"}, nil, Impact{})
	v1 := v2
	v1.SchemaVersion, v1.Expires, v1.ID = 1, now.Add(Lifetime), ""
	v1.ID = Digest(v1)
	if !v1.Current(now) || !v1.Matches(v1.ID) || v1.Current(v1.Expires) || v1.Verify(v1.Expires, v1.ID, v1) == nil || v1.Verify(now, v1.ID, v2) == nil {
		t.Fatal(v1)
	}
	for _, p := range []Plan{v1, v2} {
		p.Expires = p.Expires.Add(time.Minute)
		p.ID = ""
		p.ID = Digest(p)
		if p.Matches(p.ID) || p.Current(now) {
			t.Fatal("accepted a modified deadline", p)
		}
	}
	v1.Expires = time.Time{}
	v1.SchemaVersion = 2
	if v1.Matches(v1.ID) {
		t.Fatal("silently extended legacy authority")
	}
}
