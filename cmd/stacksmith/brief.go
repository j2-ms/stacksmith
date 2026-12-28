package main

import (
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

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
