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

func (p printer) containers(s discovery.Snapshot, verbose bool) {
	for _, c := range s.Containers {
		owner := c.Owner
		if owner == "" {
			owner = "unknown"
		}
		state := strings.TrimSpace(c.State + " " + c.Health)
		if state == "" {
			state = "state unknown"
		}
		line := c.Name + p.sep() + state + p.sep() + "owner " + owner
		if c.Project != "" {
			line += p.sep() + "project " + c.Project
		}
		if verbose && c.Service != "" {
			line += p.sep() + "service " + c.Service
		}
		p.text(line)
		if !verbose {
			continue
		}
		if c.Image != "" {
			p.raw("Image: " + c.Image)
		}
		if c.ID != "" {
			p.raw("Container ID: " + c.ID)
		}
		if c.ImageID != "" {
			p.raw("Image ID: " + c.ImageID)
		}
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

const pendingMaintenanceAdvice = "Preserve the journal and rollback containers. Resolve recovery first."

func failedMaintenance(result string) string {
	return "Last maintenance service result: " + result + ". Review the service journal."
}

func workloadState(c discovery.Container) string {
	problem := c.State
	if problem != "dead" && problem != "restarting" {
		if c.Health != "unhealthy" {
			return ""
		}
		problem = c.Health
	}
	return problem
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

// An active timer may still need a pause during recovery. Keep these
// warnings together in status, the fleet list and the schedule view.
func maintenanceWarnings(s discovery.Snapshot) []string {
	var warnings []string
	m := s.Maintenance
	if len(m.Pending) > 0 {
		warnings = append(warnings, "Pending maintenance on "+strings.Join(m.Pending, ", ")+". "+pendingMaintenanceAdvice)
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
	return warnings
}

// Show risks before scheduling choices, in the same order on one host and
// in the fleet list. Health checks carry additional detail on request.
func hostWarnings(s discovery.Snapshot) []string {
	var warnings []string
	if s.Tailscale.AgentFunnel {
		warnings = append(warnings, "Funnel is enabled for Agent port 9001. Check public access now.")
	}
	warnings = append(warnings, maintenanceWarnings(s)...)
	problems := map[string][]string{}
	for _, c := range s.Containers {
		if problem := workloadState(c); problem != "" {
			problems[problem] = append(problems[problem], c.Name)
		}
	}
	for _, state := range []string{"dead", "restarting", "unhealthy"} {
		if names := problems[state]; len(names) > 0 {
			warnings = append(warnings, strings.Join(names, ", ")+": "+state+". Check container logs.")
		}
	}
	// Use the same diagnosis as doctor for failures without a dedicated
	// inventory warning, such as privileged containers and exposed listeners.
	// Diagnose sorts by check and resource. List the affected containers
	// together only while the failure and its advice stay the same.
	for findings := discovery.Diagnose(s); len(findings) != 0; {
		f := findings[0]
		findings = findings[1:]
		if f.Status != "failed" {
			continue
		}
		switch f.ID {
		case "network.agent.funnel", "maintenance.pending", "maintenance.service-result", "container.health", "tailscale.connected":
			continue
		}
		names := []string{f.Resource}
		for len(findings) != 0 && findings[0].ID == f.ID && findings[0].Status == f.Status && findings[0].Message == f.Message {
			names = append(names, findings[0].Resource)
			findings = findings[1:]
		}
		warnings = append(warnings, strings.Join(names, ", ")+": "+f.Message)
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
		return "Cannot confirm a complete maintenance installation. Check the files with their owner."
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
		return "Host checks require Linux."
	}
	return ""
}

func (p printer) dockerAdvice(o options) {
	switch {
	case o.host != "" || o.all:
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
		p.observationHeading(o, s.Host, coverageGap("host.unsupported"))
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
	p.observationHeading(o, s.Host, label)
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
		p.containers(s, false)
	}
	p.tailscaleStatus(tailscaleGap(s.Tailscale))
	for _, msg := range p.coverageGaps(s) {
		p.warn(msg)
	}
	if s.Role != "" && s.Role != "unknown" {
		p.field("Observed role", s.Role)
	} else if s.Docker && len(s.Containers) > 0 {
		p.text("No Portainer role detected.")
	}
	p.maintenance(s, o)
	if o.verbose {
		p.heading("Inventory details")
		p.text(strings.Trim(s.OS+"/"+s.Arch, "/"))
		// Unknown IDs were shown verbatim with their warnings above.
		var ids []string
		for _, issue := range s.Issues {
			if coverageGap(issue) != "" && !slices.Contains(ids, issue) {
				ids = append(ids, issue)
			}
		}
		if len(ids) > 0 {
			p.text("Unchecked")
			for _, issue := range ids {
				p.raw(issue)
			}
		}
		if !s.Docker && s.Role == "unknown" && o.host == "" {
			p.text("Portainer role unknown.")
		}
		p.containers(s, true)
	}
	if len(o.args) != 0 && o.args[0] == "status" && o.host == "" && !o.all {
		p.scheduleAdvice(s)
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
func (p printer) coverageGaps(s discovery.Snapshot) []string {
	m := s.Maintenance
	unknownUnits := !m.Installed && slices.Contains(s.Issues, "maintenance.service-unknown") &&
		slices.Contains(s.Issues, "maintenance.timer-unknown")
	seen := map[string]bool{}
	var gaps []string
	for _, issue := range s.Issues {
		switch issue {
		case "tailscale.status-unknown", "docker.list-incomplete", "docker.unavailable",
			"maintenance.journal-unreadable", "maintenance.lock-unavailable":
			continue
		case "maintenance.timer-unknown":
			if m.Installed && (!m.TimerKnown || !m.NextRunKnown) {
				continue // The timer and service states below show what is known.
			}
		case "maintenance.service-unknown":
			if m.Installed && m.ServiceState == "" {
				continue
			}
		case "maintenance.partial":
			// If both units are present, an unreadable file can account
			// for the whole gap. Don't also imply something was removed.
			config := slices.Contains(s.Issues, "maintenance.config-unreadable") || slices.Contains(s.Issues, "maintenance.config-invalid")
			script := slices.Contains(s.Issues, "maintenance.script-unreadable")
			if m.Installed && m.TimerKnown && m.TimerState != "" && m.TimerState != "absent" &&
				m.ServiceState != "" && m.ServiceState != "absent" && (config || script) &&
				(m.ConfigKnown || config) && (m.ScriptSHA256 != "" || script) {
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
	if m.PortainerAutoUpdate {
		p.warn("Automatic Server updates can run without a backup. Verify an independent backup first.")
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
	if calendar := m.Schedule; calendar != "" {
		// Translate only an exact daily UTC rule. A custom calendar can have
		// several rules, and none of them establishes an actual next run.
		const daily = "*-*-* 15:04:05 UTC"
		if t, err := time.Parse(daily, calendar); err == nil && t.Format(daily) == calendar {
			calendar = "daily at " + strings.TrimSuffix(t.Format("15:04:05"), ":00") + " UTC"
		}
		p.text("Configured schedule" + p.sep() + calendar)
		if delay := m.RandomDelay; delay != "" && delay != "0" {
			if minutes, ok := strings.CutSuffix(delay, "min"); ok && minutes != "" && strings.Trim(minutes, "0123456789") == "" {
				delay = minutes + " minute"
				if minutes != "1" {
					delay += "s"
				}
			}
			p.text("Random delay up to " + delay)
		}
	}
	p.text("Maintenance service now" + p.sep() + value(m.ServiceState))
	if m.ServiceRunning() {
		p.warn("A running update can continue after a pause.")
	}
	if m.ServiceResult == "" || m.ServiceResult == "success" {
		p.text("Last maintenance service result" + p.sep() + value(m.ServiceResult))
	}
	if o.verbose && m.ConfigKnown && !m.PortainerAutoUpdate {
		p.text("Automatic Server updates are off.")
	}
	if m.Disabled() && !slices.Contains(s.Issues, "maintenance.partial") {
		p.text("The updater stays installed.")
		if s.Role == "unknown" {
			p.text("Retire it separately before a fresh setup.")
		}
	}
}

var checkOrder = []string{"failed", "unverified", "recommendation", "passed"}

func (p printer) counts(counts map[string]int, order []string) {
	var parts []string
	for _, status := range order {
		if n := counts[status]; n > 0 {
			parts = append(parts, checkCount(status, n))
		}
	}
	if len(parts) == 0 {
		p.warn("No checks reported.")
		return
	}
	p.text(strings.Join(parts, ", "))
}

func (r report) workstation() bool {
	if r.snapshot != nil {
		return r.snapshot.OS != "" && r.snapshot.OS != "linux"
	}
	// Installed CLIs return findings without a snapshot.
	return slices.ContainsFunc(r.Findings, func(f discovery.Finding) bool {
		return f.ID == "host.unsupported" && f.Status == "unverified"
	})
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
		p.workstationAdvice(o)
		return
	}
	if len(o.args) == 1 && o.args[0] == "verify" {
		p.text("Host checks only. Name an app to check its prepared files.")
	}
	if s := r.snapshot; s != nil && (s.Role == "server" || s.Role == "combined") {
		p.text("Check Portainer browser sign-in separately.")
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
	case f.Status == "failed" && f.ID == "maintenance.pending":
		return 1
	case f.ID == "maintenance.service-result":
		return 2
	case f.ID == "container.health":
		return 3
	case f.Status == "failed":
		return 4
	case f.Status == "unverified" && (f.ID == "maintenance.journal-unreadable" || f.ID == "maintenance.lock-unavailable"):
		return 5
	case f.Status == "unverified" && f.ID == "inventory.docker":
		return 6
	}
	return 7 + slices.Index(checkOrder, f.Status)
}

// Prefer the specific observed failure over a list of possible symptoms.
// Installed remote CLIs return the findings alone, without the snapshot.
func (r report) problem(f discovery.Finding) string {
	if r.snapshot == nil || f.Status != "failed" {
		return ""
	}
	switch f.ID {
	case "maintenance.pending":
		return pendingMaintenanceAdvice
	case "maintenance.service-result":
		if result := r.snapshot.Maintenance.ServiceResult; result != "" {
			return result + ". Review the service journal."
		}
	case "tailscale.connected":
		if gap := tailscaleGap(r.snapshot.Tailscale); gap != "" {
			return gap + ". Check the Tailscale service and address on this host."
		}
	}
	return ""
}

// A remote doctor report can establish a gap without supplying counts.
func (p printer) reportInventory(r report, o options) {
	if r.workstation() {
		return
	}
	if s := r.snapshot; s != nil {
		p.inventory(s.Docker, len(s.Containers))
		if s.Docker {
			return
		}
	} else if slices.ContainsFunc(r.Findings, func(f discovery.Finding) bool {
		return f.ID == "docker.inspect-incomplete" || f.ID == "docker.metadata-incomplete" || f.ID == "docker.inventory-changed"
	}) {
		// The installed host read a list but could not confirm every
		// entry. Its doctor response carries no trustworthy count.
		p.warn("Docker inventory incomplete. The number of containers is unknown.")
	} else {
		p.inventory(false, 0)
	}
	p.dockerAdvice(o)
}

func (p printer) brief(b brief, verbose bool) {
	p.hostBrief("", b, verbose, false)
}

func (p printer) hostBrief(host string, b brief, verbose, partial bool) {
	if host == "" && b.Checks["unverified"]["host.unsupported"] > 0 {
		p.warn("Local health checks require Linux.")
		return
	}
	title := "Health summary"
	if host != "" {
		title = host + p.sep() + title
	}
	if b.Role == "unknown" {
		title += p.sep() + "Portainer role unknown"
	} else if b.Role != "" {
		title += p.sep() + b.Role
	}
	if partial {
		title += p.sep() + "partial"
	}
	p.title(title)
	p.counts(briefCounts(b), checkOrder)
	p.briefWarnings(b)
	p.inventory(b.CompleteDockerInventory, b.Containers)
	if !b.ObservedAt.IsZero() {
		p.text("Observed " + b.ObservedAt.UTC().Format("2 Jan 2006, 15:04:05 UTC"))
	}
	if verbose {
		for _, status := range checkOrder {
			var ids []string
			for id := range b.Checks[status] {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				p.raw(fmt.Sprintf("%s %d %s", status, b.Checks[status][id], id))
			}
		}
	}
}

// Keep urgent failures visible even when the brief omits resource names.
func (p printer) briefWarnings(b brief) {
	if b.Checks["unverified"]["host.unsupported"] > 0 {
		p.warn(coverageGap("host.unsupported"))
	}
	if b.Checks["failed"]["network.agent.funnel"] > 0 {
		p.warn("Funnel is enabled for port 9001. Check public access now.")
	}
	if b.Checks["failed"]["maintenance.pending"] > 0 {
		p.warn("Maintenance interrupted. Preserve the journal before further updates.")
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

func needsHealthCheck(s discovery.Snapshot, code int) bool {
	return code == 2 || !s.Docker || len(s.Issues) != 0 || tailscaleGap(s.Tailscale) != "" ||
		slices.ContainsFunc(discovery.Diagnose(s), func(f discovery.Finding) bool { return f.Status != "passed" })
}

func (p printer) snapshotAdvice(s discovery.Snapshot, o options, code int) {
	if needsHealthCheck(s, code) {
		p.followUp(o)
	}
}

func (p printer) briefAdvice(b brief, o options) {
	if !b.CompleteDockerInventory || len(b.Checks["failed"])+len(b.Checks["unverified"])+len(b.Checks["recommendation"]) != 0 {
		p.followUp(o)
	}
}

func (p printer) followUp(o options) {
	remote := o.host != "" || o.all
	if remote && o.args[0] != "brief" && !safeInventoryPath(o.inventory) {
		return
	}
	usingSSH := ""
	if remote {
		usingSSH = " over a new SSH connection"
		if o.all {
			usingSSH = " with a new SSH connection per host"
		}
	}
	switch o.args[0] {
	case "discover", "status":
		p.next("Check health and access"+usingSSH, o.command("doctor")...)
	case "doctor", "verify":
		if !o.verbose && (o.args[0] == "doctor" || len(o.args) == 1) {
			args := o.command(slices.Concat(o.args, []string{"--verbose"})...)
			p.next("Show severity and check IDs"+usingSSH, withRoots(args, o.roots)...)
		}
	case "brief":
		p.investigateBrief(o, usingSSH)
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
	if o.args[0] == "brief" {
		p.text(briefPrivacy)
	}
	if len(attempted) == 0 {
		p.title("Interrupted before any host was checked.")
		if o.verbose && o.inventory != defaultInventory {
			p.inventorySource(o)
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

// SSH may have saved a review even when its reply was lost. Never offer
// approval from an interrupted selection or rely on an unverified reply.
func (p printer) interruptedPreviews(rows []fleet.Result, o options) {
	p.title("Preview interrupted. No changes requested.")
	if o.verbose && o.inventory != defaultInventory {
		p.inventorySource(o)
	}
	var saved, unknown, skipped []string
	for _, r := range rows {
		switch {
		case r.Error == fleet.NotStarted || strings.Contains(r.Error, "No remote request sent."):
			skipped = append(skipped, r.Name)
		default:
			if _, ok := o.remotePlan(r); ok {
				saved = append(saved, r.Name)
			} else {
				unknown = append(unknown, r.Name)
			}
		}
	}
	if len(saved) > 0 {
		p.field("Review saved", strings.Join(saved, ", "))
	}
	if len(unknown) > 0 {
		p.warn("Review unconfirmed" + p.sep() + strings.Join(unknown, ", "))
	}
	if len(skipped) > 0 {
		p.field("Not contacted", strings.Join(skipped, ", "))
	}
	if len(saved)+len(unknown) > 0 {
		p.text("Check saved work on each contacted host before starting over")
		p.raw(sudoCLI + "work --verbose")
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

func (p printer) unconfirmedApply(host string, o options) {
	p.title(host + p.sep() + "Apply outcome uncertain")
	p.text("Do not replay the plan. Sign in to this host and check saved work and the operation journal.")
	if plan.ValidID.MatchString(o.id) {
		p.raw(sudoCLI + "work " + o.id)
	}
	p.raw("/var/lib/stacksmith/operations.jsonl")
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
		if len(apps) == 1 {
			p.text("1 application project reported")
		} else {
			p.text(fmt.Sprintf("%d application projects reported", len(apps)))
		}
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
		if r.Code != 0 || json.Unmarshal(r.Output, &x) != nil || x.SchemaVersion != 1 || x.Host != r.Name || x.ID != o.id || x.Status != "applied" || x.Action == "" {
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
