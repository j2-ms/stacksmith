package main

import (
	"context"
	"encoding/json"
	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"github.com/MichaelSchmidle/stacksmith-core/internal/fleet"
	"strings"
	"testing"
)

func TestBriefOmitsResourceData(t *testing.T) {
	s := discovery.Snapshot{Host: "private-host", Role: "agent", Docker: true, Containers: []discovery.Container{{Name: "private-container", WritableHostRoot: true}, {Name: "private-two", WritableHostRoot: true}}}
	b := summarize(s, discovery.Diagnose(s))
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "private") || b.Checks["recommendation"]["container.writable-host-root"] != 2 || b.ObservedAt.IsZero() {
		t.Fatal(b)
	}
}

func TestInspectionChecksRemoteIdentity(t *testing.T) {
	inv := fleet.Inventory{SchemaVersion: 1, Hosts: map[string]fleet.Host{"spark": {Address: "op@spark", Role: "agent"}}}
	for _, host := range []string{"elsewhere", "spark"} {
		rows, code, e := inspectFleet(context.Background(), inv, "", func(_ context.Context, addr string) (discovery.Snapshot, error) {
			if addr != "op@spark" {
				t.Fatal(addr)
			}
			return discovery.Snapshot{Host: host, Role: "agent"}, nil
		})
		if e != nil || len(rows) != 1 || (host == "spark") != (code == 2 && rows[0].Error == "") {
			t.Fatal(rows, e, code)
		}
	}
}
