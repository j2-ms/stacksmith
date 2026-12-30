package main

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func (p printer) inventory(complete bool, count int) {
	switch {
	case complete || count > 0:
		noun := "containers"
		if count == 1 {
			noun = "container"
		}
		p.text(fmt.Sprintf("%d %s seen", count, noun))
		if !complete {
			p.warn("Docker inventory incomplete")
		}
	default:
		p.warn("Docker inventory unavailable")
	}
}

// An SSH alias can legitimately differ from the reported hostname. Keep the
// operator's selection as the place to check private evidence in that case.
func (p printer) observationHeading(o options, reported, label string) string {
	selected := o.host
	if destination := o.destination(); destination != "" {
		selected = destination
		if _, name, ok := strings.Cut(selected, "@"); ok && name == reported {
			selected = name
		}
	}
	if selected != "" && selected != reported {
		p.title(selected + p.sep() + label)
		p.text("Reported hostname " + reported)
		return selected
	}
	p.title(reported + p.sep() + label)
	return reported
}

func (p printer) snapshot(s discovery.Snapshot, o options, code int) {
	label := "Inventory read"
	if code == 2 {
		label = "Partial inspection (exit 2)"
	} else if !s.Docker || len(s.Issues) > 0 {
		label = "Incomplete inventory"
	}
	host := p.observationHeading(o, s.Host, label)
	if s.OS != "" && s.OS != "linux" {
		p.warn("Local host checks require Linux. Inspect a Linux destination from this workstation.")
		return
	}
	m := s.Maintenance
	p.maintenance(s, o)
	for _, c := range s.Containers {
		if c.Health == "unhealthy" || c.State == "dead" || c.State == "restarting" {
			p.warn("Check " + c.Name + p.sep() + c.State + " " + c.Health)
		}
	}
	p.inventory(s.Docker, len(s.Containers))
	switch {
	case !s.Tailscale.Known:
		p.warn("Tailscale status unknown")
	case !s.Tailscale.Connected:
		p.warn("Tailscale disconnected")
	case len(s.Tailscale.IPs) == 0:
		p.warn("Tailscale has no assigned address")
	default:
		p.text("Tailscale connected")
	}
	remote := o.args[0] == "inspect"
	if remote {
		p.warn("Credentials and journals unchecked")
		p.text("Check journals directly on " + host)
	}
	var gaps []string
	for _, issue := range s.Issues {
		switch issue {
		case "remote.journals-unverified", "remote.credentials-unverified", "tailscale.status-unknown", "docker.list-incomplete":
		default:
			gaps = append(gaps, issue)
		}
	}
	if len(gaps) == 1 {
		p.warn("Unchecked" + p.sep() + gaps[0])
	} else if len(gaps) > 1 {
		p.warn(fmt.Sprintf("%d other gaps, including %s", len(gaps), gaps[0]))
	}
	if s.Role != "" && s.Role != "unknown" {
		p.text("Observed role" + p.sep() + s.Role)
	}
	if o.verbose {
		p.raw("")
		p.title("Inventory details")
		p.text(s.OS + "/" + s.Arch + p.sep() + "role " + s.Role)
		if m.Installed {
			p.text("Maintenance artifacts found")
			if m.ConfigKnown {
				p.text(fmt.Sprintf("Server auto-update allowed: %t", m.PortainerAutoUpdate))
			}
		}
		for _, issue := range s.Issues {
			p.text("Unchecked" + p.sep() + issue)
		}
		for _, c := range s.Containers {
			p.text(c.Name + p.sep() + c.State + " " + c.Health)
			p.text("Owner" + p.sep() + c.Owner)
			p.text("Image" + p.sep() + c.Image)
		}
	}
}

