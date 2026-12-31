package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

const defaultInventory = "fleet.yml"

// Doctor and verbose inspection diagnose the same observation. Only a local
// host can compare private adoption records. Keep the observation out of JSON.
func observedReport(s discovery.Snapshot, local bool) report {
	findings := discovery.Diagnose(s)
	if local {
		findings = append(findings, adopt.Drift(s)...)
	}
	return report{SchemaVersion: 1, Host: s.Host, Findings: findings, snapshot: &s}
}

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

// Require an explicit scope. Check for edits while announcing the selection,
// then use only the original mapping throughout inspection and rendering.
func (o options) selectedInventory(ctx context.Context) (fleet.Inventory, error) {
	inv, err := readInventory(o.inventory)
	if err != nil {
		return fleet.Inventory{}, err
	}
	if o.host == "" && !o.all {
		return fleet.Inventory{}, inventoryError{"Select --host or --fleet", o.inventory}
	}
	if _, ok := inv.Hosts[o.host]; o.host != "" && !ok {
		return fleet.Inventory{}, inventoryError{"Unknown inventory host", o.inventory}
	}
	if safeInventoryPath(o.inventory) {
		progress.Report(ctx, "Inventory "+o.inventory+" for "+o.scope(len(inv.Hosts)))
	}
	if len(o.args) != 0 && o.args[0] == "inspect" {
		current, err := readInventory(o.inventory)
		if err != nil {
			return fleet.Inventory{}, err
		}
		if !reflect.DeepEqual(current, inv) {
			return fleet.Inventory{}, inventoryError{"The inventory changed. No connection started. Check the selected hosts", o.inventory}
		}
	}
	return inv, nil
}

func (o options) scope(total int) string {
	if o.host != "" {
		return "host " + o.host
	}
	if total == 1 {
		return "the whole fleet (1 host)"
	}
	return fmt.Sprintf("all %d hosts", total)
}

// The proposal itself stays reusable on stdout. Human guidance belongs on
// stderr and must never introduce a destination from an untrusted reply.
func (p printer) exportAdvice(inv fleet.Inventory, o options, code int) {
	if o.host != "" {
		p.warn("This proposal includes only the selected host. Keep the other entries in your inventory.")
	}
	if code == 2 {
		p.warn("Partial export (exit 2). Keep the existing inventory.")
		if names := inv.PartialExports(); len(names) > 0 {
			p.text("Check coverage on " + strings.Join(names, ", ") + " before using the reported project names.")
		} else {
			p.text("Check coverage on this host before using the reported project names.")
		}
	}
	if inv.Validate() != nil {
		for _, h := range inv.Hosts {
			if h.Role == "unknown" {
				p.warn("Role unknown. Check Docker access and confirm the Portainer role on Linux before using this proposal. A fleet entry needs server, agent or combined.")
				return
			}
		}
		p.warn("This proposal cannot be used as a fleet inventory yet. Check the hostnames, addresses, roles and project names.")
	}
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
			return append(rows, inv.Unchecked(names[i:])...), 1, ctx.Err()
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
				r.Error = "The reported hostname or role differs from the inventory. Check the selected address and expected role."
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
