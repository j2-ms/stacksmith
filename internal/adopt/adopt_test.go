package adopt

import (
	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"os"
	"testing"
)

func TestPartial(t *testing.T) {
	s := discovery.Snapshot{Host: "atlas", Docker: true, Containers: []discovery.Container{{Kind: "portainer", ID: "aa", State: "running"}, {Kind: "other", Owner: "unknown"}}, Issues: []string{"maintenance.timer-unknown"}}
	none := func(string) (Baseline, error) { return Baseline{}, os.ErrNotExist }
	c, err := prepare(s, "portainer", none)
	if err != nil || len(c.Items) != 1 || len(c.Items[0].Containers) != 1 || len(c.Impact.Restarts) != 0 {
		t.Fatal(c, err)
	}
	if _, err = prepare(s, "all", none); err == nil {
		t.Fatal("partial maintenance inventory accepted")
	}
	same := func(string) (Baseline, error) { return c.Items[0], nil }
	second, err := prepare(s, "portainer", same)
	if err != nil || len(second.Items) != 0 {
		t.Fatal("not idempotent")
	}
	s.Containers[0].ID = "bb"
	if _, err = prepare(s, "portainer", same); err == nil {
		t.Fatal("overwrote drift")
	}
	s.Docker = false
	if _, err = prepare(s, "applications", none); err == nil {
		t.Fatal("incomplete inventory accepted")
	}
}
