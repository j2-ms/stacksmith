package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// Select the file and the exact set of destinations before any SSH call.
// Editing the path or cancelling never causes a fallback to another file.
func (g *guide) inventory() ([]string, error) {
	file := g.defaults.inventory
	if file == "" {
		file = defaultInventory
	}
	for {
		var inv fleet.Inventory
		var err error
		file, err = g.ask(question{"Inventory path", file, func(s string) error {
			if !safeInventoryPath(s) || strings.HasPrefix(s, "-") {
				return errors.New("choose a local inventory file")
			}
			var e error
			inv, e = readInventory(s)
			return e
		}})
		if err != nil {
			return nil, err
		}
		g.defaults.inventory = file
		header := func(p printer) {
			p.title("Inspect over Tailscale SSH")
			p.raw(file)
		}
		names := slices.Sorted(maps.Keys(inv.Hosts))
		rows := make([]string, len(names))
		for i, n := range names {
			rows[i] = n + g.p.sep() + inv.Hosts[n].Address
		}
		i, key, err := g.chooseList(header, rows, "Type all or a host number to connect.", func(s string) bool { return s == "all" }, 0)
		if errors.Is(err, back) {
			continue
		}
		if err != nil {
			return nil, err
		}
		g.defaults.selection = &inv
		args := []string{"inspect", "--inventory", file}
		if key == "all" {
			g.p.title("Checking " + (options{}).scope(len(names)))
			return append(args, "--fleet"), nil
		}
		g.p.title("Checking " + names[i] + g.p.sep() + inv.Hosts[names[i]].Address)
		return append(args, "--host", names[i]), nil
	}
}

type displayedHost struct {
	fleet.Result
	priority int
	label    string
}

// Keep JSON in request order. In human output surface lost connections
// first, then any urgent problems even among partial inspections.
func fleetDisplay(rows []fleet.Result, inspect bool) ([]displayedHost, [3]int) {
	hosts := make([]displayedHost, len(rows))
	var totals [3]int
	for i, r := range rows {
		h := displayedHost{Result: r}
		switch {
		case r.Error != "" || r.Code == 1:
			totals[0]++
			h.label = "Failed"
			if len(r.Output) != 0 {
				h.label = "Identity unconfirmed"
			}
		case r.Code == 2:
			totals[1]++
			h.priority, h.label = 2, "Partial"
			var s discovery.Snapshot
			if inspect && json.Unmarshal(r.Output, &s) == nil {
				if alerts := hostWarnings(s); len(alerts) != 0 {
					h.priority, h.label = 1, "Partial. "+alerts[0]
				} else if !s.Docker {
					h.priority, h.label = 1, "Partial. Container count unknown."
				}
			}
		default:
			totals[2]++
			h.priority, h.label = 3, "Succeeded"
		}
		hosts[i] = h
	}
	slices.SortStableFunc(hosts, func(a, b displayedHost) int { return a.priority - b.priority })
	return hosts, totals
}

func (p printer) fleetHeading(o options, totals [3]int) {
	p.title("Fleet" + p.sep() + o.scope(totals[0]+totals[1]+totals[2]))
	if safeInventoryPath(o.inventory) {
		p.raw(o.inventory)
	}
	p.text(fmt.Sprintf("%d failed, %d partial, %d succeeded", totals[0], totals[1], totals[2]))
}

func (p printer) selectedHost(o options, mismatch bool) {
	if o.selection == nil {
		return
	}
	h, ok := o.selection.Hosts[o.host]
	if !ok {
		return
	}
	p.raw(o.inventory)
	p.text("Selected " + h.Address)
	if mismatch {
		p.warn("Identity unconfirmed. Check the address and expected role " + h.Role + ".")
	}
}

func (g *guide) browseFleet(rows []fleet.Result, o options) error {
	hosts, totals := fleetDisplay(rows, true)
	if len(hosts) == 0 {
		g.p.warn("No inspection results. Check the selected hosts.")
		return g.done()
	}
	labels := make([]string, len(hosts))
	for i, h := range hosts {
		labels[i] = h.Name + g.p.sep() + clean(h.label)
	}
	header := func(p printer) {
		p.fleetHeading(o, totals)
		p.text("From this check. No new connection.")
	}
	previous := 0
	for {
		i, _, err := g.chooseList(header, labels, "Host number for results.", nil, previous)
		if errors.Is(err, back) {
			return nil
		}
		if err != nil {
			return err
		}
		previous = i
		h := hosts[i]
		// The same row supplies the scope, identity and observation even if
		// the file has changed or the host is no longer reachable.
		host := o
		host.host, host.all = h.Name, false
		var s discovery.Snapshot
		if json.Unmarshal(h.Output, &s) != nil || s.SchemaVersion != 1 {
			_, err := g.pageAction(func(p printer) {
				p.warn(h.Name + p.sep() + "No inspection confirmed")
				p.selectedHost(host, false)
				p.text(h.Error)
			}, nil, nil)
			if err != nil && !errors.Is(err, back) {
				return err
			}
			continue
		}
		if err := g.browseObservation(s, host, h.Code, h.ReceivedAt); err != nil && !errors.Is(err, back) {
			return err
		}
	}
}
