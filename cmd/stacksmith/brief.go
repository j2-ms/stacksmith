package main

import (
	"context"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// A copied brief should not include the local hostname, even when the
// terminal combines progress and results.
func observationContext(ctx context.Context, task string) context.Context {
	if task == "brief" {
		progress.Report(ctx, "Checking this host")
		return progress.StepsOnly(ctx)
	}
	return ctx
}

type brief = discovery.Brief

// Publish counters keyed by built-in IDs only. No free-form messages, labels,
// resource names, addresses or data from applications cross this boundary.
func summarize(s discovery.Snapshot, findings []discovery.Finding) brief {
	b := brief{
		SchemaVersion: 1, ObservedAt: time.Now().UTC(), Role: s.Role,
		CompleteDockerInventory: s.Docker, Containers: len(s.Containers), Checks: map[string]map[string]int{},
	}
	for _, f := range findings {
		if b.Checks[f.Status] == nil {
			b.Checks[f.Status] = map[string]int{}
		}
		b.Checks[f.Status][f.ID]++
	}
	return b
}
