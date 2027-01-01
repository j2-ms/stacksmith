package main

import (
	"encoding/json"
	"github.com/j2-ms/stacksmith/internal/discovery"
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
