package discovery

import (
	"encoding/json"
	"time"
)

// Brief is the reduced v1 health feed. Only built-in checks belong in it.
type Brief struct {
	SchemaVersion           int                       `json:"schemaVersion"`
	ObservedAt              time.Time                 `json:"observedAt"`
	Role                    string                    `json:"role"`
	CompleteDockerInventory bool                      `json:"completeDockerInventory"`
	Containers              int                       `json:"containers"`
	Checks                  map[string]map[string]int `json:"checks"`
}

// ReadBrief rejects incompatible summaries before they can contribute to
// fleet totals. An unknown role is plausible only with incomplete Docker data.
func ReadBrief(data []byte, role string, code int) (Brief, bool) {
	var b Brief
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 6 {
		return b, false
	}
	for _, key := range []string{"schemaVersion", "observedAt", "role", "completeDockerInventory", "containers", "checks"} {
		if fields[key] == nil || string(fields[key]) == "null" {
			return b, false
		}
	}
	if json.Unmarshal(data, &b) != nil || b.SchemaVersion != 1 || b.ObservedAt.IsZero() ||
		b.Containers < 0 || b.Containers > maxContainers || code != 0 && code != 2 ||
		b.Role != role && (b.CompleteDockerInventory || b.Role != "unknown") {
		return b, false
	}
	inventory := "passed"
	if !b.CompleteDockerInventory {
		inventory = "unverified"
	}
	if b.Checks[inventory]["inventory.docker"] != 1 {
		return b, false
	}
	totals := map[string]int{}
	for status, counters := range b.Checks {
		if len(counters) == 0 || code == 0 && (status == "failed" || status == "unverified") {
			return b, false
		}
		for id, n := range counters {
			if !briefCheck(id, status) || n < 1 || n > briefLimit(id, b.Containers)-totals[id] {
				return b, false
			}
			totals[id] += n
		}
	}
	return b, true
}

// Count each check across all outcomes. Diagnose emits host checks once,
// even when multiple probes fail for the same reason.
func briefLimit(id string, containers int) int {
	switch id {
	case "adoption.baseline":
		return 5 // One per component in adopt.Drift.
	case "maintenance.pending":
		return 3 // One per component journal in checkJournals.
	case "network.shared-bridge":
		if containers < 2 {
			return 0
		}
	case "container.privileged", "container.health", "container.writable-host-root", "container.docker-socket",
		"container.capabilities", "network.host", "network.wildcard-bind", "network.agent.unrestricted-bind",
		"network.agent.loopback", "network.agent.forward", "agent.secret", "agent.management-connectivity",
		"traefik.insecure-api", "traefik.dashboard":
		return containers
	}
	return 1
}

// A syntactically valid map key can still be a private resource name. Extend
// the public counter vocabulary deliberately when adding a new finding.
func briefCheck(id, status string) bool {
	switch id {
	case "inventory.docker", "network.agent.loopback":
		return status == "passed" || status == "unverified"
	case "tailscale.connected":
		return status == "passed" || status == "failed"
	case "adoption.baseline":
		return status == "passed" || status == "recommendation" || status == "unverified"
	case "traefik.dashboard":
		return status == "recommendation" || status == "unverified"
	case "container.privileged", "container.health", "network.agent.funnel", "network.agent.unrestricted-bind",
		"maintenance.pending", "maintenance.service-result", "traefik.insecure-api":
		return status == "failed"
	case "container.writable-host-root", "container.docker-socket", "container.capabilities",
		"network.wildcard-bind", "network.shared-bridge", "agent.secret", "maintenance.project-ownership",
		"maintenance.timer-inactive", "maintenance.portainer-without-backup":
		return status == "recommendation"
	case "host.unsupported", "docker.unavailable", "docker.list-incomplete", "docker.inspect-incomplete",
		"docker.metadata-incomplete", "docker.inventory-changed", "maintenance.config-invalid",
		"maintenance.config-unreadable", "maintenance.script-unreadable", "maintenance.timer-unknown",
		"maintenance.service-unknown", "maintenance.journal-unreadable", "maintenance.partial", "maintenance.lock-unavailable",
		"tailscale.status-unknown", "tailscale.address-invalid", "tailscale.serve-unknown",
		"network.host", "network.agent.forward", "agent.management-connectivity":
		return status == "unverified"
	}
	return false
}