func (p printer) maintenance(s discovery.Snapshot, o options) {
	m := s.Maintenance
	if len(m.Pending) > 0 {
		p.warn("Pending maintenance on " + strings.Join(m.Pending, ", ") + ". Resolve recovery before updates or setup.")
	}
	if slices.Contains(s.Issues, "maintenance.journal-unreadable") {
		p.warn("Maintenance journal unreadable. Recovery status unknown. Preserve any interrupted writes.")
	}
	if slices.Contains(s.Issues, "maintenance.lock-unavailable") {
		p.warn("Maintenance lock busy or unavailable. Check for a running updater.")
	}
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		p.warn("Last maintenance service result" + p.sep() + m.ServiceResult)
	}
	if !m.Installed && len(m.History) > 0 && s.MaintenanceBlocker() == nil {
		p.text("Maintenance history only" + p.sep() + strings.Join(m.History, ", "))
		p.text("No updater found. Retain the records for recovery.")
		return
	}
	if !m.Installed && !slices.Contains(s.Issues, "maintenance.timer-unknown") && !slices.Contains(s.Issues, "maintenance.service-unknown") {
		return
	}
	if slices.Contains(s.Issues, "maintenance.partial") {
		p.warn("Incomplete maintenance installation. Review remaining units, script and configuration with their owner.")
	}
	value := func(state string) string {
		if state == "" {
			return "unknown"
		}
		return state
	}
	boot := value(m.TimerFileState)
	if boot == "enabled-runtime" {
		boot = "disabled (runtime only)"
	}
	p.text("Maintenance timer at boot" + p.sep() + boot)
	p.text("Timer now" + p.sep() + value(m.TimerState))
	switch {
	case !m.NextRunKnown:
		p.warn("Next run" + p.sep() + "unknown")
	case m.NextRun == "":
		p.text("No next run scheduled")
		if m.Active {
			p.text("The active timer may schedule another run after the service finishes.")
		}
	default:
		if t, err := time.Parse(time.RFC3339, m.NextRun); err == nil {
			p.text("Next run" + p.sep() + t.UTC().Format("2006-01-02 15:04:05 UTC"))
		} else {
			p.warn("Next run" + p.sep() + "unknown")
		}
	}
	if m.Schedule != "" {
		p.text("Configured schedule" + p.sep() + m.Schedule)
		if m.RandomDelay != "" && m.RandomDelay != "0" {
			p.text("Random delay up to " + m.RandomDelay)
		}
	}
	p.text("Maintenance service now" + p.sep() + value(m.ServiceState))
	if m.ServiceRunning() {
		p.warn("The service can continue even if scheduling is disabled.")
	}
	if m.ServiceResult == "" || m.ServiceResult == "success" {
		p.text("Last maintenance service result" + p.sep() + value(m.ServiceResult))
	}
	if m.Disabled() && !slices.Contains(s.Issues, "maintenance.partial") {
		p.text("The updater stays installed. Retire it separately before a fresh bootstrap.")
	}
	if (m.Enabled || m.Active) && o.args[0] != "inspect" && o.host == "" && !o.all {
		p.next("Preview pausing the timer only", "sudo", installedCLI, "maintenance", "disable", "--plan")
		p.raw("")
	}
}

var checkOrder = []string{"failed", "unverified", "recommendation", "passed"}

func (p printer) counts(counts map[string]int) {
	p.text(fmt.Sprintf("%d failed, %d unverified", counts["failed"], counts["unverified"]))
	p.text(fmt.Sprintf("%d recommendations, %d passed", counts["recommendation"], counts["passed"]))
}

