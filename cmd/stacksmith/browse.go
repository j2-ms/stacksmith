package main

import (
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// Both doctor and interactive review use precisely this observation. Only a
// local host can compare its private adoption records. The attached snapshot
// provides context for human guidance without changing the JSON contract.
func observedReport(s discovery.Snapshot, local bool) report {
	findings := discovery.Diagnose(s)
	if local {
		findings = append(findings, adopt.Drift(s)...)
	}
	return report{SchemaVersion: 1, Host: s.Host, Findings: findings, snapshot: &s}
}

func (g *guide) browse(result any, o options, code int) error {
	if g.direct {
		g.p.render(result, o, code)
		return nil
	}
	switch x := result.(type) {
	case []catalog.Entry:
		return g.browseApps(x, o)
	case []fleet.Result:
		return g.browseFleet(x, o)
	}
	return g.browseObservation(result, o, code, time.Now().UTC())
}

// No navigation key re-reads an inventory, refreshes a probe or uses the
// reported hostname as a destination. The caller owns the results list.
func (g *guide) browseObservation(result any, o options, code int, received time.Time) error {
	for {
		var details string
		snapshot, review := result.(discovery.Snapshot)
		remote := o.args[0] == "inspect" || o.destination() != ""
		draw := func(p printer) {
			if o.host != "" && o.selection != nil {
				p.raw(o.inventory)
				h := o.selection.Hosts[o.host]
				p.text("Selected " + h.Address)
				if code == 1 {
					p.warn("Identity unconfirmed. Check the address and expected role " + h.Role + ".")
				}
			}
			switch x := result.(type) {
			case discovery.Snapshot:
				p.snapshot(x, o, code)
				if x.OS != "" && x.OS != "linux" {
					review = false
					return
				}
				if x.Arch != "" || len(x.Containers) > 0 || len(x.Issues) > 0 || x.Maintenance.Installed {
					details = "Show inventory details"
				}
			case report:
				if p.findings(x, o) {
					details = "Show all checks"
				}
			case brief:
				p.brief(x, o.verbose)
				if len(x.Checks) > 0 {
					details = "Show counts by check"
				}
			}
			if remote && !received.IsZero() {
				if p.width < 44 {
					p.text("As of " + received.Format("15:04:05 UTC") + ".")
				} else {
					p.text("Using the inspection received at " + received.Format("15:04:05 UTC on 2 Jan 2006") + ".")
				}
			}
			if o.verbose {
				details = ""
			}
		}
		actions := func(p printer) {
			if review {
				switch {
				case p.width < 44:
					p.text("r Findings")
				case o.host != "":
					p.text("r Review findings for " + o.host)
				case o.destination() != "":
					p.text("r Review findings for " + o.destination())
				default:
					p.text("r Review health and access on this host")
				}
			}
			if details != "" {
				label := details
				if p.width < 44 {
					label = "Details"
				}
				p.text("d " + label)
			}
		}
		choice, err := g.pageAction(draw, actions, func(s string) bool {
			return s == "r" && review || s == "d" && details != ""
		})
		if err != nil || choice == "" {
			return err
		}
		switch choice {
		case "d":
			o.verbose = true
		case "r":
			local := (o.args[0] == "status" || o.args[0] == "discover") && o.host == "" && !o.all
			result = observedReport(snapshot, local)
			o.verbose = g.defaults.verbose
		}
		g.p.raw("")
	}
}
