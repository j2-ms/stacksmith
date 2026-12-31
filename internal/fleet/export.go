package fleet

import (
	"encoding/json"
	"errors"
	"slices"
)

var invalidExport = errors.New("incomplete fleet export or identity mismatch; inspect each host")

// ExportedApps validates a single observation even when another host failed
// and the operator can only review the individual results.
func (r Result) ExportedApps(expectedRole string) ([]string, error) {
	var x Inventory
	if r.Code != 0 && r.Code != 2 || r.Error != "" || json.Unmarshal(r.Output, &x) != nil || x.SchemaVersion != 1 || len(x.Hosts) != 1 {
		return nil, invalidExport
	}
	observed, ok := x.Hosts[r.Name]
	if !ok || observed.Role != expectedRole || observed.Address != r.Name {
		return nil, invalidExport
	}
	apps := observed.Applications
	slices.Sort(apps)
	for i, app := range apps {
		if !word.MatchString(app) || i > 0 && apps[i-1] == app {
			return nil, invalidExport
		}
	}
	return apps, nil
}

// Merge preserves trusted addresses and accepts only observations for the
// declared identity and role. Remote output can never redirect future SSH.
func Merge(expected Inventory, rows []Result) (Inventory, error) {
	result := Inventory{SchemaVersion: 1, Hosts: map[string]Host{}}
	if len(rows) == 0 {
		return Inventory{}, invalidExport
	}
	for _, r := range rows {
		h, ok := expected.Hosts[r.Name]
		if !ok || result.Hosts[r.Name].Role != "" {
			return Inventory{}, invalidExport
		}
		apps, err := r.ExportedApps(h.Role)
		if err != nil {
			return Inventory{}, err
		}
		h.Applications = apps
		h.partialExport = r.Code == 2
		result.Hosts[r.Name] = h
	}
	return result, nil
}

// PartialExports names only confirmed entries from the selected inventory.
func (inv Inventory) PartialExports() []string {
	var names []string
	for name, h := range inv.Hosts {
		if h.partialExport {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
