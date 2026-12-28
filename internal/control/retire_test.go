package control

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompletedOperations(t *testing.T) {
	id := strings.Repeat("1", 64)
	record := func(status string) string {
		data, err := json.Marshal(Receipt{SchemaVersion: 1, ID: id, Action: "update", Host: "compute", Status: status})
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + "\n"
	}
	start, finish := record("started"), record("applied")
	batch := `{"action":"rollout","progress":{"schemaVersion":1,"status":"complete"}}` + "\n"
	for _, data := range []string{start + finish, start + batch + record("failed")} {
		got, err := completedOperations(strings.NewReader(data))
		if err != nil || !got[id] {
			t.Fatal(err, got)
		}
	}
	for _, data := range []string{
		start, start + batch, finish, start + start + finish, start + finish + finish,
		start + record("bad"), "{}\n", start + strings.TrimSpace(finish), `{"action":"rollout"}` + "\n",
		start + strings.Replace(finish, "compute", "other", 1), start + strings.Replace(finish, "update", "restore", 1),
	} {
		if _, err := completedOperations(strings.NewReader(data)); err == nil {
			t.Errorf("accepted an uncertain operation %q", data)
		}
	}
}

func TestLongJournal(t *testing.T) {
	line := `{"action":"rollout","progress":{"schemaVersion":1,"status":"complete","verified":["` + strings.Repeat("a", 1<<16) + `"]}}` + "\n"
	if _, err := completedOperations(strings.NewReader(strings.Repeat(line, 128))); err != nil {
		t.Fatal(err)
	}
}