// Return whether the summary omitted checks that can be shown on request.
func (p printer) findings(r report, o options) bool {
	host := p.observationHeading(o, r.Host, "Health and access")
	counts := make(map[string]int)
	for _, f := range r.Findings {
		counts[f.Status]++
	}
	p.counts(counts)
	// The discovery contract sorts by check ID. Give humans urgent failures
	// first without reordering the JSON findings or dropping any counters.
	findings := slices.Clone(r.Findings)
	priority := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
	slices.SortStableFunc(findings, func(a, b discovery.Finding) int { return priority[b.Severity] - priority[a.Severity] })
	shown := 0
	for _, status := range checkOrder {
		for _, f := range findings {
			if f.Status != status {
				continue
			}
			if !o.verbose && (status == "passed" || shown >= 3 || f.ID == "remote.journals-unverified" || f.ID == "remote.credentials-unverified") {
				continue
			}
			p.raw("")
			p.title(status + " " + f.Severity + p.sep() + f.Resource)
			p.text(f.ID)
			p.text(f.Message)
			shown++
		}
	}
	if slices.ContainsFunc(r.Findings, func(f discovery.Finding) bool { return f.ID == "remote.journals-unverified" }) {
		p.warn("Credentials and journals unchecked. Check directly on " + host + ".")
	}
	return shown < len(r.Findings)
}

func (p printer) brief(b brief, verbose bool) {
	p.title("Health summary" + p.sep() + b.Role)
	counts := make(map[string]int)
	for status, checks := range b.Checks {
		for _, n := range checks {
			counts[status] += n
		}
	}
	p.counts(counts)
	p.inventory(b.CompleteDockerInventory, b.Containers)
	p.text("Observed " + b.ObservedAt.Format(time.RFC3339))
	if verbose {
		for _, status := range checkOrder {
			var ids []string
			for id := range b.Checks[status] {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				p.text(fmt.Sprintf("%s %d %s", status, b.Checks[status][id], id))
			}
		}
	}
}

func (p printer) followUp(o options) {
	switch o.args[0] {
	case "inspect":
		if destination := o.destination(); destination != "" {
			p.next("Review remote findings (shell command)", "stacksmith", "doctor", destination)
		} else if o.host != "" || o.all {
			p.next("Review this remote inventory", o.command("inspect", "--verbose")...)
		}
	case "discover", "status":
		p.next("Review health and access", o.command("doctor")...)
	case "doctor", "verify":
		if !o.verbose && (o.args[0] == "doctor" || len(o.args) == 1) {
			args := o.command(append(o.args, "--verbose")...)
			p.next("Review all checks (shell command)", withRoots(args, o.roots)...)
		}
	case "brief":
		if !o.verbose {
			p.next("Review check counts", o.command("brief", "--verbose")...)
		}
	}
}

