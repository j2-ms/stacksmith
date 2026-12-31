package main

import (
	"encoding/json"
	"fmt"
	"os"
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

func containersSeen(count int) string {
	if count == 1 {
		return "1 container seen"
	}
	return fmt.Sprintf("%d containers seen", count)
}

// Docker lists stopped containers too. Only give a running total when
// every container's state was reported and the list itself is complete.
func inventoryCount(s discovery.Snapshot) string {
	count := containersSeen(len(s.Containers))
	running := 0
	for _, c := range s.Containers {
		switch c.State {
		case "running":
			running++
		case "created", "restarting", "removing", "paused", "exited", "dead":
		default:
			return count
		}
	}
	if s.Docker && running < len(s.Containers) {
		count += fmt.Sprintf(", %d running", running)
	}
	return count
}

func (p printer) owners(s discovery.Snapshot) {
	for _, c := range s.Containers {
		owner := c.Owner
		if owner == "" {
			owner = "unknown"
		}
		line := c.Name + p.sep() + strings.TrimSpace(c.State+" "+c.Health) + p.sep() + "owner " + owner
		if c.Project != "" {
			line += p.sep() + "project " + c.Project
		}
		p.text(line)
	}
}

func (p printer) inventory(complete bool, count int) {
	switch {
	case complete || count > 0:
		p.text(containersSeen(count))
		if !complete {
			p.warn("Docker inventory incomplete. The total is unknown.")
		}
	default:
		p.warn("Docker inventory unavailable. The number of containers is unknown.")
	}
}

func pendingMaintenance(name string) string {
	return "Pending maintenance on " + name + ". Preserve the journal and resolve recovery first."
}

func failedMaintenance(result string) string {
	return "Last maintenance service result - " + result + ". Review the service journal."
}

func workloadProblem(c discovery.Container) string {
	problem := c.State
	if problem != "dead" && problem != "restarting" {
		if c.Health != "unhealthy" {
			return ""
		}
		problem = c.Health
	}
	return c.Name + " - " + problem + ". Check its logs."
}

// These observations have no dedicated v1 finding. Keep the evidence in
// both human views without manufacturing checks or changing the exit code.
func recoveryWarnings(s discovery.Snapshot) []string {
	var warnings []string
	if slices.ContainsFunc(s.Containers, func(c discovery.Container) bool {
		return c.Name == "portainer_agent__stacksmith_previous"
	}) {
		warnings = append(warnings, "A previous Agent remains. Preserve it and check the recovery journal.")
	}
	m := s.Maintenance
	if m.ServiceState == "failed" && (m.ServiceResult == "" || m.ServiceResult == "success") {
		warnings = append(warnings, "The maintenance service failed. Review the service journal.")
	}
	return warnings
}

// Show risks before scheduling choices, in the same order on one host and
// in the fleet list. Health checks carry additional detail on request.
func hostWarnings(s discovery.Snapshot) []string {
	var warnings []string
	m := s.Maintenance
	if s.Tailscale.AgentFunnel {
		warnings = append(warnings, "Funnel is enabled for Agent port 9001. Check public access now.")
	}
	if len(m.Pending) > 0 {
		warnings = append(warnings, pendingMaintenance(strings.Join(m.Pending, ", ")))
	}
	for _, id := range []string{"maintenance.journal-unreadable", "maintenance.lock-unavailable"} {
		if slices.Contains(s.Issues, id) {
			warnings = append(warnings, coverageGap(id))
		}
	}
	warnings = append(warnings, recoveryWarnings(s)...)
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		warnings = append(warnings, failedMaintenance(m.ServiceResult))
	}
	for _, c := range s.Containers {
		if problem := workloadProblem(c); problem != "" {
			warnings = append(warnings, problem)
		}
	}
	// Use the same diagnosis as doctor for failures without a dedicated
	// inventory warning, such as privileged containers and exposed listeners.
	for _, f := range discovery.Diagnose(s) {
		if f.Status != "failed" {
			continue
		}
		switch f.ID {
		case "network.agent.funnel", "maintenance.pending", "maintenance.service-result", "container.health", "tailscale.connected":
			continue
		}
		warnings = append(warnings, f.Resource+" - "+f.Message)
	}
	return warnings
}

