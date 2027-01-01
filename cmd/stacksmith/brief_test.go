package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func TestBriefKeepsLocalProbeNamesOutOfProgress(t *testing.T) {
	for task, want := range map[string]string{"brief": "Checking this host", "doctor": "Checking private-host"} {
		var phases []string
		ctx := progress.With(t.Context(), func(phase string) { phases = append(phases, phase) })
		progress.Report(observationContext(ctx, task), "Checking private-host")
		if len(phases) != 1 || phases[0] != want {
			t.Fatal(task, phases)
		}
	}
}

func TestBriefOmitsResourceData(t *testing.T) {
	s := discovery.Snapshot{Host: "private-host", Role: "agent", Docker: true, Containers: []discovery.Container{{Name: "private-container", WritableHostRoot: true}, {Name: "private-two", WritableHostRoot: true}}}
	b := summarize(s, discovery.Diagnose(s))
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "private") || b.Checks["recommendation"]["container.writable-host-root"] != 2 || b.ObservedAt.IsZero() {
		t.Fatal(b)
	}
}
