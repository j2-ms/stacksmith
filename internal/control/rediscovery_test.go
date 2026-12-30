package control

import (
	"errors"
	"slices"
	"testing"
)

func TestSetupHistoryDistinguishesDeferredAndInterruptedWork(t *testing.T) {
	join := WorkItem{Action: "join", Target: "admin.mydomain.test", Host: "cedar", Status: "unused", ID: "joining"}
	server := WorkItem{Action: "init", Target: "server", Host: "cedar", Status: "unused", ID: "starting"}
	older, custom := server, server
	older.ID = "obsolete"
	custom.ID, custom.customConfig = "custom", true
	applied := join
	applied.Status = "applied"
	expired := server
	expired.Target, expired.Status = "combined", "expired"
	other := WorkItem{Action: "uninstall", Target: "cli", Host: "cedar", Status: "applied"}
	filter := WorkItem{Action: "init", Target: "filter", Host: "cedar", Status: "unused"}
	for _, tc := range []struct {
		name      string
		items     []WorkItem
		pending   []string
		installed string
		role      string
	}{
		{"empty", nil, nil, "", ""},
		{"unrelated", []WorkItem{other, filter}, nil, "", ""},
		{"single plan", []WorkItem{other, join}, []string{join.ID}, "", ""},
		{"revised list", []WorkItem{server, older}, []string{server.ID}, "", ""},
		{"different inputs", []WorkItem{custom, server, older}, []string{custom.ID, server.ID}, "", ""},
		{"several", []WorkItem{server, join}, []string{server.ID, join.ID}, "", ""},
		{"completed before reinstall", []WorkItem{other, applied, server}, nil, join.ID, ""},
		{"preserve combined", []WorkItem{expired}, nil, "", "combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, complete, err := setupHistory(WorkReport{Host: "cedar", Items: tc.items})
			var plans []string
			for _, item := range x.Pending {
				plans = append(plans, item.ID)
			}
			if err != nil || !slices.Equal(plans, tc.pending) || complete.ID != tc.installed || x.Role != tc.role {
				t.Fatal("unexpected setup history", x, complete, err)
			}
		})
	}
	for _, change := range []func(*WorkReport){
		func(r *WorkReport) { r.Host = "different" },
		func(r *WorkReport) { r.Items[0].Status = "uncertain" },
		func(r *WorkReport) { r.Items[0].Status = "failed" },
		func(r *WorkReport) { r.Items[1].Status = "uncertain" },
		func(r *WorkReport) { r.Unavailable = []string{"incompatible state"} },
	} {
		r := WorkReport{Host: "cedar", Items: []WorkItem{join, other}}
		change(&r)
		if _, _, err := setupHistory(r); !errors.Is(err, ErrSetupHistory) {
			t.Fatal("unsafe recovery", r, err)
		}
	}
}
