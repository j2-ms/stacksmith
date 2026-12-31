package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// An inventory can be complete even when it reports a failed service.
// Rank the observation independently of the request's exit status.
const (
	requestFailed = iota
	urgentFailure
	needsAttention
	missingInventory
	incompleteChecks
	hasAdvice
	noProblems
)

type displayedHost struct {
	fleet.Result
	priority int
	snapshot *discovery.Snapshot
	warnings []string
	health   *report
	summary  *brief
}

func (h *displayedHost) assess(o options) {
	h.priority = noProblems
	if h.Code == 2 {
		h.priority = incompleteChecks
	}
	switch o.args[0] {
	case "inspect", "status", "discover":
		var s discovery.Snapshot
		if json.Unmarshal(h.Output, &s) != nil || s.SchemaVersion != 1 || s.Host != h.Name {
			return
		}
		if s.Role != h.Role && (o.args[0] == "inspect" || s.Docker || s.Role != "unknown" || h.Code != 2) {
			return
		}
		h.snapshot = &s
		h.warnings = hostWarnings(s)
		switch {
		case s.Tailscale.AgentFunnel || len(s.Maintenance.Pending) > 0:
			h.priority = urgentFailure
		case len(h.warnings) != 0 || s.Tailscale.Known && tailscaleGap(s.Tailscale) != "":
			h.priority = needsAttention
		case !s.Docker:
			h.priority = missingInventory
		}
	case "doctor", "verify":
		if len(o.args) != 1 {
			return
		}
		var x report
		if json.Unmarshal(h.Output, &x) != nil || x.SchemaVersion != 1 || x.Host != h.Name || x.Findings == nil {
			return
		}
		h.health = &x
		if len(x.Findings) == 0 {
			h.priority = incompleteChecks
		}
		for _, f := range x.Findings {
			switch {
			case checkPriority(f) <= 1:
				h.priority = urgentFailure
			case f.Status == "failed":
				h.priority = min(h.priority, needsAttention)
			case f.ID == "inventory.docker" && f.Status == "unverified":
				h.priority = min(h.priority, missingInventory)
			case f.Status == "unverified":
				h.priority = min(h.priority, incompleteChecks)
			case f.Status == "recommendation":
				h.priority = min(h.priority, hasAdvice)
			}
		}
	case "brief":
		var b brief
		if json.Unmarshal(h.Output, &b) != nil || b.SchemaVersion != 1 || b.Checks == nil {
			return
		}
		h.summary = &b
		switch {
		case b.Checks["failed"]["network.agent.funnel"] > 0 || b.Checks["failed"]["maintenance.pending"] > 0:
			h.priority = urgentFailure
		case len(b.Checks["failed"]) > 0:
			h.priority = needsAttention
		case !b.CompleteDockerInventory:
			h.priority = missingInventory
		case len(b.Checks["recommendation"]) > 0:
			h.priority = min(h.priority, hasAdvice)
		}
	}
}

// Keep the wire order intact. A failed request can contain an unconfirmed
// inspection, which must never contribute to counts or common observations.
func fleetDisplay(rows []fleet.Result, o options) ([]displayedHost, [3]int) {
	hosts := make([]displayedHost, len(rows))
	var totals [3]int
	for i, r := range rows {
		h := displayedHost{Result: r}
		if r.Error != "" || r.Code == 1 {
			totals[0]++
			h.priority = requestFailed
		} else {
			if r.Code == 2 {
				totals[1]++
			} else {
				totals[2]++
			}
			h.assess(o)
		}
		hosts[i] = h
	}
	slices.SortStableFunc(hosts, func(a, b displayedHost) int { return a.priority - b.priority })
	return hosts, totals
}

func (p printer) fleet(rows []fleet.Result, o options) {
	p.fleetReport(rows, o, false)
}

