package control

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func TestRecoveryFilesRequireTheOriginalTaskOnTheOriginalHost(t *testing.T) {
	snapshot := strings.Repeat("d", 64)
	p := plan.New(time.Now(), plan.Request{Action: "restore", Target: "fixture"},
		discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{Changes: []string{snapshot}})
	start := Receipt{SchemaVersion: 1, ID: p.ID, Action: p.Request.Action, Target: p.Request.Target,
		Host: p.Host, Time: p.Created.Add(48 * time.Hour), Status: "started"}
	end := start
	end.Status = "applied"
	stop := start
	stop.Status, stop.StoppedBefore = "failed", "dispatch"
	for _, tc := range []struct {
		name, marker, journal string
		check                 bool
	}{
		{"unused", "", "", false},
		{"applied", line(t, start), line(t, start) + line(t, end), true},
		{"disconnect after verification", line(t, start), line(t, start), true},
		{"not dispatched", line(t, start), line(t, start) + line(t, stop), false},
		{"no marker", "", line(t, start), false},
		{"wrong host", strings.Replace(line(t, start), "cedar", "other", 1), line(t, start), false},
		{"conflicting journal", line(t, start), line(t, start) + line(t, start), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := scanJournal(t.Context(), strings.NewReader(tc.journal), "")
			for _, detail := range []bool{false, true} {
				item, interrupted := inspectItem(p.ID, entries[p.ID], err == nil, start.Time, detail, func(path string) ([]byte, error) {
					if path == plans+"/"+p.ID+".json" {
						return []byte(line(t, p)), nil
					}
					if path == plans+"/"+p.ID+".used" && tc.marker != "" {
						return []byte(tc.marker), nil
					}
					return nil, os.ErrNotExist
				})
				if item.canCheckRecovery(p.Host, interrupted != nil, false) {
					t.Fatal("metadata-only work report would read recovery files", item)
				}
				if item.canCheckRecovery("other", interrupted != nil, true) || item.canCheckRecovery(p.Host, interrupted != nil, true) != (detail && tc.check) {
					t.Fatal("unexpected evidence access", item)
				}
				before := line(t, item)
				item.Recovery = &recovery.Evidence{State: recovery.CompleteArchive, FollowUp: recovery.FollowUp{
					Archive: "/private/plaintext", Receipt: "/private/VERIFIED.json", Checksum: strings.Repeat("b", 64)}}
				if line(t, item) != before {
					t.Fatal("private details changed work JSON")
				}
			}
		})
	}
}
