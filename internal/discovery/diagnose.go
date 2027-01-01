package discovery

import (
	"net/netip"
	"sort"
	"strings"
)

// Diagnose reports local evidence only. A passed finding applies narrowly to
// the named check, never to authorization, external reachability or backups.
func Diagnose(s Snapshot) []Finding {
	findings := []Finding{}
	add := func(id, severity, status, resource, message string) {
		findings = append(findings, Finding{ID: id, Severity: severity, Status: status, Resource: resource, Message: message})
	}
	for _, issue := range s.Issues {
		message := "Local evidence is incomplete. Check platform, permissions and service availability before making changes."
		switch issue {
		case "maintenance.partial":
			message = "Incomplete maintenance installation. Inspect remaining units, configuration and script with the owner before completing retirement."
		case "maintenance.journal-unreadable":
			message = "Maintenance recovery status unknown. Preserve the private journal and any interrupted writes for review."
		case "maintenance.lock-unavailable":
			message = "The maintenance lock is busy or unavailable. Check for a running updater before setup."
		}
		add(issue, "medium", "unverified", s.Host, message)
	}
	if !s.Docker {
		add("inventory.docker", "high", "unverified", s.Host, "Cannot establish a complete Docker inventory. Do not initialize or adopt from this snapshot.")
	} else {
		add("inventory.docker", "info", "passed", s.Host, "The local Docker container inventory was read successfully.")
	}
	if s.Tailscale.Known {
		if !s.Tailscale.Connected || len(s.Tailscale.IPs) == 0 {
			add("tailscale.connected", "high", "failed", s.Host, "Tailscale is stopped or has no assigned address.")
		} else {
			add("tailscale.connected", "info", "passed", s.Host, "Tailscale is running with an assigned address.")
		}
	}
	if s.Tailscale.AgentFunnel {
		add("network.agent.funnel", "critical", "failed", s.Host, "Funnel is enabled for TCP 9001. Restrict access to the private management path.")
	}
	m := s.Maintenance
	for _, name := range m.Pending {
		add("maintenance.pending", "high", "failed", name, "A maintenance journal contains a pending transaction. Preserve the journal and resolve recovery before further updates.")
	}
	if m.ServiceResult != "" && m.ServiceResult != "success" {
		add("maintenance.service-result", "high", "failed", s.Host, "systemd reports a maintenance service failure. Review its journal before retrying.")
	}
	if m.Installed {
		if m.Core && m.ProjectAccess != "protected" {
			add("maintenance.project-ownership", "high", "recommendation", s.Host, "Core project ownership could not be established as root-only for writes. Preserve the current updater and secure the deployment inputs before privileged updates.")
		}
		if m.TimerKnown && m.TimerState != "absent" && (!m.Enabled || !m.Active) {
			add("maintenance.timer-inactive", "medium", "recommendation", s.Host, "The maintenance timer is inactive or disabled. Check status for boot and current scheduling before changing it.")
		}
		if !hasIssue(s, "maintenance.partial") && (!m.ConfigKnown || m.ScriptSHA256 == "") {
			add("maintenance.partial", "medium", "unverified", s.Host, "The legacy maintenance installation could not be fully identified. Check the installed script and configuration.")
		}
		if m.PortainerAutoUpdate {
			add("maintenance.portainer-without-backup", "high", "recommendation", s.Host, "The updater configuration allows Portainer replacement without an updater-managed backup. Confirm a separate recoverable backup and image record.")
		}
	}
	var shared []string
	for _, c := range s.Containers {
		check := func(id, severity, status, msg string) { add(id, severity, status, c.Name, msg) }
		if c.Privileged {
			check("container.privileged", "high", "failed", "Privileged mode is configured. Review the minimum capabilities and devices required.")
		}
		if c.WritableHostRoot {
			check("container.writable-host-root", "high", "recommendation", "The full host filesystem is writable in this container. Confirm the need for host browsing, then remove the root bind in a coordinated maintenance window.")
		}
		if c.DockerSocket && c.Kind != "portainer" && c.Kind != "agent" {
			check("container.docker-socket", "high", "recommendation", "Docker socket access detected. Review necessity and prefer an isolated, filtered discovery endpoint.")
		}
		for _, cap := range c.Capabilities {
			if cap == "SYS_TIME" || cap == "SYS_ADMIN" || cap == "ALL" {
				check("container.capabilities", "medium", "recommendation", "Review explicit privileged capabilities. Remove SYS_TIME, SYS_ADMIN and ALL unless required.")
				break
			}
		}
		if c.Health == "unhealthy" || c.State == "restarting" || c.State == "dead" {
			state := c.State
			if state != "restarting" && state != "dead" {
				state = "unhealthy"
			}
			check("container.health", "high", "failed", "Container is "+state+". Inspect its local logs.")
		}
		if c.HostNetwork {
			check("network.host", "medium", "unverified", "Host networking is configured. Verify actual listener addresses and firewall policy on this host.")
		}
		for _, network := range c.Networks {
			if network == "stacksmith" {
				shared = append(shared, c.Name)
				break
			}
		}
		if c.Kind == "portainer" || c.Kind == "agent" {
			if !c.AgentSecret && !hasIssue(s, "remote.credentials-unverified") {
				check("agent.secret", "medium", "recommendation", "No non-empty AGENT_SECRET environment setting was found. Coordinate any change across the server and agents.")
			}
		}
		if c.Kind == "agent" {
			local, other := false, false
			for _, p := range c.Ports {
				if p.ContainerPort != 9001 || p.Protocol != "tcp" {
					continue
				}
				ip, err := netip.ParseAddr(p.HostIP)
				if err != nil || !ip.IsLoopback() {
					other = true
				}
				if p.HostIP == "127.0.0.1" && p.HostPort == 9001 {
					local = true
				}
			}
			switch {
			case other:
				check("network.agent.unrestricted-bind", "high", "failed", "Agent TCP 9001 has a non-loopback or unspecified Docker bind. Preserve management connectivity before restricting the listener.")
			case local && !c.HostNetwork && c.State == "running":
				check("network.agent.loopback", "info", "passed", "Docker publishes agent TCP 9001 on IPv4 loopback with no non-loopback bind reported.")
			default:
				check("network.agent.loopback", "medium", "unverified", "No running 127.0.0.1:9001 Docker binding was established. Verify the local agent health path.")
			}
			if s.Tailscale.ServeKnown && !s.Tailscale.AgentForward {
				check("network.agent.forward", "medium", "unverified", "No default Tailscale Serve TCP 9001 forward to 127.0.0.1:9001 was observed. Verify the intended management path.")
			}
			check("agent.management-connectivity", "high", "unverified", "Verify the authenticated Portainer connection and confirm ordinary clients are denied. Local listener data alone cannot establish either.")
		}
		for _, p := range c.Ports {
			if c.Kind == "agent" && p.ContainerPort == 9001 && p.Protocol == "tcp" {
				continue
			}
			if addr, err := netip.ParseAddr(p.HostIP); err != nil || addr.IsUnspecified() {
				check("network.wildcard-bind", "medium", "recommendation", "A Docker port is published without a specific host address. Confirm intended interfaces and firewall policy.")
				break
			}
		}
		if c.InsecureAPI {
			check("traefik.insecure-api", "high", "failed", "Traefik enables insecure API mode. Disable it and use an authenticated management route.")
		}
		if c.DashboardRoute {
			if c.DashboardGuardUnknown {
				check("traefik.dashboard", "medium", "unverified", "Check the full middleware chain and external access policy for the Traefik API and dashboard.")
			} else {
				check("traefik.dashboard", "high", "recommendation", "A dashboard router declares no access middleware beyond headers. Restrict it to administrators or disable it.")
			}
		}
	}
	if len(shared) > 1 {
		sort.Strings(shared)
		add("network.shared-bridge", "high", "recommendation", "stacksmith", "Review direct connectivity on the shared application network. Members include "+strings.Join(shared, ", ")+".")
	}
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Resource < b.Resource
	})
	return findings
}

func hasIssue(s Snapshot, id string) bool {
	for _, issue := range s.Issues {
		if issue == id {
			return true
		}
	}
	return false
}