func (p printer) fleetReport(rows []fleet.Result, o options, interrupted bool) {
	hosts, totals := fleetDisplay(rows, o)
	if !interrupted {
		p.title("Fleet" + p.sep() + o.scope(len(rows)))
	}
	if safeInventoryPath(o.inventory) {
		p.raw(o.inventory)
	}
	p.text(fmt.Sprintf("Requests%s%d failed, %d partial, %d succeeded", p.sep(), totals[0], totals[1], totals[2]))
	if o.args[0] == "export" {
		p.warn("Export incomplete. Keep the existing inventory.")
	}
	if o.args[0] == "verify" && len(o.args) == 1 {
		p.text("Host checks only. Name an app to check its prepared files.")
	}
	if o.args[0] == "brief" {
		p.text("Keep this report private. It names inventory hosts.")
	}
	confirmed := hosts[totals[0]:]
	if len(rows) > 1 && len(confirmed) > 0 && confirmed[0].priority <= needsAttention {
		var names []string
		for _, h := range confirmed {
			if h.priority > needsAttention {
				break
			}
			names = append(names, h.Name)
		}
		p.warn("Needs attention" + p.sep() + strings.Join(names, ", "))
	}
	for _, h := range hosts[:totals[0]] {
		p.failedRequest(h.Result, o)
	}
	compact := o.all && !o.verbose && len(confirmed) > 1
	switch {
	case compact && !slices.ContainsFunc(confirmed, func(h displayedHost) bool { return h.snapshot == nil || h.snapshot.OS != "linux" }):
		if totals[0] > 0 {
			p.raw("")
			if o.args[0] == "inspect" {
				p.title("Partial inspections")
			} else {
				p.title("Reported inventories")
			}
		}
		p.fleetSnapshots(confirmed, o)
	case compact && !slices.ContainsFunc(confirmed, func(h displayedHost) bool { return h.summary == nil }):
		p.fleetSummaries(confirmed)
	default:
		for _, h := range confirmed {
			host := o
			host.host, host.all = h.Name, false
			if compact && h.health != nil && h.priority == noProblems {
				p.text(fmt.Sprintf("%s%s%d passed", h.Name, p.sep(), len(h.health.Findings)))
				continue
			}
			p.raw("")
			switch {
			case h.snapshot != nil:
				if h.snapshot.Role != h.Role {
					p.warn("Role unknown on " + h.Name + ". Expected " + h.Role + ".")
				}
				p.snapshot(*h.snapshot, host, h.Code)
			case h.health != nil:
				p.findings(*h.health, host)
			case h.summary != nil:
				p.title(h.Name)
				p.brief(*h.summary, o.verbose)
			case !p.remoteResult(h.Result, host):
				p.warn(h.Name + p.sep() + "Cannot confirm this response. Verify the host directly.")
			}
		}
	}
	if interrupted || len(rows) == 0 || o.args[0] == "apply" || o.args[0] == "plan" {
		return
	}
	if o.all && len(rows) > 1 && o.args[0] != "export" {
		if compact && totals[0] == 0 && safeInventoryPath(o.inventory) {
			p.text("For one inventory host, replace --fleet with --host NAME.")
		} else {
			p.raw("")
			p.text("For one host, replace --fleet with --host NAME. Use the inventory name. This opens a new SSH connection.")
		}
	}
	if totals[0] > 0 {
		if o.args[0] == "export" && safeInventoryPath(o.inventory) {
			p.next("After resolving the failure, check the same selection over SSH", o.command("status")...)
		} else if !o.verbose && len(confirmed) > 0 && len(o.args) == 1 {
			p.text("For details on a confirmed host, add --verbose.")
		}
		return
	}
	p.followUp(o)
}

func (p printer) failedRequest(r fleet.Result, o options) {
	p.raw("")
	p.warn(r.Name + p.sep() + "Failed")
	var s discovery.Snapshot
	if o.args[0] != "inspect" || len(r.Output) == 0 || json.Unmarshal(r.Output, &s) != nil {
		p.text(r.Error)
		return
	}
	// An unreadable Docker inventory cannot establish a role. Keep the
	// original identity failure and evidence, without claiming a mismatch
	// where the hostname agreed but the role could not be established.
	if s.Host == r.Name && s.Role == "unknown" {
		if s.Docker {
			p.warn("Role unknown. No recognized Portainer Server or Agent was found.")
		} else {
			p.warn("Role unknown. The Docker inventory is incomplete.")
		}
	} else {
		p.text(r.Error)
	}
	p.text("Expected role " + r.Role + ". Unconfirmed response follows.")
	o.host, o.all = r.Name, false
	p.snapshot(s, o, r.Code)
}