// Stable machine identifiers stay available in details. For a missing
// source, say which part of this observation the reader cannot rely on.
func coverageGap(id string) string {
	switch id {
	case "maintenance.journal-unreadable":
		return "Maintenance journal unreadable. Recovery status unknown. Check for interrupted writes with the administrator."
	case "maintenance.lock-unavailable":
		return "Maintenance lock busy or unavailable. Check for a running updater."
	case "maintenance.partial":
		return "Maintenance is only partly installed. Check the remaining files with their owner."
	case "maintenance.config-invalid":
		return "Check the format of the maintenance settings."
	case "maintenance.config-unreadable":
		return "Maintenance settings could not be read."
	case "maintenance.script-unreadable":
		return "The updater script could not be read."
	case "maintenance.timer-unknown":
		return "Maintenance timer status unknown."
	case "maintenance.service-unknown":
		return "Maintenance service status unknown."
	case "docker.inspect-incomplete":
		return "Some container details could not be read."
	case "docker.metadata-incomplete":
		return "Some container metadata could not be verified."
	case "docker.inventory-changed":
		return "The container list changed during inspection."
	case "docker.unavailable", "docker.list-incomplete":
		return "The Docker container list could not be read."
	case "tailscale.status-unknown":
		return "Tailscale status unknown."
	case "tailscale.address-invalid":
		return "Check the addresses Tailscale reported."
	case "tailscale.serve-unknown":
		return "Tailscale Serve settings are unknown."
	case "remote.credentials-unverified":
		return "Credentials were not checked."
	case "remote.journals-unverified":
		return "Journals were not checked."
	case "host.unsupported":
		return "Local host checks require Linux."
	}
	return ""
}

