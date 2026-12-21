package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"github.com/MichaelSchmidle/stacksmith-core/internal/fleet"
	"slices"
)

// An inspection is deliberately independent of the installed, privileged CLI.
func inspectFleet(ctx context.Context, inv fleet.Inventory, only string, observe func(context.Context, string) (discovery.Snapshot, error)) ([]fleet.Result, int, error) {
	names := []string{}
	for n := range inv.Hosts {
		if only == "" || only == n {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, 1, errors.New("unknown inventory host")
	}
	slices.Sort(names)
	code := 2
	rows := []fleet.Result{}
	for _, n := range names {
		h := inv.Hosts[n]
		s, e := observe(ctx, h.Address)
		r := fleet.Result{Name: n, Role: h.Role, Code: 2}
		if e != nil {
			r.Error = "inspection failed; check Tailscale SSH and Python"
		}
		if e == nil {
			r.Output, _ = json.Marshal(s)
			if s.Host != n || h.Role != s.Role {
				r.Error = "observed hostname or role differs from inventory"
			}
		}
		if r.Error != "" {
			r.Code = 1
			code = 1
		}
		rows = append(rows, r)
	}
	return rows, code, nil
}
