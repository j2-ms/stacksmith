package fleet

import (
	"encoding/json"
	"testing"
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
