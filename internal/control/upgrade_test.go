package control

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestUpgradeHistoryRequiresMatchingComponentEvidence(t *testing.T) {
	good := []maintenance.Result{{Component: "agent", Status: "current"}, {Component: "traefik", Status: "changed"}}
	partial := []maintenance.Result{{Component: "portainer", Status: "changed"}, {Component: "agent", Status: "unconfirmed"}, {Component: "traefik", Status: "skipped"}}
	for _, tc := range []struct {
		name, action, status string
		results              []maintenance.Result
		want                 string
	}{
		{"complete", "upgrade", "applied", good, "applied"},
		{"partial", "upgrade", "failed", partial, "failed"},
		{"no results", "upgrade", "applied", nil, "uncertain"},
		{"missing failure", "upgrade", "failed", good, "uncertain"},
		{"false success", "upgrade", "applied", partial, "uncertain"},
		{"unrecognized", "upgrade", "failed", []maintenance.Result{{Component: "agent", Status: "other"}}, "uncertain"},
		{"old service record", "update", "applied", nil, "applied"},
		{"older record with new data", "update", "applied", good, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := plan.New(time.Now(), plan.Request{Action: tc.action}, discovery.Snapshot{Host: "compute"}, nil, plan.Impact{})
			start := Receipt{SchemaVersion: 1, ID: p.ID, Host: p.Host, Action: tc.action, Status: "started", Time: p.Created.Add(time.Second)}
			end := start
			end.Status, end.Components = tc.status, tc.results
			data := line(t, start) + line(t, end)
			records, err := scanJournal(t.Context(), strings.NewReader(data), p.ID)
			if err != nil {
				t.Fatal(err)
			}
			read := func(path string) ([]byte, error) {
				switch path {
				case plans + "/" + p.ID + ".json":
					return []byte(line(t, p)), nil
				case plans + "/" + p.ID + ".used":
					return []byte(line(t, start)), nil
				}
				return nil, os.ErrNotExist
			}
			for _, detail := range []bool{false, true} {
				item, reconcile := inspectItem(p.ID, records[p.ID], true, start.Time, detail, read)
				var want []maintenance.Result
				if tc.want != "uncertain" && detail {
					want = tc.results
				}
				if item.Status != tc.want || reconcile != nil || !slices.Equal(item.Components, want) {
					t.Fatalf("unexpected work evidence: %+v", item)
				}
			}
		})
	}
}

func TestUndispatchedUpgradeHasNoResults(t *testing.T) {
	r := Receipt{Action: "upgrade", Status: "failed", StoppedBefore: "dispatch"}
	if !r.validComponents() {
		t.Fatal("no observation is possible before dispatch")
	}
	r.Components = []maintenance.Result{{Component: "agent", Status: "changed"}}
	if r.validComponents() {
		t.Fatal("cannot claim success before dispatch")
	}
	r.Status, r.StoppedBefore = "started", ""
	if r.validComponents() {
		t.Fatal("a consumed marker cannot confirm an outcome")
	}
}
