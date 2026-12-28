package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// Report the operator's chosen file, never its contents or a tool diagnostic.
type inventoryError struct{ problem, path string }

func safeInventoryPath(path string) bool {
	return validArgument(path) && !strings.Contains(path, "://")
}

func (e inventoryError) Error() string {
	if !safeInventoryPath(e.path) {
		return e.problem + ". Check the selected --inventory path."
	}
	return e.problem + ". Check the inventory file " + e.path
}

func readInventory(path string) (fleet.Inventory, error) {
	inv, err := fleet.Read(path)
	if err == nil {
		return inv, nil
	}
	problem := "Invalid v1 fleet inventory"
	_, fileError := errors.AsType[*os.PathError](err)
	switch {
	case errors.Is(err, os.ErrNotExist):
		problem = "Inventory file not found"
	case errors.Is(err, os.ErrPermission):
		problem = "Inventory access denied"
	case fileError:
		problem = "Could not read inventory"
	}
	return fleet.Inventory{}, inventoryError{problem, path}
}

// Only a destination selected for a single direct inspection can be reused
// for its follow-up. Other second arguments include local app IDs.
func (o options) destination() string {
	if len(o.args) == 2 && (o.args[0] == "inspect" || o.args[0] == "doctor") && discovery.ValidDestination(o.args[1]) {
		return o.args[1]
	}
	return ""
}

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
	for i, n := range names {
		if ctx.Err() != nil {
			return rows, 1, ctx.Err()
		}
		progress.Report(ctx, fmt.Sprintf("Host %d of %d: %s", i+1, len(names), n))
		h := inv.Hosts[n]
		s, e := observe(ctx, h.Address)
		r := fleet.Result{Name: n, Role: h.Role, Code: 2}
		if e != nil {
			r.Error = "Could not confirm the inspection. Check the selected host."
			if failure, ok := errors.AsType[*discovery.InspectionError](e); ok {
				r.Error = failure.Error()
			}
		}
		if e == nil {
			r.Output, _ = json.Marshal(s)
			if s.Host != n || h.Role != s.Role {
				r.Error = "observed hostname or role differs from inventory. Check the selected address and expected role."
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
