package main

import (
	"fmt"
	"slices"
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
	if f.Resource != "" && (f.Resource != host || strings.HasPrefix(f.ID, "container.")) {
		name += ": " + f.Resource
	}
	return name
}

func (r report) evidence(f discovery.Finding) string {
	if problem := r.problem(f); problem != "" {
		return problem
	}
	if f.Status == "unverified" && r.workstation() {
		return "Check this on the Linux host."
	}
	if f.Status == "unverified" {
		switch f.ID {
		case "adoption.baseline":
			return "The baseline or current inventory was unavailable. Ask the administrator to check both before relying on a comparison."
		case "inventory.docker":
			return "The total is unknown. Check Docker access before setup or adoption."
		case "maintenance.journal-unreadable":
			return "The journal could not be read. An update may be unfinished. Ask the administrator to check for interrupted maintenance before upgrading."
		case "maintenance.timer-unknown", "maintenance.service-unknown":
			return coverageGap(f.ID) + " Check the systemd units before changing the schedule."
		case "maintenance.config-invalid", "maintenance.config-unreadable", "maintenance.script-unreadable":
			return coverageGap(f.ID) + " Ask the administrator to verify the updater before running it."
		case "tailscale.serve-unknown", "tailscale.address-invalid", "tailscale.status-unknown":
			return coverageGap(f.ID) + " Check Tailscale on this host before relying on private access."
		case "traefik.dashboard":
			return "Dashboard access controls could not be confirmed. Check the middleware and external access policy with the owner."
		case "docker.unavailable", "docker.list-incomplete", "docker.inspect-incomplete", "docker.metadata-incomplete", "docker.inventory-changed":
			return coverageGap(f.ID) + " Check the Docker service and repeat the inventory."
		}
		if gap := coverageGap(f.ID); gap != "" {
			return gap
		}
	}
	if f.ID == "tailscale.connected" && f.Status == "failed" && f.Message != "" {
		return f.Message + " Check the Tailscale service and address on this host."
	}
	if f.Message != "" {
		return f.Message
	}
	return "No supporting details reported. Check this resource on the host."
}

// Supply every counted observation, including passes. Repeated findings
// identify each affected resource, but need a common explanation only once.
// Never reorder or mutate the structured report supplied to scripts.
func (p printer) findings(r report, o options) bool {
	host := p.observationHeading(o, r.Host, "Health and access")
	if r.workstation() {
		p.warn("Local host checks require Linux.")
	}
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
	var lastID, lastStatus, lastDetail string
	for _, f := range findings {
		if f.ID == "inventory.docker" {
			inventory = f.Status
		}
		name := checkName(f, host)
		var detail string
		if state := conditions[f.Resource]; f.ID == "container.health" && state != "" {
			name += ": " + state
			detail = "Check its logs."
		} else if !o.verbose && f.Status != "passed" {
			detail = r.evidence(f)
		}
		// Only adjacent identical observations can share an explanation.
		// A different state between two failures changes what "above" means.
		repeated := lastID == f.ID && lastStatus == f.Status && lastDetail == detail
		lastID, lastStatus, lastDetail = f.ID, f.Status, detail
		if repeated || o.verbose {
			detail = ""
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
	p.sections(cli.Section{Checks: checks})
	if len(recommendations) > 0 {
		title := fmt.Sprintf("%d recommendations", len(recommendations))
		if len(recommendations) == 1 {
			title = "1 recommendation"
		}
		p.raw("")
		p.sections(cli.Section{Title: title, Text: recommendations})
	}
	if o.verbose {
		p.raw("")
		p.title("Evidence on " + host)
		for _, f := range findings {
			scope := f.Resource
			if scope == "" {
				scope = host
			}
			p.raw(f.ID)
			p.field("Scope", scope)
			p.field("Result", strings.TrimSpace(f.Status+" "+f.Severity))
			p.text(r.evidence(f))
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
	if !r.workstation() {
		p.text("Check browser sign-in and any authenticated Agent connection in Portainer separately.")
	}
	return !o.verbose
}

// A brief stays shareable without copying a private inventory path into
// stdout. Keep the selection and explain when to provide that path again.
func (p printer) investigateBrief(o options, connection string) {
	task, label := "doctor", "Investigate the counts"
	if !o.verbose {
		task, label = "brief", "Check counts again"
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
	label += connection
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