// Shared statements cover all confirmed hosts below, never failed requests.
func (p printer) fleetSnapshots(hosts []displayedHost, o options) {
	gaps := make([][]string, len(hosts))
	affected := map[string]int{}
	first := hosts[0].snapshot
	tailscale := tailscaleGap(first.Tailscale)
	sameTailscale := true
	m := first.Maintenance
	sameMaintenance := m.Installed && m.TimerKnown && m.NextRunKnown &&
		m.ServiceResult == "success" && m.ServiceState == "inactive" && len(m.Pending) == 0
	for i, h := range hosts {
		s := *h.snapshot
		sameTailscale = sameTailscale && tailscaleGap(s.Tailscale) == tailscale
		sameMaintenance = sameMaintenance && !slices.Contains(s.Issues, "maintenance.partial") && reflect.DeepEqual(s.Maintenance, first.Maintenance)
		gaps[i] = p.coverageGaps(s, p.width < 44)
		for _, gap := range gaps[i] {
			affected[gap]++
		}
	}
	if o.args[0] == "inspect" {
		p.warn("Credentials and journals unchecked. Check both directly on each host below.")
	}
	if sameTailscale {
		p.tailscaleStatus(tailscale)
	}
	for _, gap := range gaps[0] {
		if affected[gap] == len(hosts) {
			p.warn(gap)
		}
	}
	for i, h := range hosts {
		s := *h.snapshot
		label := s.Host + p.sep() + s.Role
		if h.Code == 2 && o.args[0] != "inspect" {
			label += p.sep() + "partial"
		}
		if s.Docker {
			label += p.sep() + inventoryCount(s)
		}
		p.title(label)
		for _, warning := range h.warnings {
			p.warn(warning)
		}
		if !s.Docker {
			if s.Role == "unknown" {
				p.warn("Role unknown. Expected " + h.Role + ".")
			}
			p.inventory(false, len(s.Containers))
			p.dockerAdvice(o)
		}
		if !sameTailscale {
			p.tailscaleStatus(tailscaleGap(s.Tailscale))
		}
		for _, gap := range gaps[i] {
			if affected[gap] < len(hosts) {
				p.warn(gap)
			}
		}
		if o.args[0] == "discover" {
			p.owners(s)
		}
		if !sameMaintenance {
			p.maintenance(s, o)
		}
	}
	if sameMaintenance {
		p.title(fmt.Sprintf("Maintenance on the %d confirmed hosts", len(hosts)))
		p.maintenance(*first, o)
	}
}

func (p printer) fleetSummaries(hosts []displayedHost) {
	first, last := hosts[0].summary.ObservedAt, hosts[0].summary.ObservedAt
	for _, h := range hosts {
		b := h.summary
		if b.ObservedAt.Before(first) {
			first = b.ObservedAt
		}
		if b.ObservedAt.After(last) {
			last = b.ObservedAt
		}
		label := h.Name + p.sep() + b.Role
		if b.CompleteDockerInventory {
			label += p.sep() + containersSeen(b.Containers)
		}
		if h.priority == noProblems {
			p.text(label + p.sep() + fmt.Sprintf("%d passed", briefCounts(*b)["passed"]))
			continue
		}
		p.title(label)
		p.counts(briefCounts(*b))
		if !b.CompleteDockerInventory {
			p.inventory(false, b.Containers)
		}
	}
	observed := first.UTC().Format(time.RFC3339)
	if end := last.UTC().Format(time.RFC3339); end != observed {
		observed += " to " + end
	}
	p.text("Observed " + observed)
}
