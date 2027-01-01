package control

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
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
	var journal strings.Builder
	work := WorkReport{Host: host}
	read := func(path string) ([]byte, error) {
		if v, ok := reviews[path]; ok {
			return v, nil
		}
		return nil, os.ErrNotExist
	}
	stage := func(r plan.Request, impact plan.Impact, status string, retirement *retire.Record) string {
		// Simulate a host clock moving backwards between operations.
		created := time.Date(2026, 12, 17, 3, 59-len(work.Items), 0, 0, time.UTC)
		p := plan.New(created, r, discovery.Snapshot{Host: host}, nil, impact)
		reviews[plans+"/"+p.ID+".json"] = []byte(line(t, p))
		if status != "unused" {
			marker := Receipt{SchemaVersion: 1, ID: p.ID, Host: host, Action: r.Action, Target: r.Target, Status: "started", Time: created, Retirement: retirement}
			reviews[plans+"/"+p.ID+".used"] = []byte(line(t, marker))
			end := marker
			end.Status, end.Time = status, created.Add(time.Second)
			journal.WriteString(line(t, marker) + line(t, end))
		}
		records, err := scanJournal(t.Context(), strings.NewReader(journal.String()), "")
		if err != nil {
			t.Fatal(err)
		}
		item, _ := inspectItem(p.ID, records[p.ID], true, created.Add(time.Minute), false, read)
		if item.Status != status {
			t.Fatal(item)
		}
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
	filter := plan.Request{Action: "init", Target: "filter"}
	install := plan.Impact{Changes: []string{"Install the systemd Docker socket filter."}}
	reuse := plan.Impact{Preserves: []string{"existing filter units"}}
	stage(filter, install, "applied", nil)
	stage(filter, reuse, "applied", nil)
	if e, err := ownership(work, "", machine, read); err != nil || !e.Filter {
		t.Fatal("testing a managed filter lost its original installation", e, err)
	}
	failed := stage(filter, install, "failed", nil)
	stage(filter, reuse, "applied", nil)
	if e, err := ownership(work, "", machine, read); err != nil || e.Filter || e.FailedFilterID != failed {
		t.Fatal("an earlier installation survived a failed replacement", e, err)
	}
	stage(filter, install, "applied", nil)
	stage(filter, plan.Impact{Changes: install.Changes, Preserves: reuse.Preserves}, "applied", nil)
	if e, err := ownership(work, "", machine, read); err != nil || e.Filter {
		t.Fatal("an earlier installation survived conflicting evidence", e, err)
	}
	id := stage(plan.Request{Action: "join", Target: "admin.mydomain.test"}, plan.Impact{Changes: []string{
		"Install the systemd Docker socket filter.", "Forward Tailscale TCP 9001. Confirm tailnet policy."}}, "applied", nil)
	stage(plan.Request{Action: "maintenance", Target: "install"}, plan.Impact{}, "applied", nil)
	stage(plan.Request{Action: "prepare", Target: "notes"}, plan.Impact{Changes: []string{"Create private service directory " + ServiceBase + "/notes"}}, "applied", nil)
	draft := stage(plan.Request{Action: "uninstall", Target: "all"}, plan.Impact{}, "unused", nil)
	e, err = ownership(work, draft, machine, read)
	if err != nil || !e.Filter || e.FailedFilterID != "" || e.ReusedFilterID != "" || !e.Forward || !e.Scheduler ||
		e.Role != "agent" || e.SetupID != id || e.Server != "admin.mydomain.test" ||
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

func TestFilterInstallationHistory(t *testing.T) {
	const (
		earlier = "Install systemd socket and Docker discovery filter"
		current = "Install the systemd Docker socket filter."
	)
	for _, tc := range []struct {
		name                         string
		schema                       int
		action, target, change, keep string
		status                       string
		owned                        bool
	}{
		{"original filter", 1, "init", "filter", earlier, "", "applied", true},
		{"earlier server", 1, "init", "server", earlier, "", "applied", true},
		{"earlier combined", 1, "init", "combined", earlier, "", "applied", true},
		{"earlier routing", 1, "join", "admin.mydomain.test", earlier, "", "applied", true},
		{"v0.6", 1, "init", "filter", current, "", "applied", true},
		{"current", 2, "init", "filter", current, "", "applied", true},
		{"earlier reuse", 1, "init", "filter", "", "Existing Stacksmith filter units", "applied", false},
		{"current reuse", 2, "init", "server", "", "existing filter units", "applied", false},
		{"conflicting evidence", 1, "init", "filter", earlier, "Existing Stacksmith filter units", "applied", false},
		{"failed installation", 1, "init", "server", earlier, "", "failed", false},
		{"other action", 1, "adopt", "traefik", earlier, "", "applied", false},
		{"other target", 1, "init", "agent", earlier, "", "applied", false},
		{"missing join destination", 1, "join", "", earlier, "", "applied", false},
		{"other wording", 1, "init", "filter", earlier + ".", "", "applied", false},
		{"other schema", 2, "init", "filter", earlier, "", "applied", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			p := plan.New(created, plan.Request{Action: tc.action, Target: tc.target},
				discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
			if tc.change != "" {
				p.Impact.Changes = []string{tc.change}
			}
			if tc.keep != "" {
				p.Impact.Preserves = []string{tc.keep}
			}
			if tc.schema == 1 {
				p.SchemaVersion, p.Expires = 1, created.Add(plan.Lifetime)
			}
			p.ID = ""
			p.ID = plan.Digest(p)
			start := Receipt{SchemaVersion: 1, ID: p.ID, Host: p.Host, Action: tc.action, Target: tc.target,
				Status: "started", Time: created.Add(time.Minute)}
			end := start
			end.Status, end.Time = tc.status, created.Add(2*time.Minute)
			read := func(path string) ([]byte, error) {
				switch path {
				case plans + "/" + p.ID + ".json":
					return []byte(line(t, p)), nil
				case plans + "/" + p.ID + ".used":
					return []byte(line(t, start)), nil
				}
				return nil, os.ErrNotExist
			}
			item, _ := inspectItem(p.ID, journalRecord{start: &start, final: &end}, true, created.Add(24*time.Hour), false, read)
			if item.Status != tc.status {
				t.Fatal(item)
			}
			e, err := ownership(WorkReport{Host: p.Host, Items: []WorkItem{item}}, "", plan.Digest("machine"), read)
			if err != nil || e.Filter != tc.owned {
				t.Fatalf("filter ownership = %v, want %v, error = %v", e.Filter, tc.owned, err)
			}
			if tc.status == "failed" && (e.FailedFilterID != p.ID || e.Role != "" || e.SetupID != "") {
				t.Fatal("failed setup must supply only a diagnostic reference", e)
			}
			if tc.keep != "" && tc.change == "" && e.ReusedFilterID != p.ID {
				t.Fatal("missing filter reuse reference", e)
			}
		})
	}
}

func TestRetirementProofAfterCLIRefusal(t *testing.T) {
	const host = "cedar"
	proof := retire.Record{Machine: plan.Digest("machine"), Host: host, Settings: plan.Digest("settings")}
	for _, tc := range []struct {
		target, point, status string
		retired               bool
	}{
		{"all", "unlink", "failed", true},
		{"all", "", "failed", false},
		{"all", "dispatch", "failed", false},
		{"all", "rename", "uncertain", false},
		{"purge", "unlink", "uncertain", false},
		{"services", "unlink", "uncertain", false},
	} {
		change := retire.Change{Target: tc.target, Record: proof}
		when := time.Now().UTC().Add(-time.Minute)
		p := plan.New(when, plan.Request{Action: "uninstall", Target: tc.target}, discovery.Snapshot{Host: host}, nil, change.Impact())
		start := Receipt{SchemaVersion: 1, ID: p.ID, Host: host, Action: "uninstall", Target: tc.target, Status: "started", Time: when, Retirement: &proof}
		end := start
		end.Status, end.StoppedBefore = "failed", tc.point
		if tc.retired {
			err := end.dispatch(t.Context(), func() error { return cliupdate.ErrBeforeChange })
			if end.StoppedBefore != "unlink" || !strings.Contains(applyFailure(end, err).Error(), retainedAfterRetirement) {
				t.Fatal("lost confirmed service result", end)
			}
		}
		records, err := scanJournal(t.Context(), strings.NewReader(line(t, start)+line(t, end)), p.ID)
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
		item, _ := inspectItem(p.ID, records[p.ID], true, time.Now(), false, read)
		if item.Status != tc.status || strings.Contains(item.Explanation, retainedAfterRetirement) != tc.retired {
			t.Fatalf("%+v: %+v", tc, item)
		}
		work := WorkReport{Host: host, Items: []WorkItem{item}}
		e, err := ownership(work, "", proof.Machine, read)
		if (err != nil) != (tc.status == "uncertain") || (e.Retired != nil) != tc.retired {
			t.Fatal(tc, e, err)
		}
		if tc.retired && e.Retired.Settings != proof.Settings {
			t.Fatal("lost the retained settings identity", e)
		}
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
	later := WorkItem{Host: setup.Host, Action: "uninstall", Target: "all", Status: "failed", StoppedBefore: "unlink", Finished: setup.Finished.Add(time.Minute)}
	if _, _, err := setupHistory(WorkReport{Host: setup.Host, Items: []WorkItem{later, setup}}); !errors.Is(err, ErrRetiredSetup) {
		t.Fatal("a CLI refusal hid completed service retirement", err)
	}
}