func (p printer) fleet(rows []fleet.Result, o options) {
	// Sort a copy for people only. Keep the original agent order stable.
	rows = slices.Clone(rows)
	rank := func(r fleet.Result) int {
		if r.Error != "" || r.Code == 1 {
			return 0
		}
		if r.Code == 2 {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(rows, func(a, b fleet.Result) int { return rank(a) - rank(b) })
	var totals [3]int
	for _, r := range rows {
		totals[rank(r)]++
	}
	p.title(fmt.Sprintf("Fleet%s%d hosts", p.sep(), len(rows)))
	if o.args[0] == "export" {
		p.warn("Export incomplete. Keep the existing inventory.")
	}
	p.text(fmt.Sprintf("%d failed, %d partial, %d succeeded", totals[0], totals[1], totals[2]))
	for _, r := range rows {
		p.raw("")
		host := o
		host.host, host.all = r.Name, false
		if r.Error != "" || r.Code == 1 {
			p.warn(r.Name + p.sep() + "Failed")
			p.text(r.Error)
			if o.args[0] == "inspect" && len(r.Output) > 0 {
				// Show what was observed, clearly separated from the expected identity.
				var s discovery.Snapshot
				if json.Unmarshal(r.Output, &s) == nil {
					p.text("Expected role " + r.Role + ". Unconfirmed response follows.")
					p.snapshot(s, host, r.Code)
				}
			}
			continue
		}
		if !p.remoteResult(r, host) {
			p.warn(r.Name + p.sep() + "Cannot confirm this response. Verify the host directly.")
			continue
		}
	}
	if len(rows) == 0 || o.args[0] == "apply" || o.args[0] == "plan" {
		return
	}
	o.host, o.all = rows[0].Name, false
	if totals[0] > 0 {
		// Each failed row describes the actual step reached. A local
		// failure is no evidence of a remote SSH or Python problem.
		if o.args[0] == "export" {
			p.next("After resolving the failure, check this host", o.command("status")...)
		}
		return
	}
	p.followUp(o)
}

// Check the complete plan against the local request before reporting a
// successful row to scripts or suggesting an apply command to an operator.
func (o options) remotePlan(r fleet.Result) (plan.Plan, bool) {
	var x plan.Plan
	if r.Code != 0 || len(o.args) < 2 || len(o.args) > 3 ||
		json.Unmarshal(r.Output, &x) != nil || !x.Matches(x.ID) ||
		x.Host != r.Name || (o.host != "" && o.host != r.Name) {
		return plan.Plan{}, false
	}
	target := ""
	if len(o.args) == 3 {
		target = o.args[2]
	}
	req := x.Request
	if !isChange(req.Action) || req.Action == "plan" || req.Action != o.args[1] ||
		req.Target != target || req.Config != o.config || req.ChangesCLI() ||
		req.Tag != "" || req.Commit != "" || req.PublishedStable || len(req.Reconciled) != 0 {
		return plan.Plan{}, false
	}
	// With no explicit catalogue the remote Linux CLI selects its own cwd.
	if req.Action == "prepare" && len(o.roots) == 0 {
		return x, len(req.Catalogs) == 1 && path.IsAbs(req.Catalogs[0])
	}
	return x, slices.Equal(o.roots, req.Catalogs)
}

func (p printer) remoteResult(r fleet.Result, o options) bool {
	switch o.args[0] {
	case "export":
		apps, err := r.ExportedApps(r.Role)
		if err != nil {
			return false
		}
		p.title(r.Name + p.sep() + r.Role)
		p.text(fmt.Sprintf("%d application projects reported", len(apps)))
		if o.verbose {
			for _, app := range apps {
				p.text(app)
			}
		}
	case "status", "discover", "inspect":
		var s discovery.Snapshot
		if json.Unmarshal(r.Output, &s) != nil || s.SchemaVersion != 1 || s.Host != r.Name {
			return false
		}
		if s.Role != r.Role {
			p.warn("Expected role " + r.Role + " differs from observation. Check " + r.Name + ".")
		}
		p.snapshot(s, o, r.Code)
	case "doctor", "verify":
		if o.args[0] == "verify" && len(o.args) > 1 {
			var x catalog.Preparation
			if json.Unmarshal(r.Output, &x) != nil || x.Entry.ID != o.args[1] {
				return false
			}
			p.title(r.Name)
			p.preparation(x)
			return true
		}
		var x report
		if json.Unmarshal(r.Output, &x) != nil || x.SchemaVersion != 1 || x.Host != r.Name || x.Findings == nil {
			return false
		}
		p.findings(x, o)
	case "brief":
		var b brief
		if json.Unmarshal(r.Output, &b) != nil || b.SchemaVersion != 1 || b.Checks == nil {
			return false
		}
		p.title(r.Name)
		p.brief(b, o.verbose)
	case "plan":
		x, ok := o.remotePlan(r)
		if !ok {
			return false
		}
		p.review(x, o)
	case "apply":
		var x control.Receipt
		if json.Unmarshal(r.Output, &x) != nil || x.SchemaVersion != 1 || x.Host != r.Name || x.ID != o.id || x.Status != "applied" {
			p.warn("Apply outcome uncertain. Check the host and operation journal before acting.")
			return false
		}
		p.receipt(x, o)
	case "catalog":
		var x []catalog.Entry
		if json.Unmarshal(r.Output, &x) != nil {
			return false
		}
		p.title(r.Name)
		p.catalogue(x, o)
	case "secrets":
		var x catalog.Preparation
		if json.Unmarshal(r.Output, &x) != nil {
			return false
		}
		p.title(r.Name)
		p.preparation(x)
	default:
		return false
	}
	return true
}