func (p printer) dockerAdvice(o options) {
	switch {
	case o.destination() != "" || o.host != "" || o.all:
		p.text("Check the Docker service and account access on the selected host.")
	case os.Geteuid() != 0:
		p.text("Ask a host administrator to check Docker locally.")
	default:
		p.text("Check the local Docker service and socket.")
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
	if s.OS != "" && s.OS != "linux" {
		p.observationHeading(o, s.Host, "Operator workstation")
		p.warn("Local host checks require Linux. Choose a Linux host to inspect.")
		return
	}
	warnings := hostWarnings(s)
	label := "Inventory read"
	if code == 1 {
		label = "Unconfirmed inspection"
	} else if code == 2 {
		label = "Partial inspection (exit 2)"
	} else if !s.Docker || len(s.Issues) > 0 {
		label = "Incomplete inventory"
	} else if len(warnings) > 0 || s.Tailscale.Known && tailscaleGap(s.Tailscale) != "" {
		label = "Needs attention"
	}
	host := p.observationHeading(o, s.Host, label)
	m := s.Maintenance
	for _, warning := range warnings {
		p.warn(warning)
	}
	if s.Docker {
		p.text(inventoryCount(s))
	} else {
		p.inventory(false, len(s.Containers))
		p.dockerAdvice(o)
	}
	if !o.verbose && len(o.args) > 0 && o.args[0] == "discover" {
		p.owners(s)
	}
	p.tailscaleStatus(tailscaleGap(s.Tailscale))
	remote := len(o.args) > 0 && o.args[0] == "inspect"
	narrow := remote && !o.verbose && p.width < 44
	if remote {
		p.warn("Credentials and journals unchecked")
		if narrow {
			p.text("Check journals on " + host)
		} else {
			p.text("Check journals directly on " + host)
		}
	}
	for _, msg := range p.coverageGaps(s, narrow) {
		p.warn(msg)
	}
	if s.Role != "" && s.Role != "unknown" {
		label := "Observed role"
		if narrow {
			label = "Role"
		}
		p.text(label + p.sep() + s.Role)
	}
	p.maintenance(s, o)
	if o.verbose {
		p.raw("")
		p.title("Inventory details")
		p.text(s.OS + "/" + s.Arch + p.sep() + "role " + s.Role)
		if m.Installed {
			p.text("Maintenance artifacts found")
			if m.ConfigKnown {
				if m.PortainerAutoUpdate {
					p.warn("Automatic Server updates are allowed. Confirm a recoverable backup.")
				} else {
					p.text("Automatic Server updates are off.")
				}
			}
		}
		if !remote {
			// Inspections include these IDs in the health checks below.
			for _, issue := range s.Issues {
				p.text("Unchecked" + p.sep() + issue)
			}
		}
		for _, c := range s.Containers {
			p.text(c.Name + p.sep() + c.State + " " + c.Health)
			p.text("Owner" + p.sep() + c.Owner)
			if c.Project != "" {
				p.text("Project" + p.sep() + c.Project)
			}
			if c.Service != "" {
				p.text("Service" + p.sep() + c.Service)
			}
			p.text("Image" + p.sep() + c.Image)
			if c.ID != "" {
				p.text("Container ID")
				p.raw(c.ID)
			}
			if c.ImageID != "" {
				p.text("Image ID")
				p.raw(c.ImageID)
			}
		}
		if remote {
			p.raw("")
			p.findings(observedReport(s, false), o)
		}
	}
}

func tailscaleGap(t discovery.Tailscale) string {
	switch {
	case !t.Known:
		return "Tailscale status unknown"
	case !t.Connected:
		return "Tailscale disconnected"
	case len(t.IPs) == 0:
		return "Tailscale has no assigned address"
	}
	return ""
}

func (p printer) tailscaleStatus(gap string) {
	if gap != "" {
		p.warn(gap)
	} else {
		p.text("Tailscale connected")
	}
}

// Combine only equivalent gaps. An installed timer or service has
// separate evidence below, and verbose output keeps both check IDs.
func (p printer) coverageGaps(s discovery.Snapshot, narrow bool) []string {
	m := s.Maintenance
	unknownUnits := narrow && !m.Installed && slices.Contains(s.Issues, "maintenance.service-unknown") &&
		slices.Contains(s.Issues, "maintenance.timer-unknown")
	seen := map[string]bool{}
	var gaps []string
	for _, issue := range s.Issues {
		switch issue {
		case "remote.journals-unverified", "remote.credentials-unverified", "tailscale.status-unknown",
			"docker.list-incomplete", "docker.unavailable", "maintenance.journal-unreadable", "maintenance.lock-unavailable":
			continue
		case "maintenance.timer-unknown":
			if m.Installed && (!m.TimerKnown || !m.NextRunKnown) {
				continue // The timer and service states below show what is known.
			}
		case "maintenance.service-unknown":
			if m.Installed && m.ServiceState == "" {
				continue
			}
		}
		msg := coverageGap(issue)
		if unknownUnits && (issue == "maintenance.timer-unknown" || issue == "maintenance.service-unknown") {
			msg = "Maintenance service and timer unknown."
		}
		if msg == "" {
			msg = "Unchecked" + p.sep() + issue
		}
		if !seen[msg] {
			seen[msg] = true
			gaps = append(gaps, msg)
		}
	}
	return gaps
}

func (p printer) maintenance(s discovery.Snapshot, o options) {
	m := s.Maintenance
	if !m.Installed && len(m.History) > 0 && s.MaintenanceBlocker() == nil {
		p.text("Maintenance history only" + p.sep() + strings.Join(m.History, ", "))
		p.text("No updater found. Retain the records for recovery.")
		return
	}
	if !m.Installed {
		return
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
	if m.TimerKnown && (m.Enabled || m.Active) && len(o.args) > 0 && o.args[0] == "status" && o.host == "" && !o.all {
		p.next("Preview pausing the timer only", "sudo", installedCLI, "maintenance", "disable", "--plan")
	}
}

var checkOrder = []string{"failed", "unverified", "recommendation", "passed"}

func (p printer) counts(counts map[string]int) {
	p.text(fmt.Sprintf("%d failed, %d unverified", counts["failed"], counts["unverified"]))
	noun := "recommendations"
	if counts["recommendation"] == 1 {
		noun = "recommendation"
	}
	p.text(fmt.Sprintf("%d %s, %d passed", counts["recommendation"], noun, counts["passed"]))
}

func (r report) workstation() bool {
	return r.snapshot != nil && r.snapshot.OS != "" && r.snapshot.OS != "linux"
}

// An unknown role alone says nothing about whether it is safe to set up a
// Server. Even an empty, fully observed host needs a separate readiness check.
func (r report) possibleNewServer() bool {
	s := r.snapshot
	if s == nil || s.OS != "linux" || !s.Docker || len(s.Containers) != 0 || s.Role != "unknown" ||
		len(s.Issues) != 0 || s.MaintenanceBlocker() != nil || len(s.Maintenance.History) > 0 ||
		!s.Tailscale.Known || !s.Tailscale.Connected || len(s.Tailscale.IPs) == 0 || !s.Tailscale.ServeKnown {
		return false
	}
	return len(r.Findings) > 0 && !slices.ContainsFunc(r.Findings, func(f discovery.Finding) bool {
		return f.Status != "passed" || f.ID == "adoption.baseline"
	})
}

func (p printer) health(r report, o options) {
	more := p.findings(r, o)
	if r.workstation() {
		p.next("See how to inspect a Linux host", "stacksmith", "inspect", "--help")
		return
	}
	if len(o.args) == 1 && o.args[0] == "verify" {
		p.text("Host checks only. Name an app to check its prepared files.")
	}
	if len(o.args) == 1 && o.args[0] == "doctor" && o.host == "" && !o.all && r.possibleNewServer() {
		p.next("Planning a new Server here? Check readiness first", "stacksmith", "init", "server", "--check")
	}
	if more {
		p.followUp(o)
	}
}

func checkPriority(f discovery.Finding) int {
	switch {
	case f.Status == "failed" && f.Severity == "critical":
		return 0
	case f.ID == "maintenance.pending" || f.ID == "maintenance.journal-unreadable" || f.ID == "maintenance.lock-unavailable":
		return 1
	case f.ID == "maintenance.service-result":
		return 2
	case f.ID == "container.health":
		return 3
	case f.Status == "failed":
		return 4
	case f.Status == "unverified" && f.ID == "inventory.docker":
		return 5
	}
	return 6 + slices.Index(checkOrder, f.Status)
}

// Prefer the specific observed failure over a list of possible symptoms.
// Installed remote CLIs return the findings alone, without the snapshot.
func (r report) problem(f discovery.Finding) string {
	if r.snapshot == nil || f.Status != "failed" {
		return ""
	}
	switch f.ID {
	case "maintenance.pending":
		return pendingMaintenance(f.Resource)
	case "maintenance.service-result":
		return failedMaintenance(r.snapshot.Maintenance.ServiceResult)
	case "container.health":
		for _, c := range r.snapshot.Containers {
			if c.Name == f.Resource {
				return workloadProblem(c)
			}
		}
	}
	return ""
}

// A remote doctor report can establish a gap without supplying counts.
func (p printer) reportInventory(r report, o options) {
	if r.workstation() {
		p.text("Linux container checks did not run here.")
		return
	}
	if s := r.snapshot; s != nil {
		p.inventory(s.Docker, len(s.Containers))
		if s.Docker {
			return
		}
	} else {
		p.inventory(false, 0)
	}
	p.dockerAdvice(o)
}

// Human summaries can group related gaps. Details retain the check IDs,
// severity and affected resources. JSON retains the original check order.
func (p printer) findings(r report, o options) bool {
	// A verbose inspection has just printed the host, recovery warnings,
	// inventory and role from this observation. Include every check once.
	afterInventory := len(o.args) != 0 && o.args[0] == "inspect"
	host := r.Host
	if afterInventory {
		p.title("Health and access")
	} else {
		host = p.observationHeading(o, r.Host, "Health and access")
	}
	if r.workstation() {
		p.warn("This is a workstation. Choose a Linux host to inspect.")
		if !o.verbose {
			return len(r.Findings) != 0
		}
	}
	if len(r.Findings) == 0 {
		p.warn("No checks reported. Verify the host directly.")
		return false
	}
	if !afterInventory && r.snapshot != nil {
		for _, warning := range recoveryWarnings(*r.snapshot) {
			p.warn(warning)
		}
	}
	counts := make(map[string]int)
	showInventory := r.snapshot != nil
	for _, f := range r.Findings {
		counts[f.Status]++
		if f.ID == "inventory.docker" && f.Status == "unverified" {
			showInventory = true
		}
	}
	findings := slices.Clone(r.Findings)
	priority := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
	slices.SortStableFunc(findings, func(a, b discovery.Finding) int {
		if diff := checkPriority(a) - checkPriority(b); diff != 0 {
			return diff
		}
		return priority[b.Severity] - priority[a.Severity]
	})
	const limit = 3
	shown, omitted := 0, 0
	credentials, journals := false, false
	inventoryShown, details := false, false
	for _, f := range findings {
		if !o.verbose {
			switch f.ID {
			case "remote.journals-unverified", "remote.credentials-unverified":
				if f.Status == "unverified" {
					credentials = credentials || f.ID == "remote.credentials-unverified"
					journals = journals || f.ID == "remote.journals-unverified"
					continue
				}
			case "docker.unavailable", "docker.list-incomplete":
				if showInventory && f.Status == "unverified" {
					continue // inventory.docker describes the missing count.
				}
			}
			if f.Status == "passed" {
				continue
			}
			// A long list must never hide a failed check or a recovery
			// blocker. Passed checks are already counted in the summary.
			if shown >= limit && f.Status != "failed" && checkPriority(f) > 1 && f.ID != "inventory.docker" {
				omitted++
				continue
			}
		}
		details = details || f.Message != ""
		shown++
		if !o.verbose {
			if problem := r.problem(f); problem != "" {
				p.warn(problem)
				continue
			}
		}
		if f.ID == "inventory.docker" && showInventory {
			inventoryShown = true
			if o.verbose {
				p.text(checkTitle(f.Status) + p.sep() + f.ID)
			}
			if !afterInventory {
				p.reportInventory(r, o)
			}
			continue
		}
		if gap := coverageGap(f.ID); gap != "" && f.Status == "unverified" {
			if o.verbose {
				p.text("Unverified" + p.sep() + f.ID)
			}
			if !afterInventory {
				p.warn(gap)
			}
			continue
		}
		if o.verbose {
			p.title(checkTitle(f.Status) + " " + f.Severity + p.sep() + f.Resource)
			p.text(f.ID)
		} else if f.Resource != "" && f.Resource != host && f.Resource != r.Host {
			p.title(checkTitle(f.Status) + p.sep() + f.Resource)
		}
		if problem := r.problem(f); problem != "" {
			p.text(problem)
		} else if f.Message != "" {
			p.text(f.Message)
		} else if !o.verbose {
			p.text(f.ID)
		}
	}
	if credentials || journals {
		gap := "Credentials and journals unchecked."
		if !journals {
			gap = coverageGap("remote.credentials-unverified")
		} else if !credentials {
			gap = coverageGap("remote.journals-unverified")
		}
		p.warn(gap + " Check directly on " + host + ".")
		details = true
	}
	if !afterInventory && showInventory && !inventoryShown {
		p.reportInventory(r, o)
	}
	if !afterInventory && r.snapshot != nil {
		switch {
		case r.snapshot.Role != "" && r.snapshot.Role != "unknown":
			p.text("Observed role" + p.sep() + r.snapshot.Role)
		case r.snapshot.Maintenance.Installed:
			p.text("Maintenance files or services were found.")
		case len(r.snapshot.Maintenance.History) > 0:
			p.text("Keep the maintenance records for recovery.")
		}
	}
	p.counts(counts)
	if omitted > 0 {
		if omitted == 1 {
			p.text("1 more check. Use --verbose for details.")
		} else {
			p.text(fmt.Sprintf("%d more checks. Use --verbose for details.", omitted))
		}
		details = true
	}
	return !o.verbose && details
}

func checkTitle(status string) string {
	switch status {
	case "failed":
		return "Failed"
	case "unverified":
		return "Unverified"
	case "recommendation":
		return "Recommendation"
	case "passed":
		return "Passed"
	}
	return "Unknown result"
}

func (p printer) brief(b brief, verbose bool) {
	if b.Checks["unverified"]["host.unsupported"] > 0 {
		p.warn("Local health checks require Linux. Use --host NAME or --fleet with an inventory of installed Linux hosts.")
		if !verbose {
			return
		}
	}
	p.title("Health summary" + p.sep() + b.Role)
	p.counts(briefCounts(b))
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

func briefCounts(b brief) map[string]int {
	counts := make(map[string]int)
	for status, checks := range b.Checks {
		for _, n := range checks {
			counts[status] += n
		}
	}
	return counts
}

func (p printer) followUp(o options) {
	remote := o.host != "" || o.all
	if remote && !safeInventoryPath(o.inventory) {
		return
	}
	usingSSH := ""
	if remote || o.destination() != "" {
		usingSSH = " over a new SSH connection"
		if o.all {
			usingSSH = " with new SSH connections to the fleet"
		}
	}
	switch o.args[0] {
	case "inspect":
		if o.verbose {
			return
		}
		if destination := o.destination(); destination != "" {
			p.next("Check findings"+usingSSH, "stacksmith", "doctor", destination)
		} else if remote {
			p.next("Inspect again for details"+usingSSH, o.command("inspect", "--verbose")...)
		}
	case "discover", "status":
		p.next("Check health and access"+usingSSH, o.command("doctor")...)
	case "doctor", "verify":
		if !o.verbose && (o.args[0] == "doctor" || len(o.args) == 1) {
			args := o.command(slices.Concat(o.args, []string{"--verbose"})...)
			p.next("Run all checks again with details"+usingSSH, withRoots(args, o.roots)...)
		}
	case "brief":
		if !o.verbose {
			p.next("Check counts again"+usingSSH, o.command("brief", "--verbose")...)
		}
	}
}

// Only the human diagnostics stream receives this partial view. The command
// still fails, and scripts retain their single cancellation error document.
func (p printer) interruptedFleet(rows []fleet.Result, o options) {
	var attempted []fleet.Result
	var unchecked []string
	for _, row := range rows {
		if row.Error == fleet.NotStarted {
			unchecked = append(unchecked, row.Name)
		} else {
			attempted = append(attempted, row)
		}
	}
	if len(unchecked) != 0 {
		p.warn("Not checked" + p.sep() + strings.Join(unchecked, ", "))
	}
	if len(attempted) != 0 {
		p.title("Results before interruption")
		p.guided = true
		p.fleetReport(attempted, o, true)
	}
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
		req.Tag != "" || req.Commit != "" || req.PublishedStable || req.Candidate || len(req.Reconciled) != 0 {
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
		if r.Code == 2 {
			p.warn("Partial report. Check coverage on this host.")
		}
		p.text(fmt.Sprintf("%d application projects reported", len(apps)))
		if o.verbose {
			for _, app := range apps {
				p.text(app)
			}
		}
	case "verify":
		if len(o.args) != 2 {
			return false
		}
		var x catalog.Preparation
		if json.Unmarshal(r.Output, &x) != nil || x.Entry.ID != o.args[1] {
			return false
		}
		p.title(r.Name)
		p.preparation(x, o)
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
		p.catalogue(x, o, "")
	case "secrets":
		var x catalog.Preparation
		if json.Unmarshal(r.Output, &x) != nil {
			return false
		}
		p.title(r.Name)
		p.preparation(x, o)
	default:
		return false
	}
	return true
}
