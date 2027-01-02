package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// Only the local host can compare private baselines. The snapshot stays
// out of the doctor wire format, including for installed hosts over SSH.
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
	const help = " See stacksmith inventory --help for an example and an offline check."
	if !safeInventoryPath(e.path) {
		return e.problem + ". Check the selected --inventory path." + help
	}
	return e.problem + ". Check the inventory file " + e.path + "." + help
}

func (p printer) inventoryFailure(e inventoryError) {
	p.text(e.problem)
	// Show the selected file once, in the offline check when possible.
	file := func(check string) {
		if !safeInventoryPath(e.path) {
			return
		}
		if check == "" || p.guided {
			p.raw(e.path)
		} else {
			p.next(check, "stacksmith", "inventory", "check", "--inventory", e.path)
		}
	}
	switch e.problem {
	case "Inventory file not found":
		file("")
		if e.path == defaultInventory {
			p.text("Use --inventory FILE if your inventory is outside the current directory.")
		} else {
			p.text("Check the selected --inventory path.")
		}
	case "Inventory access denied", "Could not read inventory":
		file("")
		p.text("Check read access with the file owner. Keep the file private.")
		return
	case "Unknown inventory host":
		p.text("Use the exact hostname under hosts for --host. Put the SSH login in address.")
		if safeInventoryPath(e.path) {
			file("List inventory names without connecting")
			return
		}
	case "Invalid v1 fleet inventory":
		file("")
		p.text("Check the format, hostnames, unique SSH addresses and roles. Keep the original inventory.")
	default:
		file("Check the selected file without connecting")
		return
	}
	if e.path == "" {
		// Brief hides both the selected path and custom executable paths.
		p.briefNext("See an example", "stacksmith", "inventory", "--help")
		return
	}
	p.next("See an example and check the file offline", "stacksmith", "inventory", "--help")
}

func hostCount(n int) string {
	if n == 1 {
		return "1 host"
	}
	return fmt.Sprintf("%d hosts", n)
}

func (p printer) checkedInventory(inv fleet.Inventory, o options) {
	p.title("Valid v1 fleet inventory")
	if safeInventoryPath(o.inventory) {
		p.raw(o.inventory)
	}
	p.text(hostCount(len(inv.Hosts)) + ". No connections made.")
	for _, name := range slices.Sorted(maps.Keys(inv.Hosts)) {
		h := inv.Hosts[name]
		p.field(name, h.Role)
		if o.verbose {
			p.field("SSH address", h.Address)
			if len(h.Applications) > 0 {
				p.field("Applications", strings.Join(h.Applications, ", "))
			}
		}
	}
	p.text("Verify SSH addresses, host keys and Portainer roles independently.")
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
func (o options) selectedInventory(ctx context.Context) (selection fleet.Inventory, failure error) {
	brief := len(o.args) > 0 && o.args[0] == "brief"
	if brief {
		defer func() {
			if e, ok := errors.AsType[inventoryError](failure); ok {
				e.path = ""
				failure = e
			}
		}()
	}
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
	if !brief && safeInventoryPath(o.inventory) {
		// Name the file with the result or next command, including when
		// progress isn't visible or the connection fails.
		progress.Report(ctx, "Checking inventory for "+o.scope(len(inv.Hosts)))
	}
	if ctx.Err() != nil {
		return fleet.Inventory{}, ctx.Err()
	}
	current, err := readInventory(o.inventory)
	if err != nil {
		return fleet.Inventory{}, err
	}
	if !reflect.DeepEqual(current, inv) {
		return fleet.Inventory{}, inventoryError{"The inventory changed. No connection started. Check the selected hosts", o.inventory}
	}
	return inv, nil
}

func (p printer) inventorySource(o options) {
	if len(o.args) > 0 && o.args[0] != "brief" && safeInventoryPath(o.inventory) {
		p.raw("Inventory: " + o.inventory)
	}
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

// Export is a document even without --json. Human guidance stays on stderr.
// A broken pipe must not leave a successful exit with an incomplete file.
func (p printer) inventoryResult(inv fleet.Inventory, o options, code int, diag printer) int {
	if !o.asJSON && o.args[0] == "inventory" {
		p.checkedInventory(inv, o)
		return code
	}
	var document any = inv
	encoder := json.NewEncoder(p.out)
	if !o.asJSON || o.coverage {
		report := inv.Proposal(o.host, o.all)
		if o.coverage {
			document = report
		}
		if !o.asJSON {
			diag.exportAdvice(report.Coverage, o, code)
			encoder.SetIndent("", "  ")
		}
	}
	if encoder.Encode(document) != nil {
		if !o.asJSON {
			diag.warn("Could not write the complete inventory. Keep the original file.")
		}
		return 1
	}
	return code
}

func (p printer) exportAdvice(coverage fleet.Coverage, o options, code int) {
	if (o.host != "" || o.all) && o.verbose && o.inventory != defaultInventory {
		p.inventorySource(o)
	}
	if coverage.Issue != "" {
		p.warn("Cannot use this result as a fleet inventory. Keep the original file.")
		switch coverage.Issue {
		case "linux-required":
			p.text("Run export on the Linux host or use --host NAME with a private inventory and an installed CLI.")
		case "docker-unavailable":
			p.text("Could not confirm a complete Docker inventory. Have an administrator check Docker access on the Linux host.")
		case "role-unknown":
			p.text("Role unknown. Confirm Portainer Server or Agent is installed.")
		default:
			p.text("Check the hostname, SSH address, role and project names.")
		}
		if coverage.Issue == "invalid-inventory" {
			p.next("See a valid inventory", "stacksmith", "inventory", "--help")
		}
		return
	}
	if o.host != "" {
		p.text("Checked only the selected host" + p.sep() + o.host)
		if len(coverage.Unselected) > 0 {
			p.text("Kept without checking" + p.sep() + strings.Join(coverage.Unselected, ", "))
		}
	} else if o.all {
		p.text("Checked " + o.scope(len(coverage.Selected)) + ". Configured SSH addresses are unchanged.")
	}
	if code == 2 {
		p.warn("Partial export (exit 2). Keep the existing inventory.")
		if names := coverage.Partial; len(names) > 0 {
			p.text("Check coverage on " + strings.Join(names, ", ") + " before using the reported project names.")
		} else {
			p.text("Check coverage on this host before using the reported project names.")
		}
		for _, name := range coverage.Partial {
			if apps := coverage.RetainedApplications[name]; len(apps) > 0 {
				p.text("Kept earlier projects on " + name + p.sep() + strings.Join(apps, ", "))
			}
		}
	}
	if o.coverage {
		p.text("Save this report privately. Only its inventory field can be used as a fleet file.")
	} else if code == 2 || len(coverage.Unselected) != 0 {
		p.text("Add --coverage to save the checked scope with the inventory.")
	}
}

// Retire all old forms before resolving an inventory or inspecting this host.
// Help remains available offline for callers migrating an older script.
var errRetired = errors.New("Remote inspection has retired. Sign in to the Linux host and run stacksmith status or stacksmith doctor there. For an installed host use --host NAME with a private inventory.")

func retired(args []string) bool {
	return len(args) != 0 && (args[0] == "inspect" || args[0] == "doctor" && len(args) > 1)
}
