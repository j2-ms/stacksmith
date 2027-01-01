package control

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/retire"
	"github.com/j2-ms/stacksmith/internal/state"
)

type retirement struct {
	Change  retire.Change
	History removalHistory
}

func planRetirement(ctx context.Context, current, host, target string) (operation, error) {
	if !retire.ValidTarget(target) {
		return operation{}, errors.New("Choose cli, services or all on the installed Linux host.")
	}
	h, err := checkRetirement(ctx, current, host, nil)
	if err != nil {
		return operation{}, err
	}
	machine, err := machineIdentity()
	if err != nil {
		return operation{}, err
	}
	e, err := ownership(h.work, current, plan.Digest(machine), state.Read)
	if err != nil {
		return operation{}, err
	}
	c, err := retire.Plan(ctx, e, target, current)
	if err != nil {
		return operation{}, err
	}
	return operation{c.Impact(), &retirement{Change: c, History: h}, func() error { return c.Apply(ctx, current) }}, nil
}

const retainedAfterRetirement = "Stacksmith retired the reviewed services and kept the data."

// A failed removal establishes service retirement only when verification
// finished and the final receipt rules out even attempting the CLI unlink.
func (item WorkItem) retiredServices() bool {
	if item.Action != "uninstall" {
		return false
	}
	if item.Status == "applied" {
		return item.Target == "services" || item.Target == "all"
	}
	return item.Status == "failed" && item.Target == "all" && item.StoppedBefore == "unlink"
}

// Completed steps establish provenance only. Require an intact saved
// review and matching consumed marker, then check the actual installation
// separately. Service discovery and baseline adoption confer no authority.
func ownership(work WorkReport, current, machine string, read func(string) ([]byte, error)) (retire.Evidence, error) {
	e := retire.Evidence{Host: work.Host, Machine: machine, Recovery: make(map[string]plan.Request)}
	invalid := errors.New("Cannot verify the original installation records on this host. Preserve the setup files and review the operation journal with their owner.")
	if work.Incomplete() || work.Host == "" {
		return e, invalid
	}
	items := slices.Clone(work.Items)
	// Use the order of final receipts. Previews can be applied out of
	// order, and a clock change must not revive an earlier installation.
	slices.SortFunc(items, func(a, b WorkItem) int { return cmp.Compare(a.finalOrder, b.finalOrder) })
	for _, item := range items {
		if item.ID == current {
			continue
		}
		if item.Host != work.Host || !plan.ValidID.MatchString(item.ID) {
			return e, invalid
		}
		e.Plans = append(e.Plans, item.ID)
		failedSetup := item.Status == "failed" && (item.Action == "init" || item.Action == "join")
		if item.Status != "applied" && !item.retiredServices() && !failedSetup {
			continue
		}
		if !slices.Contains([]string{"init", "join", "maintenance", "prepare", "update", "uninstall", "backup", "restore", "recover"}, item.Action) {
			continue
		}
		var p plan.Plan
		data, err := read(plans + "/" + item.ID + ".json")
		if err != nil || json.Unmarshal(data, &p) != nil || !p.Matches(item.ID) || p.Host != work.Host || p.Request.Action != item.Action || p.Request.Target != item.Target {
			return e, invalid
		}
		data, err = read(plans + "/" + item.ID + ".used")
		var r Receipt
		if err != nil || json.Unmarshal(data, &r) != nil || r.ID != item.ID || r.Status != "started" || !r.matches(p) {
			return e, invalid
		}
		switch item.Action {
		case "init", "join":
			role := setupRole(item)
			install, reuse := base.FilterPlan(p)
			if install {
				// Installation requires vacant paths. An earlier success
				// cannot identify a failed or ambiguous replacement.
				validTarget := role != "" || item.Action == "init" && item.Target == "filter"
				e.Filter = item.Status == "applied" && validTarget && !reuse
				e.FailedFilterID, e.ReusedFilterID = "", ""
				if failedSetup {
					e.FailedFilterID = item.ID
				}
			} else if reuse && !failedSetup && !e.Filter && e.FailedFilterID == "" {
				// Testing pre-existing units never transfers ownership.
				e.ReusedFilterID = item.ID
			}
			if failedSetup {
				continue
			}
			if role != "" {
				e.SetupID, e.Role, e.Retired, e.Server = item.ID, role, nil, ""
				if role == "agent" {
					e.Server = item.Target
				}
				e.Forward = role == "agent" && slices.ContainsFunc(p.Impact.Changes, func(line string) bool {
					return strings.HasPrefix(line, "Forward Tailscale TCP 9001.")
				})
			}
		case "maintenance":
			if item.Target == "install" {
				e.Scheduler = true
			}
		case "prepare":
			if slices.Contains(p.Impact.Changes, "Create private service directory "+ServiceBase+"/"+item.Target) {
				e.Apps = append(e.Apps, item.Target)
			}
		case "backup", "restore", "recover":
			p.Request.Target, _, _ = strings.Cut(p.Request.Target, "@")
			e.Recovery[item.ID] = p.Request
		case "update":
			if item.Target == "cli" {
				e.Previous = append(e.Previous, r.Previous)
			}
		case "uninstall":
			if item.Target == "cli" {
				continue
			}
			if r.Retirement == nil || r.Retirement.SetupID != e.SetupID || r.Retirement.Role != e.Role || r.Retirement.Machine != machine {
				return e, invalid
			}
			e.Retired, e.Scheduler, e.Forward, e.Filter = r.Retirement, false, false, false
			e.FailedFilterID, e.ReusedFilterID = "", ""
		}
	}
	return e, nil
}
