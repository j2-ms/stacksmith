package control

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func TestEarlierCustomSetupDoesNotChooseADefaultRole(t *testing.T) {
	custom := WorkItem{Host: "cedar", ID: "latest", Action: "init", Target: "combined", Status: "expired",
		Marker: "absent", Journal: "absent", customConfig: true, Source: plan.Request{Config: "/private/previous.yml"}}
	duplicate, secondRole, secondFile := custom, custom, custom
	duplicate.ID = "older"
	secondRole.ID, secondRole.Target = "server", "server"
	secondFile.ID, secondFile.Source.Config = "other", "/private/other.yml"
	secondFile.Status = "superseded" // v2 review saved before replacing the CLI
	work := WorkReport{Host: "cedar", Items: []WorkItem{custom, duplicate, secondRole, secondFile}}
	read := func(files base.SetupFiles) SetupState {
		x, err := readSetup(t.Context(), work, func() (base.SetupFiles, error) { return files, nil })
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, files := range []base.SetupFiles{{}, {Role: "server", SecretOnly: true}} {
		x := read(files)
		var choices []string
		for _, item := range x.EarlierCustom {
			choices = append(choices, item.ID)
		}
		if !slices.Equal(choices, []string{"latest", "server", "other"}) || x.Role != "" || len(x.Pending) != 0 {
			t.Fatal("earlier custom choices selected a default role or lost distinct sources", x)
		}
	}
	if x := read(base.SetupFiles{Role: "server"}); len(x.EarlierCustom) != 0 || !x.ChooseServerRole {
		t.Fatal("custom choices hid a default settings file", x)
	}
	custom.Status, custom.ID = "unused", "fresh"
	work.Items = append([]WorkItem{custom}, work.Items...)
	if x := read(base.SetupFiles{}); len(x.EarlierCustom) != 0 || len(x.Pending) != 1 || x.Pending[0].ID != "fresh" {
		t.Fatal("older settings hid a new review", x)
	}
}

func TestReadSetupMatchesFilesToSetupHistory(t *testing.T) {
	status := base.SetupFiles{StatusOnly: true}
	project := base.SetupFiles{Project: true}
	server := base.SetupFiles{Role: "server"}
	secret := base.SetupFiles{Role: "agent", SecretOnly: true}
	job := WorkItem{Host: "cedar", ID: "job", Action: "maintenance", Target: "install", Status: "applied"}
	combined := func(status string) WorkItem {
		return WorkItem{Host: "cedar", ID: "plan", Action: "init", Target: "combined", Status: status}
	}
	for _, tc := range []struct {
		name     string
		files    base.SetupFiles
		records  []WorkItem
		wantRole string
		wantErr  error
	}{
		{"clean", base.SetupFiles{}, nil, "", nil},
		{"maintenance only", status, []WorkItem{job}, "", ErrStatusOnly},
		{"URL before maintenance", status, nil, "", ErrStatusOnly},
		{"project without receipt", project, []WorkItem{job}, "", ErrSetupHistory},
		{"URL and unused plan", status, []WorkItem{combined("unused")}, "", ErrSetupHistory},
		{"URL and expired plan", status, []WorkItem{combined("expired")}, "", ErrSetupHistory},
		{"only URL left after install", status, []WorkItem{combined("applied")}, "", ErrSetupHistory},
		{"receipt without project", server, []WorkItem{combined("applied")}, "", ErrSetupHistory},
		{"settings only", server, nil, "", nil},
		{"preserve combined choice", server, []WorkItem{combined("expired")}, "combined", nil},
		{"missing Agent hostname", secret, nil, "agent", nil},
		{"no settings from expired plan", base.SetupFiles{}, []WorkItem{combined("expired")}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := WorkReport{Host: "cedar", Items: tc.records}
			x, err := readSetup(t.Context(), work, func() (base.SetupFiles, error) { return tc.files, nil })
			if !errors.Is(err, tc.wantErr) || err == nil && (x.Role != tc.wantRole || x.SecretOnly != tc.files.SecretOnly) {
				t.Fatal(x, err)
			}
		})
	}
	_, err := readSetup(t.Context(), WorkReport{Host: "cedar", Unavailable: []string{"incomplete"}}, func() (base.SetupFiles, error) {
		t.Fatal("consulted settings despite incomplete history")
		return status, nil
	})
	if !errors.Is(err, ErrSetupHistory) {
		t.Fatal(err)
	}
}

