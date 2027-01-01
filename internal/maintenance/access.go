package maintenance

import (
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/base"
)

// Read only setup's literal assignments. No shell expansion, evaluation,
// bootstrap settings or operator-provided Compose variables. Comparing
// digests lets the worker check the live grants without logging them.
func (p *localProject) accessMode() (loopback, legacy bool, err error) {
	invalid := errors.New("Cannot confirm the live route and private Compose settings. Preserve the current grants and review the installed project with its owner.")
	fields := map[string]string{}
	for line := range strings.SplitSeq(string(p.env), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || value == "" || fields[name] != "" || strings.ContainsAny(value, "$# \\'\"\t\r\x00") {
			return false, false, invalid
		}
		switch name {
		case "TRAEFIK_TAILSCALE_IP", "TRAEFIK_SECONDARY_IP", "TRAEFIK_DYNAMIC_CONFIG_DIR", "TRAEFIK_CERTS_DIR", "ACME_EMAIL", "CLOUDFLARE_DNS_API_TOKEN":
		case "PORTAINER_ADMIN_AUTHORITY", "PORTAINER_ADMIN_ENTRYPOINT", "PORTAINER_ADMIN_RANGES", "PORTAINER_STATUS_RANGES", "PORTAINER_HOSTNAME", "AGENT_SECRET":
			if p.Role == "agent" {
				return false, false, invalid
			}
		default:
			return false, false, invalid
		}
		fields[name] = value
	}
	token := fields["CLOUDFLARE_DNS_API_TOKEN"]
	if token == "" || fields["TRAEFIK_TAILSCALE_IP"] != p.RouterAddress || fields["TRAEFIK_SECONDARY_IP"] != "127.0.0.2" ||
		fields["TRAEFIK_CERTS_DIR"] != coreDir+"/certs" || fields["TRAEFIK_DYNAMIC_CONFIG_DIR"] != coreDir+"/dynamic" || !base.ValidEmail(fields["ACME_EMAIL"]) {
		return false, false, invalid
	}
	p.RouterSecretDigest = sum([]byte(token))
	if p.Role == "agent" {
		return false, false, nil
	}
	// LoginURL already checked the hostname, listener, authority and
	// administrator addresses, including the old fixed device route.
	endpoint := fields["PORTAINER_ADMIN_ENTRYPOINT"]
	admins, status := fields["PORTAINER_ADMIN_RANGES"], fields["PORTAINER_STATUS_RANGES"]
	statusClients := base.Config{AdminIPs: strings.Split(status, ",")}
	if p.loginURL == "" || statusClients.CheckAccess() != nil {
		return false, false, invalid
	}
	legacy = endpoint == ""
	if legacy {
		endpoint = "websecure-tailscale"
		status = admins + "," + status
	}
	p.AccessDigest = sum([]byte(strings.Join([]string{endpoint, admins, status}, "\x00")))
	return endpoint == "portainer-local", legacy, nil
}
