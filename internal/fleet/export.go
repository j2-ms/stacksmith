package fleet

import (
	"encoding/json"
	"errors"
	"slices"
)

// Merge preserves trusted addresses and accepts only observations for the
// declared identity and role. Remote output can never redirect future SSH.
func Merge(expected Inventory, rows []Result) (Inventory, error) {
	result := Inventory{SchemaVersion: 1, Hosts: map[string]Host{}}
	bad := errors.New("incomplete fleet export or identity mismatch; inspect each host")
	if len(rows) == 0 {
		return Inventory{}, bad
	}
	for _, r := range rows {
		var x Inventory
		h, ok := expected.Hosts[r.Name]
		if !ok || r.Code < 0 || r.Code > 2 || r.Code == 1 || r.Error != "" || json.Unmarshal(r.Output, &x) != nil || x.SchemaVersion != 1 || len(x.Hosts) != 1 {
			return Inventory{}, bad
		}
		observed, ok := x.Hosts[r.Name]
		if !ok || observed.Role != h.Role || observed.Address != r.Name || result.Hosts[r.Name].Role != "" {
			return Inventory{}, bad
		}
		h.Applications = nil
		for _, app := range observed.Applications {
			if !word.MatchString(app) || slices.Contains(h.Applications, app) {
				return Inventory{}, bad
			}
			h.Applications = append(h.Applications, app)
		}
		slices.Sort(h.Applications)
		result.Hosts[r.Name] = h
	}
	return result, nil
}
