package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

// Names belong to Stacksmith. The wire identifiers stay stable even when a
// description changes. Keep recommendations separate from failed checks.
var checkNames = map[string]string{
	"adoption.baseline":                    "Recorded baseline",
	"agent.management-connectivity":        "Authenticated Agent connection",
	"agent.secret":                         "Agent shared secret",
	"container.capabilities":               "Container capabilities",
	"container.docker-socket":              "Docker socket access",
	"container.health":                     "Container health",
	"container.privileged":                 "Privileged container",
	"container.writable-host-root":         "Write access to the host",
	"docker.inspect-incomplete":            "Container details",
	"docker.inventory-changed":             "Container list consistency",
	"docker.list-incomplete":               "Container list",
	"docker.metadata-incomplete":           "Container metadata",
	"docker.unavailable":                   "Docker access",
	"host.unsupported":                     "Linux host",
	"inventory.docker":                     "Docker inventory",
	"maintenance.config-invalid":           "Maintenance settings format",
	"maintenance.config-unreadable":        "Maintenance settings",
	"maintenance.journal-unreadable":       "Maintenance journal",
	"maintenance.lock-unavailable":         "Maintenance lock",
	"maintenance.partial":                  "Maintenance installation",
	"maintenance.pending":                  "Interrupted maintenance",
	"maintenance.portainer-without-backup": "Server backup protection",
	"maintenance.project-ownership":        "Managed file ownership",
	"maintenance.script-unreadable":        "Updater script",
	"maintenance.service-result":           "Last maintenance run",
	"maintenance.service-unknown":          "Maintenance service",
	"maintenance.timer-inactive":           "Scheduled maintenance",
	"maintenance.timer-unknown":            "Maintenance timer",
	"network.agent.forward":                "Private Agent forwarding",
	"network.agent.funnel":                 "Public Agent access",
	"network.agent.loopback":               "Local Agent listener",
	"network.agent.unrestricted-bind":      "Agent listener exposure",
	"network.host":                         "Host networking",
	"network.shared-bridge":                "Shared application network",
	"network.wildcard-bind":                "Published port access",
	"remote.credentials-unverified":        "Remote credentials",
	"remote.journals-unverified":           "Remote journals",
	"tailscale.address-invalid":            "Tailscale address",
	"tailscale.connected":                  "Tailscale connection",
	"tailscale.serve-unknown":              "Tailscale Serve settings",
	"tailscale.status-unknown":             "Tailscale status",
	"traefik.dashboard":                    "Traefik dashboard access",
	"traefik.insecure-api":                 "Traefik API access",
}

func checkName(f discovery.Finding, host string) string {
	name := checkNames[f.ID]
	if name == "" {
		name = "Unrecognized check"
	}
	if f.Resource != "" && (f.Resource != host || f.ID == "maintenance.pending" || strings.HasPrefix(f.ID, "container.")) {
		name += ": " + f.Resource
	}
	return name
}

func (r report) evidence(f discovery.Finding) string {
	if f.Status == "passed" && (f.Message == "" || f.ID == "tailscale.connected" && f.Message == "Connected.") {
		return "" // The result already says this. No follow-up is needed.
	}
	if problem := r.problem(f); problem != "" {
		return problem
	}
	if f.Status == "unverified" {
		switch f.ID {
		case "adoption.baseline":
			return "Ask the administrator to check the saved baseline and current inventory."
		case "inventory.docker":
			return "Wait for a complete inventory before setup or recording a baseline."
		case "maintenance.journal-unreadable":
			return "An update may be unfinished. Have an administrator check the journal before upgrading."
		case "maintenance.timer-unknown", "maintenance.service-unknown":
			return "Check the systemd units before changing the schedule."
		case "maintenance.config-invalid", "maintenance.config-unreadable", "maintenance.script-unreadable":
			return coverageGap(f.ID) + " Ask the administrator to verify the updater before running it."
		case "tailscale.serve-unknown", "tailscale.address-invalid", "tailscale.status-unknown":
			return "Check Tailscale on this host before relying on private access."
		case "traefik.dashboard":
			return "Check the middleware and external access policy with the owner."
		}
		if gap := coverageGap(f.ID); gap != "" {
			return gap
		}
	}
	// A remote diagnostic with control sequences cannot be displayed
	// faithfully. Keep the finding and give safe advice from its check ID.
	if f.Message != clean(f.Message) {
		if f.ID == "network.agent.funnel" && f.Status == "failed" {
			return "Check Tailscale Funnel on port 9001 now. Restrict Agent access to the private network."
		}
		return "Check this resource on the host. Its diagnostic contains control characters."
	}
	if f.ID == "tailscale.connected" && f.Status == "failed" && f.Message != "" {
		return f.Message + " Check the Tailscale service and address on this host."
	}
	if f.Message != "" {
		return f.Message
	}
	return "No supporting details reported. Check this resource on the host."
}

// Supply every counted observation, including passes. Add evidence to its
// own row so a long report never separates a problem from its explanation.
// Never reorder or mutate the structured report supplied to scripts.
func (p printer) findings(r report, o options) bool {
	if r.snapshot != nil && r.workstation() {
		p.observationHeading(o, r.Host, coverageGap("host.unsupported"))
		return false
	}
	host := p.observationHeading(o, r.Host, "Health and access")
	return p.healthChecks(r, o, host)
}

// Only the two routine host checks can share a result. Keep separate rows
// for baselines, named resources and reports with missing checks.
func routinePasses(findings []discovery.Finding, host string) bool {
	if len(findings) != 2 {
		return false
	}
	var docker, tailscale bool
	for _, f := range findings {
		if f.Resource != host || f.Status != "passed" {
			return false
		}
		docker = docker || f.ID == "inventory.docker"
		tailscale = tailscale || f.ID == "tailscale.connected"
	}
	return docker && tailscale
}

