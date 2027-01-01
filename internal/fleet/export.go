package fleet

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

var (
	invalidExport = errors.New("Cannot verify the export. Check the installed CLI, inventory and application names before trying again.")
	wrongHost     = errors.New("The reported hostname differs from the inventory name. Confirm the destination and SSH host key independently.")
	unknownRole   = errors.New("Role unknown. Check Docker access and confirm Portainer Server or Agent is installed on this Linux host.")
	wrongRole     = errors.New("The observed Portainer role differs from the inventory. Confirm the installation and destination independently.")
)

// Keep the original local v1 observation and order even when it cannot
// establish a role. Never turn an unknown role into an SSH destination.
func LocalExport(s discovery.Snapshot, partial bool) Inventory {
	h := Host{Address: s.Host, Role: s.Role, partialExport: partial}
	seen := map[string]bool{}
	for _, c := range s.Containers {
		if c.Kind == "other" && c.Project != "" && !seen[c.Project] {
			h.Applications = append(h.Applications, c.Project)
			seen[c.Project] = true
		}
	}
	switch {
	case s.OS != "linux":
		h.exportIssue = "linux-required"
	case !s.Docker:
		h.exportIssue = "docker-unavailable"
	case !knownRole(s.Role):
		h.exportIssue = "role-unknown"
	}
	return Inventory{SchemaVersion: 1, Hosts: map[string]Host{s.Host: h}}
}

// Decode exact keys once. A second host, duplicate address or conflicting
// role must never be silently merged by the JSON decoder. Unknown metadata
// from another CLI version is ignored and never forwarded.
func fields(data []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || out[key] != nil || d.Decode(&value) != nil {
			return nil
		}
		out[key] = value
	}
	return out
}

// ExportedApps validates a single observation even when another host failed
// and the operator can only review the individual results.
func (r Result) ExportedApps(expectedRole string) ([]string, error) {
	if r.Code != 0 && r.Code != 2 || r.Error != "" || !json.Valid(r.Output) {
		return nil, invalidExport
	}
	record := fields(r.Output)
	hosts := fields(record["hosts"])
	if string(record["schemaVersion"]) != "1" || len(hosts) != 1 {
		return nil, invalidExport
	}
	if hosts[r.Name] == nil {
		return nil, wrongHost
	}
	h := fields(hosts[r.Name])
	var address, role string
	if json.Unmarshal(h["address"], &address) != nil || address == "" {
		return nil, invalidExport
	}
	if address != r.Name {
		return nil, wrongHost
	}
	if json.Unmarshal(h["role"], &role) != nil || !knownRole(role) {
		return nil, unknownRole
	}
	if role != expectedRole {
		return nil, wrongRole
	}
	var apps []string
	if data := h["applications"]; data != nil && (json.Unmarshal(data, &apps) != nil || apps == nil) {
		return nil, invalidExport
	}
	slices.Sort(apps)
	for i, app := range apps {
		if !word.MatchString(app) || i > 0 && apps[i-1] == app {
			return nil, invalidExport
		}
	}
	return apps, nil
}

// Merge preserves trusted addresses and accepts only observations for the
// declared identity and role. Unselected entries stay untouched. A partial
// observation can add projects but cannot establish that one disappeared.
func Merge(expected Inventory, rows []Result) (Inventory, error) {
	if len(rows) == 0 || expected.Validate() != nil {
		return Inventory{}, invalidExport
	}
	result := Inventory{SchemaVersion: 1, Hosts: maps.Clone(expected.Hosts)}
	seen := map[string]bool{}
	for _, r := range rows {
		h, ok := expected.Hosts[r.Name]
		if !ok || seen[r.Name] || r.Role != "" && r.Role != h.Role {
			return Inventory{}, invalidExport
		}
		seen[r.Name] = true
		apps, err := r.ExportedApps(h.Role)
		if err != nil {
			return Inventory{}, err
		}
		h.partialExport = r.Code == 2
		h.retainedApplications = nil
		if h.partialExport {
			for _, app := range h.Applications {
				if _, observed := slices.BinarySearch(apps, app); !observed {
					h.retainedApplications = append(h.retainedApplications, app)
				}
			}
			slices.Sort(h.retainedApplications)
			h.retainedApplications = slices.Compact(h.retainedApplications)
			apps = append(apps, h.retainedApplications...)
			slices.Sort(apps)
		}
		h.Applications = apps
		result.Hosts[r.Name] = h
	}
	return result, nil
}

// Proposal keeps the v1 inventory reusable and the observation scope
// explicit for callers opting into export --coverage. It is deliberately
// rejected by Read. Only the nested inventory is a set of SSH destinations.
type Proposal struct {
	SchemaVersion int        `json:"schemaVersion"`
	Inventory     *Inventory `json:"inventory"`
	Observation   *Inventory `json:"observation,omitempty"`
	Coverage      Coverage   `json:"coverage"`
}

type Coverage struct {
	Scope                string              `json:"scope"`
	Selected             []string            `json:"selected"`
	Partial              []string            `json:"partial"`
	Unselected           []string            `json:"unselected"`
	Issue                string              `json:"issue,omitempty"`
	RetainedApplications map[string][]string `json:"retainedApplications,omitempty"`
}

func (inv Inventory) Proposal(host string, all bool) Proposal {
	c := Coverage{Scope: "local", Selected: []string{}, Partial: []string{}, Unselected: []string{}, RetainedApplications: map[string][]string{}}
	if host != "" {
		c.Scope = "host"
	} else if all {
		c.Scope = "fleet"
	}
	for _, name := range slices.Sorted(maps.Keys(inv.Hosts)) {
		if host != "" && name != host {
			c.Unselected = append(c.Unselected, name)
			continue
		}
		c.Selected = append(c.Selected, name)
		h := inv.Hosts[name]
		if h.exportIssue != "" {
			c.Issue = h.exportIssue
		} else if !knownRole(h.Role) {
			c.Issue = "role-unknown"
		}
		if h.partialExport {
			c.Partial = append(c.Partial, name)
		}
		if len(h.retainedApplications) > 0 {
			c.RetainedApplications[name] = h.retainedApplications
		}
	}
	if c.Issue == "" && inv.Validate() != nil {
		c.Issue = "invalid-inventory"
	}
	if c.Issue != "" {
		return Proposal{SchemaVersion: 1, Observation: &inv, Coverage: c}
	}
	return Proposal{SchemaVersion: 1, Inventory: &inv, Coverage: c}
}

// PartialExports names only confirmed entries from the selected inventory.
func (inv Inventory) PartialExports() []string {
	return inv.Proposal("", true).Coverage.Partial
}
