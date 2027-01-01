package control

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/retire"
)

func TestErasureIsAnAdditionalInventorySpecificDecision(t *testing.T) {
	ctx := t.Context()
	p := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: "purge"}, discovery.Snapshot{Host: "cedar"}, nil,
		plan.Impact{Changes: []string{"Erase local data"}})
	approved := WithErasure(ctx, p.ID, p.Host)
	if err := checkErasure(approved, p); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []context.Context{ctx, WithErasure(ctx, p.ID, "other"), WithErasure(ctx, plan.Digest("other"), p.Host)} {
		if checkErasure(wrong, p) == nil {
			t.Fatal("erasure without a matching host and decision")
		}
	}
	p.Impact.Changes = append(p.Impact.Changes, "Another volume")
	if checkErasure(approved, p) == nil {
		t.Fatal("erasure accepted changed inventory")
	}
	for _, target := range []string{"cli", "services", "all"} {
		p := plan.New(time.Now(), plan.Request{Action: "uninstall", Target: target}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
		if checkErasure(ctx, p) != nil || checkErasure(WithErasure(ctx, p.ID, p.Host), p) == nil {
			t.Fatal("ordinary removal expanded its scope", target)
		}
	}
}

func TestRetirementUsesCompletedInstallationProvenance(t *testing.T) {
	machine := plan.Digest("machine")
	const host = "cedar"
	reviews := map[string][]byte{}
	work := WorkReport{Host: host}
	read := func(path string) ([]byte, error) {
		if v, ok := reviews[path]; ok {
			return v, nil
		}
		return nil, os.ErrNotExist
	}
	stage := func(r plan.Request, impact plan.Impact, status string, retirement *retire.Record) string {
		created := time.Date(2026, 12, 17, 3, len(work.Items), 0, 0, time.UTC)
		p := plan.New(created, r, discovery.Snapshot{Host: host}, nil, impact)
		item := WorkItem{ID: p.ID, Host: host, Action: r.Action, Target: r.Target, Finished: created.Add(time.Second), Status: status}
		marker := Receipt{ID: p.ID, Host: host, Action: r.Action, Target: r.Target, Status: "started", Time: created, Retirement: retirement}
		reviews[plans+"/"+p.ID+".json"] = []byte(line(t, p))
		reviews[plans+"/"+p.ID+".used"] = []byte(line(t, marker))
		work.Items = append([]WorkItem{item}, work.Items...)
		return p.ID
	}
	stage(plan.Request{Action: "adopt", Target: "agent"}, plan.Impact{}, "applied", nil)
	stage(plan.Request{Action: "init", Target: "server"}, plan.Impact{}, "failed", nil)
	stage(plan.Request{Action: "init", Target: "filter"}, plan.Impact{Changes: []string{"Test an existing filter."}}, "applied", nil)
	e, err := ownership(work, "", machine, read)
	if err != nil || e.Filter || e.Role != "" || e.SetupID != "" {
		t.Fatal("adoption, reuse or failed setup granted ownership", e, err)
	}
	id := stage(plan.Request{Action: "join", Target: "admin.mydomain.test"}, plan.Impact{Changes: []string{
		"Install the systemd Docker socket filter.", "Forward Tailscale TCP 9001. Confirm tailnet policy."}}, "applied", nil)
	stage(plan.Request{Action: "maintenance", Target: "install"}, plan.Impact{}, "applied", nil)
	stage(plan.Request{Action: "prepare", Target: "notes"}, plan.Impact{Changes: []string{"Create private service directory " + ServiceBase + "/notes"}}, "applied", nil)
	draft := stage(plan.Request{Action: "uninstall", Target: "all"}, plan.Impact{}, "unused", nil)
	e, err = ownership(work, draft, machine, read)
	if err != nil || !e.Filter || !e.Forward || !e.Scheduler || e.Role != "agent" || e.SetupID != id || e.Server != "admin.mydomain.test" ||
		!slices.Equal(e.Apps, []string{"notes"}) || slices.Contains(e.Plans, draft) {
		t.Fatal(e, err)
	}
	r := retire.Record{SetupID: id, Role: "agent", Host: host, Machine: machine}
	c := retire.Change{Target: "services", Record: r}
	stage(plan.Request{Action: "uninstall", Target: "services"}, c.Impact(), "applied", &r)
	e, err = ownership(work, "", machine, read)
	if err != nil || e.Retired == nil || e.Retired.SetupID != id || e.Filter || e.Forward || e.Scheduler {
		t.Fatal("lost retirement proof", e, err)
	}
	if _, err = ownership(work, "", plan.Digest("replacement"), read); err == nil {
		t.Fatal("accepted a different machine")
	}
	delete(reviews, plans+"/"+id+".used")
	if _, err = ownership(work, "", machine, read); err == nil {
		t.Fatal("accepted a missing installation marker")
	}
}

func TestIntentionalRetirementAndUncertainRemovalDuringReinstall(t *testing.T) {
	setup := WorkItem{ID: "setup", Host: "cedar", Action: "init", Target: "server", Status: "applied", Finished: time.Now()}
	for _, tc := range []struct {
		target, status string
		want           error
	}{
		{"cli", "applied", nil}, {"services", "unused", nil}, {"services", "applied", ErrRetiredSetup},
		{"all", "applied", ErrRetiredSetup}, {"services", "failed", ErrSetupHistory}, {"purge", "uncertain", ErrSetupHistory},
	} {
		later := WorkItem{ID: "removal", Host: setup.Host, Action: "uninstall", Target: tc.target, Status: tc.status, Finished: setup.Finished.Add(time.Minute)}
		_, selected, err := setupHistory(WorkReport{Host: setup.Host, Items: []WorkItem{later, setup}})
		if !errors.Is(err, tc.want) || tc.want == nil && selected.ID != setup.ID {
			t.Fatal(tc, selected, err)
		}
	}
}