func TestReturningSetupNeverGuessesWhoGetsDockerAccess(t *testing.T) {
	const host = "cedar"
	server := base.SetupFiles{Role: "server"}
	credentials := base.SetupFiles{MixedCredentials: true}
	combined := WorkItem{Host: host, Action: "init", Target: "combined", Status: "expired"}
	direct := combined
	direct.Target = "server"
	replacedServer, replacedCombined := direct, combined
	replacedServer.Status, replacedCombined.Status = "superseded", "superseded"
	failed := combined
	failed.Status, failed.StoppedBefore = "failed", "dispatch"
	custom := combined
	custom.customConfig = true
	pending := custom
	pending.Status = "unused"
	agent := WorkItem{Host: host, Action: "join", Target: "admin.orchard.test", Status: "expired"}
	for _, tc := range []struct {
		name    string
		files   base.SetupFiles
		items   []WorkItem
		role    string
		choose  bool
		wantErr error
	}{
		{"settings before first plan", server, nil, "", true, nil},
		{"preserve direct Docker access", server, []WorkItem{direct}, "server", false, nil},
		{"preserve combined before dispatch", server, []WorkItem{failed}, "combined", false, nil},
		{"two roles after CLI replacement", server, []WorkItem{replacedServer, replacedCombined}, "", true, nil},
		{"newest cannot decide Docker access", server, []WorkItem{replacedCombined, replacedServer}, "", true, nil},
		{"do not reuse custom role", server, []WorkItem{custom}, "", true, nil},
		{"prior Agent cannot choose a Server role", server, []WorkItem{agent}, "", true, nil},
		{"Agent file still identifies Agent", base.SetupFiles{Role: "agent"}, []WorkItem{combined}, "agent", false, nil},
		{"missing routed Agent settings", credentials, nil, "", false, ErrSetupHistory},
		{"custom plan still available", credentials, []WorkItem{pending}, "", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, err := readSetup(t.Context(), WorkReport{Host: host, Items: tc.items}, func() (base.SetupFiles, error) {
				return tc.files, nil
			})
			if !errors.Is(err, tc.wantErr) || x.Role != tc.role || x.ChooseServerRole != tc.choose {
				t.Fatalf("role=%q choose=%t error=%v", x.Role, x.ChooseServerRole, err)
			}
			if len(tc.items) == 1 && tc.items[0].Status == "unused" && (len(x.Pending) != 1 || !x.Pending[0].UsesCustomConfig()) {
				t.Fatal("lost custom configuration while returning")
			}
		})
	}
}

func TestReconnectRequiresTheSameReviewedInstallation(t *testing.T) {
	for _, role := range []string{"server", "combined", "agent"} {
		t.Run(role, func(t *testing.T) {
			x := SetupState{Host: "cedar", Role: role, machine: "machine", receipt: "receipt"}
			if role != "agent" {
				x.Installed = maintenance.Retained{LoginURL: "https://admin.orchard.test"}
			}
			calls := 0
			observe := func(context.Context) (recovery.Server, error) {
				calls++
				return recovery.Server{Version: "2.45.6"}, nil
			}
			for _, change := range []func(*SetupState){
				func(y *SetupState) { y.Host = "other" },
				func(y *SetupState) { y.Role = "unknown" },
				func(y *SetupState) { y.receipt = "other" },
				func(y *SetupState) { y.machine = "other" },
				func(y *SetupState) { y.Installed.LoginURL = "https://changed.orchard.test" },
			} {
				current := x
				change(&current)
				value, err := x.reconnect(t.Context(), current, observe)
				if err == nil || !strings.Contains(err.Error(), "No Server contacted") || value != "" || calls != 0 {
					t.Fatal("accepted changed evidence", value, err)
				}
			}
			value, err := x.reconnect(t.Context(), x, observe)
			if err != nil || value != "2.45.6" || calls != 1 {
				t.Fatal(value, calls, err)
			}
		})
	}
}

func TestSetupHistoryDistinguishesDeferredAndInterruptedWork(t *testing.T) {
	join := WorkItem{Action: "join", Target: "admin.mydomain.test", Host: "cedar", Status: "unused", ID: "joining"}
	server := WorkItem{Action: "init", Target: "server", Host: "cedar", Status: "unused", ID: "starting"}
	server.Created = time.Now().UTC()
	join.Created = server.Created
	older, custom := server, server
	older.ID = "obsolete"
	older.Created = server.Created.Add(-time.Minute)
	previousJoin, anotherJoin, simultaneous := join, join, server
	previousJoin.ID, previousJoin.Created = "prior", older.Created
	anotherJoin.ID, anotherJoin.Target = "elsewhere", "second.mydomain.test"
	simultaneous.ID = "same-time"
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
		{"same instant", []WorkItem{server, simultaneous}, []string{server.ID, simultaneous.ID}, "", ""},
		{"same destination", []WorkItem{join, previousJoin}, []string{join.ID}, "", ""},
		{"different destination", []WorkItem{join, anotherJoin, previousJoin}, []string{join.ID, anotherJoin.ID}, "", ""},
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