func (p printer) healthChecks(r report, o options, host string) bool {
	if len(r.Findings) == 0 {
		p.warn("No checks reported. Docker inventory unknown. Check the host directly.")
		return false
	}
	findings := slices.Clone(r.Findings)
	priority := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
	slices.SortStableFunc(findings, func(a, b discovery.Finding) int {
		if diff := checkPriority(a) - checkPriority(b); diff != 0 {
			return diff
		}
		return priority[b.Severity] - priority[a.Severity]
	})
	// A local snapshot lets us name the exact condition in each row and
	// give the shared advice once. Installed hosts send only their findings.
	conditions := make(map[string]string)
	if r.snapshot != nil {
		for _, c := range r.snapshot.Containers {
			if state := workloadState(c); state != "" {
				conditions[c.Name] = state
			}
		}
	}
	var checks []cli.Check
	var recommendations []string
	var inventory string
	var needsReview bool
	var lastStatus, lastDetail string
	routine := routinePasses(findings, host)
	if o.verbose && !routine {
		counts := make(map[string]int)
		for _, f := range findings {
			counts[f.Status]++
		}
		p.counts(counts, checkOrder)
	}
	for i, f := range findings {
		needsReview = needsReview || f.Status != "passed"
		if f.ID == "inventory.docker" {
			inventory = f.Status
		}
		name := checkName(f, host)
		var detail string
		if state := conditions[f.Resource]; f.ID == "container.health" && state != "" {
			name += ": " + state
			detail = "Check its logs."
		} else if f.Status != "passed" || o.verbose && f.ID != "inventory.docker" {
			detail = r.evidence(f)
		}
		// Adjacent checks can need the same advice, for example a service
		// and timer that couldn't be read. Keep every name and check ID.
		repeated := detail != "" && lastStatus == f.Status && lastDetail == detail
		lastStatus, lastDetail = f.Status, detail
		if repeated {
			detail = ""
		}
		if o.verbose {
			// A check ID must survive copying from even a 20-column SSH
			// window. Wrapping it inside the check name can change the ID.
			if !repeated && (i > 0 || !routine) {
				p.raw("")
			}
			p.title(explanationLabel(f.Status) + " " + name)
			id := "Check ID: " + f.ID
			if f.Severity != "" {
				id += " (" + f.Severity + ")"
			}
			p.raw(id)
			if detail != "" {
				p.text(detail)
			}
			continue
		}
		if checkNames[f.ID] == "" {
			name += " (" + f.ID + ")"
		}
		if f.Status == "recommendation" {
			if detail != "" {
				name += ". " + detail
			}
			recommendations = append(recommendations, name)
			continue
		}
		checks = append(checks, cli.Check{Name: name, Result: cli.Result(f.Status), Detail: detail})
	}
	if routine && !o.verbose {
		p.field("2 checks passed", checks[0].Name+" and "+checks[1].Name)
	} else {
		p.sections(cli.Section{Checks: checks})
	}
	if len(recommendations) > 0 {
		p.heading(checkCount("recommendation", len(recommendations)))
		for _, item := range recommendations {
			p.text(item)
		}
	}
	if r.snapshot != nil {
		for _, warning := range recoveryWarnings(*r.snapshot) {
			p.warn(warning)
		}
		p.reportInventory(r, o)
		s := r.snapshot
		switch {
		case s.Role != "" && s.Role != "unknown":
			p.field("Observed role", s.Role)
		case s.Maintenance.Installed:
			p.text("Maintenance files or services were found.")
		case len(s.Maintenance.History) > 0:
			p.text("Keep the maintenance records for recovery.")
		}
	} else if inventory == "unverified" {
		p.reportInventory(r, o)
	} else if inventory != "passed" {
		p.warn("No Docker inventory evidence was reported. Check status on " + host + ".")
	}
	return needsReview && !o.verbose
}

func checkCount(status string, n int) string {
	if status == "recommendation" && n != 1 {
		status += "s"
	}
	return strconv.Itoa(n) + " " + status
}

func explanationLabel(status string) string {
	switch status {
	case "failed":
		return "Failed"
	case "passed":
		return "Passed"
	case "recommendation":
		return "Recommendation"
	default:
		return "Unverified"
	}
}

// A brief stays shareable without copying a private inventory path into
// stdout. Keep the selection and explain when to provide that path again.
func (p printer) investigateBrief(o options, connection string) {
	task, label := "doctor", "Identify affected resources"
	if !o.verbose {
		task, label = "brief", "Show counts by check"
	} else {
		p.text("Doctor names resources. Review its output before sharing.")
	}
	args := []string{"stacksmith", task, "--verbose"}
	if o.host != "" {
		args = append(args, "--host", o.host)
	} else if o.all {
		args = append(args, "--fleet")
	}
	if (o.host != "" || o.all) && o.inventory != defaultInventory {
		p.text("Replace FILE with the same private inventory path.")
		args = append(args, "--inventory", "FILE")
	}
	p.briefNext(label+connection, args...)
}

func (p printer) briefNext(label string, args ...string) {
	// A custom executable path may name the operator or the directory
	// containing the inventory. In that case show only the arguments.
	if p.executable != nil {
		switch p.executable() {
		case installedCLI, "./stacksmith", `.\stacksmith.exe`:
		default:
			label += ". Use the same Stacksmith executable with these arguments"
			args = args[1:]
		}
	}
	p.next(label, args...)
}
