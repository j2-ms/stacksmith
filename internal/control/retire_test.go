package control

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAccountedOperations(t *testing.T) {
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
		got, err := accountedOperations(strings.NewReader(data), nil)
		if err != nil || !got[id] {
			t.Fatal(err, got)
		}
	}
	for _, data := range []string{
		start, start + batch, finish, start + start + finish, start + finish + finish,
		start + record("bad"), "{}\n", start + strings.TrimSpace(finish), `{"action":"rollout"}` + "\n",
		start + strings.Replace(finish, "compute", "other", 1), start + strings.Replace(finish, "update", "restore", 1),
	} {
		if _, err := accountedOperations(strings.NewReader(data), nil); err == nil {
			t.Errorf("accepted an uncertain operation %q", data)
		}
	}
}

func TestLongJournal(t *testing.T) {
	line := `{"action":"rollout","progress":{"schemaVersion":1,"status":"complete","verified":["` + strings.Repeat("a", 1<<16) + `"]}}` + "\n"
	if _, err := accountedOperations(strings.NewReader(strings.Repeat(line, 128)), nil); err != nil {
		t.Fatal(err)
	}
}

func TestReviewedInterruptionMatchesOnlyTheUnfinishedOperation(t *testing.T) {
	id := strings.Repeat("a", 64)
	marker := Receipt{SchemaVersion: 1, ID: id, Host: "compute", Action: "uninstall", Target: "cli", Status: "started"}
	reviewed := map[string]Receipt{id: marker}
	line := func(r Receipt) string {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + "\n"
	}
	start := line(marker)
	for _, history := range []string{"", start} {
		got, err := accountedOperations(strings.NewReader(history), reviewed)
		if err != nil || !got[id] {
			t.Fatal(err, got)
		}
	}
	other := marker
	other.ID = strings.Repeat("b", 64)
	for _, history := range []string{
		start + line(other),
		strings.Replace(start, "compute", "other", 1),
		strings.Replace(start, "uninstall", "update", 1),
		strings.Replace(start, "0001-01-01", "2026-01-01", 1),
		start + strings.Replace(start, "started", "applied", 1),
		start + strings.Replace(start, "started", "failed", 1),
		start + start, strings.TrimSpace(start),
	} {
		if _, err := accountedOperations(strings.NewReader(history), reviewed); err == nil {
			t.Errorf("accepted conflicting or incomplete evidence %q", history)
		}
	}
}
