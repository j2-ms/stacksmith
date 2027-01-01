package fleet

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestExportBindsInventory(t *testing.T) {
	inv := Inventory{1, map[string]Host{"spark": {Address: "ops@spark", Role: "agent"}}}
	r := Result{Name: "spark", Output: json.RawMessage(`{"schemaVersion":1,"hosts":{"spark":{"role":"agent","address":"spark","applications":["db"]}}}`)}
	x, e := Merge(inv, []Result{r})
	if e != nil || x.Hosts["spark"].Address != "ops@spark" || x.Hosts["spark"].Applications[0] != "db" {
		t.Fatal(x, e)
	}
	for _, s := range []string{`{"schemaVersion":1,"hosts":{"spark":{"role":"agent","address":"elsewhere"}}}`, `{"schemaVersion":1,"hosts":{"spark":{"role":"server","address":"spark"}}}`} {
		r.Output = json.RawMessage(s)
		if _, err := Merge(inv, []Result{r}); err == nil {
			t.Error("untrusted output accepted")
		}
	}
}

func TestSelectedExportRetainsOtherHostsAndEarlierProjects(t *testing.T) {
	inv := Inventory{SchemaVersion: 1, Hosts: map[string]Host{
		"spark": {Address: "ops@private.example", Role: "agent", Applications: []string{"mail", "db"}},
		"main":  {Address: "operator@main.example", Role: "combined", Applications: []string{"old"}},
	}}
	saved, _ := json.Marshal(inv)
	reply := func(name string, code int, apps ...string) Result {
		h := Host{Address: name, Role: inv.Hosts[name].Role, Applications: apps}
		body, _ := json.Marshal(Inventory{SchemaVersion: 1, Hosts: map[string]Host{name: h}})
		return Result{Name: name, Role: h.Role, Code: code, Output: body}
	}
	partial := reply("spark", 2, "notes", "db")
	selected, err := Merge(inv, []Result{partial})
	if err != nil || selected.Validate() != nil ||
		!reflect.DeepEqual(selected.Hosts["main"], inv.Hosts["main"]) ||
		selected.Hosts["spark"].Address != "ops@private.example" ||
		!slices.Equal(selected.Hosts["spark"].Applications, []string{"db", "mail", "notes"}) {
		t.Fatal(selected, err)
	}
	wrapper := selected.Proposal("spark", false)
	c := wrapper.Coverage
	if wrapper.Inventory == nil || wrapper.Observation != nil || c.Scope != "host" ||
		!slices.Equal(c.Selected, []string{"spark"}) || !slices.Equal(c.Unselected, []string{"main"}) ||
		!slices.Equal(c.Partial, []string{"spark"}) || !slices.Equal(c.RetainedApplications["spark"], []string{"mail"}) {
		t.Fatal(wrapper)
	}
	full, err := Merge(inv, []Result{partial, reply("main", 0, "new")})
	if err != nil || !slices.Equal(full.Hosts["main"].Applications, []string{"new"}) ||
		!slices.Equal(full.Hosts["spark"].Applications, selected.Hosts["spark"].Applications) {
		t.Fatal(full, err)
	}
	c = full.Proposal("", true).Coverage
	if c.Scope != "fleet" || !slices.Equal(c.Selected, []string{"main", "spark"}) || !slices.Equal(c.Partial, []string{"spark"}) || len(c.Unselected) != 0 {
		t.Fatal(c)
	}
	path := filepath.Join(t.TempDir(), "private fleet file.json")
	for _, contents := range []any{wrapper, wrapper.Inventory} {
		data, err := json.Marshal(contents)
		if err != nil || os.WriteFile(path, data, 0600) != nil {
			t.Fatal(err)
		}
		loaded, err := Read(path)
		if _, isWrapper := contents.(Proposal); isWrapper {
			if err == nil {
				t.Fatal("coverage wrapper accepted as inventory")
			}
			continue
		}
		roundTripped, _ := json.Marshal(loaded)
		if err != nil || !bytes.Equal(data, roundTripped) || len(loaded.PartialExports()) != 0 {
			t.Fatal("proposal did not round-trip", loaded, err)
		}
	}
	if now, _ := json.Marshal(inv); !bytes.Equal(now, saved) {
		t.Fatal("input inventory mutated")
	}
	if _, err := Merge(inv, []Result{partial, partial}); err == nil {
		t.Fatal("duplicate host report")
	}
}

func TestLocalExportSeparatesObservationFromProposal(t *testing.T) {
	for _, tc := range []struct {
		name, role, issue string
		docker, partial   bool
	}{
		{"empty Linux host", "unknown", "role-unknown", true, false},
		{"missing Docker", "unknown", "docker-unavailable", false, true},
		{"complete", "server", "", true, false},
		{"other check incomplete", "agent", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := discovery.Snapshot{OS: "linux", Host: "node", Role: tc.role, Docker: tc.docker, Containers: []discovery.Container{}}
			if tc.role != "unknown" {
				s.Containers = []discovery.Container{{Kind: "other", Project: "db"}, {Kind: "other", Project: "db"}, {Kind: "portainer", Project: "stacksmith"}}
			}
			inv := LocalExport(s, tc.partial)
			body, _ := json.Marshal(inv)
			h := inv.Hosts["node"]
			if h.Role != tc.role || h.Address != "node" || bytes.Contains(body, []byte("coverage")) || bytes.Contains(body, []byte("partialExport")) ||
				tc.role != "unknown" && !slices.Equal(h.Applications, []string{"db"}) {
				t.Fatalf("unexpected local v1 data %s", body)
			}
			report := inv.Proposal("", false)
			c := report.Coverage
			if c.Issue != tc.issue || c.Scope != "local" || !slices.Equal(c.Selected, []string{"node"}) ||
				(len(c.Partial) == 1) != tc.partial || (report.Inventory == nil) != (tc.issue != "") ||
				(report.Observation != nil) != (tc.issue != "") || (inv.Validate() != nil) != (tc.issue != "") {
				t.Fatal(report)
			}
		})
	}
}

func TestExportsRejectAmbiguousIdentityAndUntrustedEvidence(t *testing.T) {
	valid := `{"schemaVersion":1,"hosts":{"compute":{"address":"compute","role":"agent","applications":["db"],"private":"PRIVATE"}}}`
	for _, tc := range []struct{ old, new, want string }{
		{"", "", ""},
		{`"role":"agent"`, `"role":"unknown"`, "Role unknown"},
		{`"role":"agent"`, `"role":"server"`, "role differs"},
		{`"address":"compute"`, `"address":"PRIVATE"`, "hostname differs"},
		{`"role":"agent"`, `"role":"server","role":"agent"`, "Cannot verify"},
		{`"schemaVersion":1`, `"schemaVersion":2,"schemaVersion":1`, "Cannot verify"},
		{`"db"`, `"db","db"`, "Cannot verify"},
		{`"db"`, `"bad app"`, "Cannot verify"},
	} {
		r := Result{Name: "compute", Role: "agent", Output: []byte(strings.Replace(valid, tc.old, tc.new, 1))}
		r.validateObservation([]string{"export"})
		if (r.Code == 1) != (tc.want != "") || (r.Output == nil) != (tc.want != "") || !strings.Contains(r.Error, tc.want) ||
			strings.Contains(string(r.Output)+r.Error, "PRIVATE") {
			t.Fatal(tc, r.Code, r.Error, string(r.Output))
		}
	}
}
