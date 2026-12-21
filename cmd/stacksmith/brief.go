package main

import (
	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"time"
)

type brief struct {
	SchemaVersion           int                       `json:"schemaVersion"`
	ObservedAt              time.Time                 `json:"observedAt"`
	Role                    string                    `json:"role"`
	CompleteDockerInventory bool                      `json:"completeDockerInventory"`
	Containers              int                       `json:"containers"`
	Checks                  map[string]map[string]int `json:"checks"`
}

// Publish counters keyed by built-in IDs only. No free-form messages, labels,
// resource names, addresses or data from applications cross this boundary.
func summarize(s discovery.Snapshot, findings []discovery.Finding) brief {
	b := brief{1, time.Now().UTC(), s.Role, s.Docker, len(s.Containers), map[string]map[string]int{}}
	for _, f := range findings {
		if b.Checks[f.Status] == nil {
			b.Checks[f.Status] = map[string]int{}
		}
		b.Checks[f.Status][f.ID]++
	}
	return b
}
