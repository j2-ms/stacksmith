package discovery

import (
	"encoding/json"
	"testing"
	"time"
)

func TestBriefCheckMultiplicity(t *testing.T) {
	for _, tc := range []struct {
		id, first, second string
		containers, n, m  int
		ok                bool
	}{
		{"container.health", "failed", "", 0, 1, 0, false},
		{"container.health", "failed", "", 2, 2, 0, true},
		{"network.agent.loopback", "passed", "unverified", 1, 1, 1, false},
		{"network.agent.loopback", "passed", "unverified", 2, 1, 1, true},
		{"traefik.dashboard", "recommendation", "unverified", 3, 2, 2, false},
		{"network.shared-bridge", "recommendation", "", 1, 1, 0, false},
		{"network.shared-bridge", "recommendation", "", 3, 2, 0, false},
		{"tailscale.connected", "passed", "failed", 3, 1, 1, false},
		{"docker.inspect-incomplete", "unverified", "", 3, 2, 0, false},
		{"maintenance.pending", "failed", "", 0, 3, 0, true},
		{"maintenance.pending", "failed", "", 5, 4, 0, false},
		{"adoption.baseline", "passed", "recommendation", 1, 3, 2, true},
		{"adoption.baseline", "passed", "recommendation", 8, 3, 3, false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			b := Brief{SchemaVersion: 1, ObservedAt: time.Unix(1800000000, 0), Role: "agent",
				CompleteDockerInventory: true, Containers: tc.containers,
				Checks: map[string]map[string]int{"passed": {"inventory.docker": 1}}}
			for status, count := range map[string]int{tc.first: tc.n, tc.second: tc.m} {
				if count == 0 {
					continue
				}
				if b.Checks[status] == nil {
					b.Checks[status] = map[string]int{}
				}
				b.Checks[status][tc.id] = count
			}
			data, _ := json.Marshal(b)
			if _, ok := ReadBrief(data, "agent", 2); ok != tc.ok {
				t.Fatal(string(data))
			}
		})
	}
}
