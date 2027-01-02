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
	priority      int
	snapshot      *discovery.Snapshot
	warnings      []string
	health        *report
	summary       *brief
	linuxRequired bool
}

func (h *displayedHost) assess(o options) {
	h.priority = noProblems
	if h.Code == 2 {
		h.priority = incompleteChecks
	}
	switch o.args[0] {
	case "status", "discover":
		var s discovery.Snapshot
		if json.Unmarshal(h.Output, &s) != nil || s.SchemaVersion != 1 || s.Host != h.Name {
			return
		}
		if s.Role != h.Role && (s.Docker || s.Role != "unknown" || h.Code != 2) {
			return
		}
		h.snapshot = &s
		h.linuxRequired = s.OS != "" && s.OS != "linux"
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
		h.linuxRequired = x.workstation()
		inventory := false
		for _, f := range x.Findings {
			switch {
			case checkPriority(f) <= 1:
				h.priority = urgentFailure
			case f.Status == "failed":
				h.priority = min(h.priority, needsAttention)
			case f.ID == "inventory.docker" && f.Status == "passed":
				inventory = true
			case f.Status == "unverified":
				h.priority = min(h.priority, incompleteChecks)
			case f.Status == "recommendation":
				h.priority = min(h.priority, hasAdvice)
			}
		}
		// An older host may omit inventory evidence even on exit 0.
		// Preserve its request result but keep the gap ahead of passes.
		if !inventory {
			h.priority = min(h.priority, missingInventory)
		}
	case "brief":
		var b brief
		if json.Unmarshal(h.Output, &b) != nil || b.SchemaVersion != 1 || b.Checks == nil {
			return
		}
		h.summary = &b
		h.linuxRequired = b.Checks["unverified"]["host.unsupported"] > 0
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

const briefPrivacy = "Keep this report private. It names inventory hosts."

func (p printer) fleetReport(rows []fleet.Result, o options, interrupted bool) {
	hosts, totals := fleetDisplay(rows, o)
	single := !interrupted && o.host != "" && len(rows) == 1
	task := o.args[0]
	if !interrupted && !single {
		p.title("Fleet" + p.sep() + hostCount(len(rows)))
	}
	// A failed export includes the selection in the status command below.
	// An interrupted one has no next command.
	if !single && (task != "export" || interrupted || p.guided) {
		p.inventorySource(o)
	}
	if !single && len(rows) > 0 && (interrupted || totals[0]+totals[1] > 0) {
		var parts []string
		for i, status := range []string{"failed", "partial", "succeeded"} {
			if totals[i] > 0 {
				parts = append(parts, checkCount(status, totals[i]))
			}
		}
		p.field("Requests", strings.Join(parts, ", "))
	}
	if task == "export" && !interrupted {
		p.warn("Export incomplete. Keep the existing inventory.")
	}
	if task == "brief" && !interrupted {
		p.text(briefPrivacy)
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
		p.field("Needs attention", strings.Join(names, ", "))
	}
	for i := 0; i < totals[0]; {
		r := hosts[i].Result
		i++
		// A shared blocker can affect every host. Give one explanation,
		// keeping each name, separate apply outcomes and all wire rows.
		if o.all && (!isChange(task) || task == "plan") {
			names := []string{r.Name}
			for i < totals[0] && hosts[i].Error == r.Error && hosts[i].PreviewFailure == r.PreviewFailure {
				names = append(names, hosts[i].Name)
				i++
			}
			r.Name = strings.Join(names, ", ")
		}
		if !single {
			p.raw("")
		}
		p.failedRequest(r, o)
	}
	var reviewChecks bool
	compact := o.all && !o.verbose && len(confirmed) > 1
	switch {
	case compact && !slices.ContainsFunc(confirmed, func(h displayedHost) bool { return h.snapshot == nil || h.snapshot.OS != "linux" }):
		if totals[0] > 0 {
			p.heading("Reported inventories")
		}
		p.fleetSnapshots(confirmed, o)
	case compact && !slices.ContainsFunc(confirmed, func(h displayedHost) bool { return h.summary == nil }):
		p.fleetSummaries(confirmed)
	case compact && samePassedChecks(confirmed):
		names := make([]string, len(confirmed))
		for i, h := range confirmed {
			names[i] = h.Name
		}
		p.heading("Health and access on " + strings.Join(names, ", "))
		p.text("Per host")
		p.healthChecks(*confirmed[0].health, o, confirmed[0].Name)
	default:
		for _, h := range confirmed {
			host := o
			host.host, host.all = h.Name, false
			if !single {
				p.raw("")
			}
			switch {
			case h.snapshot != nil:
				if h.snapshot.Role != h.Role {
					p.warn("Role unknown on " + h.Name + ". Expected " + h.Role + ".")
				}
				p.snapshot(*h.snapshot, host, h.Code)
			case h.health != nil:
				if p.findings(*h.health, host) && !h.linuxRequired {
					reviewChecks = true
				}
			case h.summary != nil:
				p.hostBrief(h.Name, *h.summary, o.verbose, h.Code == 2)
			case !p.remoteResult(h.Result, host):
				if task == "apply" {
					p.unconfirmedApply(h.Name, o)
				} else {
					p.warn(h.Name + p.sep() + "Cannot confirm this response. Verify the host directly.")
				}
			}
		}
	}
	customHost := single && o.inventory != defaultInventory
	if customHost && task != "export" && (totals[0] != 0 || o.verbose && (task == "doctor" || task == "verify")) {
		p.inventorySource(o)
	}
	p.fleetHealthAdvice(confirmed, task)
	if interrupted || len(rows) == 0 || task == "apply" || task == "plan" {
		return
	}
	if totals[0] > 0 {
		if task == "export" && safeInventoryPath(o.inventory) {
			p.next("After resolving the failure, check the selection over SSH", o.command("status")...)
		} else if o.all && len(rows) > 1 && len(confirmed) > 0 {
			if !o.verbose && len(o.args) == 1 {
				p.text("For details on one host, replace --fleet with --host NAME --verbose. This opens a new SSH connection.")
			} else {
				p.text("To recheck one host over SSH, replace --fleet with --host NAME.")
			}
		}
		return
	}
	// Recheck only when a Linux host has more to show. An older CLI can
	// omit a check, and a complete status read can still carry a failure.
	if !reviewChecks && !slices.ContainsFunc(confirmed, func(h displayedHost) bool {
		return h.health == nil && !h.linuxRequired &&
			(h.priority != noProblems || h.snapshot != nil && needsHealthCheck(*h.snapshot, h.Code))
	}) {
		if customHost && o.verbose && (task == "status" || task == "discover") {
			p.inventorySource(o)
		}
		return
	}
	if o.all && len(rows) > 1 {
		p.text("For one inventory host, replace --fleet with --host NAME.")
	}
	p.followUp(o)
}

func (p printer) fleetHealthAdvice(hosts []displayedHost, task string) {
	var checked, browser, agent bool
	for _, h := range hosts {
		if h.health == nil || len(h.health.Findings) == 0 || h.linuxRequired {
			continue
		}
		checked = true
		browser = browser || h.Role != "agent"
		if !h.agentAdviceCovered() {
			agent = true
			break
		}
	}
	if checked && task == "verify" {
		p.text("Host checks only. Name an app to check its prepared files.")
	}
	switch {
	case agent:
		p.text("Check browser sign-in and any authenticated Agent connection separately in Portainer.")
	case browser:
		p.text("Check browser sign-in separately in Portainer.")
	}
}

// Installed health reports carry findings, not an observed role. Never
// rely on an expected Agent role alone, or let one host's advice cover
// another host with an incomplete inventory or an older set of checks.
func (h displayedHost) agentAdviceCovered() bool {
	var inventory, advised bool
	for _, f := range h.health.Findings {
		switch {
		case f.ID == "inventory.docker":
			if f.Status != "passed" || f.Resource != h.Name {
				return false
			}
			inventory = true
		case strings.HasPrefix(f.ID, "docker."):
			return false
		case f.ID == "agent.management-connectivity":
			if f.Status != "unverified" || !validArgument(f.Resource) || !validArgument(f.Message) {
				return false
			}
			advised = true
		}
	}
	return inventory && advised
}

func (p printer) failedRequest(r fleet.Result, o options) {
	if o.args[0] == "plan" && r.PreviewFailure != nil {
		p.previewProblem(o, r)
		return
	}
	if o.args[0] == "apply" && strings.HasPrefix(r.Error, "apply outcome uncertain") {
		p.unconfirmedApply(r.Name, o)
		return
	}
	p.warn(r.Name + p.sep() + "Failed")
	if strings.HasPrefix(r.Error, "unexpected ") {
		p.text(explanation("Received an " + r.Error))
		return
	}
	p.text(explanation(r.Error))
}

// A compact fleet can share host-wide passes. Keep separate reports for
// resource checks, different evidence or an older CLI missing a check.
func samePassedChecks(hosts []displayedHost) bool {
	if len(hosts) < 2 || hosts[0].health == nil {
		return false
	}
	first := hosts[0]
	for _, h := range hosts {
		if h.health == nil || h.priority != noProblems || len(h.health.Findings) != len(first.health.Findings) {
			return false
		}
		for i, f := range h.health.Findings {
			ref := first.health.Findings[i]
			if f.Status != "passed" || f.Resource != h.Name || ref.Resource != first.Name ||
				f.ID != "inventory.docker" && f.ID != "tailscale.connected" {
				return false
			}
			f.Resource = ref.Resource
			if f != ref {
				return false
			}
		}
	}
	return true
}

// Shared statements cover all confirmed hosts below, never failed requests.
func (p printer) fleetSnapshots(hosts []displayedHost, o options) {
	gaps := make([][]string, len(hosts))
	affected := map[string]int{}
	first := hosts[0].snapshot
	tailscale := tailscaleGap(first.Tailscale)
	sameTailscale := true
	noDockerLists := true
	m := first.Maintenance
	sameMaintenance := m.Installed && m.TimerKnown && m.NextRunKnown &&
		m.ServiceResult == "success" && m.ServiceState == "inactive" && len(m.Pending) == 0
	for i, h := range hosts {
		s := *h.snapshot
		sameTailscale = sameTailscale && tailscaleGap(s.Tailscale) == tailscale
		noDockerLists = noDockerLists && !s.Docker && len(s.Containers) == 0
		sameMaintenance = sameMaintenance && !slices.Contains(s.Issues, "maintenance.partial") && reflect.DeepEqual(s.Maintenance, first.Maintenance)
		gaps[i] = p.coverageGaps(s)
		for _, gap := range gaps[i] {
			affected[gap]++
		}
	}
	if noDockerLists {
		p.inventory(false, 0)
		p.text("Check the Docker service and account access on each reported host.")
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
		if h.Code == 2 {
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
			if !noDockerLists {
				p.inventory(false, len(s.Containers))
				p.dockerAdvice(o)
			}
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
			p.containers(s, false)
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
		if h.Code == 2 {
			label += p.sep() + "partial"
		}
		if b.CompleteDockerInventory {
			label += p.sep() + containersSeen(b.Containers)
		}
		if h.priority == noProblems {
			p.text(label + p.sep() + fmt.Sprintf("%d passed", briefCounts(*b)["passed"]))
			continue
		}
		p.title(label)
		p.counts(briefCounts(*b), checkOrder)
		p.briefWarnings(*b)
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
