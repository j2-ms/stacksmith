package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

// Server is the result of a credential-free check. The Tailscale connection
// address is pinned separately from the authority used for Host and TLS.
type Server struct {
	Host, Address, Version, InstanceID string
}

var serverVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func (s Server) StatusURL() string { return "https://" + s.Host + "/api/status" }

// StatusTarget is local evidence, safe to present before a network decision.
// Keep the reviewed name separate from a successful HTTPS observation.
type StatusTarget struct {
	host, local string
	remote      bool
}

func (t StatusTarget) Host() string { return t.host }

// ReadStatusTarget uses the installed status destination, never a bootstrap
// file left behind after installation. It performs no DNS lookup or request.
func ReadStatusTarget(s discovery.Snapshot) (StatusTarget, error) {
	var target StatusTarget
	if !s.Docker || !s.Tailscale.Known || !s.Tailscale.Connected ||
		(s.Role != "agent" && s.Role != "server" && s.Role != "combined") {
		return target, errors.New("Check Docker, Tailscale and the local Portainer role before continuing.")
	}
	var local string
	for _, ip := range s.Tailscale.IPs {
		a, err := netip.ParseAddr(ip)
		if err == nil && a.Is4() {
			if local != "" {
				return target, errors.New("The host needs one Tailscale IPv4 address.")
			}
			local = ip
		}
	}
	if local == "" {
		return target, errors.New("The host needs one Tailscale IPv4 address.")
	}
	data, err := state.Read("/etc/stacksmith/status-url")
	status := strings.TrimSpace(string(data))
	if errors.Is(err, os.ErrNotExist) && s.Maintenance.ConfigKnown {
		// Older installations can have just the protected updater settings.
		status = s.Maintenance.StatusURL
	} else if err != nil {
		return target, errors.New("Check the private Portainer endpoint in /etc/stacksmith/status-url.")
	}
	endpoint := Server{Host: strings.TrimSuffix(strings.TrimPrefix(status, "https://"), "/api/status")}
	if !base.ValidServer(endpoint.Host) || status != endpoint.StatusURL() ||
		s.Maintenance.Installed && (!s.Maintenance.ConfigKnown || s.Maintenance.StatusURL != status) {
		return target, errors.New("Check the installed Portainer status URL and maintenance settings. Both must identify the same Server.")
	}
	return StatusTarget{host: endpoint.Host, local: local, remote: s.Role == "agent"}, nil
}

func ObserveServer(ctx context.Context, s discovery.Snapshot) (Server, error) {
	target, err := ReadStatusTarget(s)
	if err != nil {
		return Server{}, err
	}
	return target.Observe(ctx)
}

// Observe checks only the selected name without credentials. A joined
// Agent may only check a different Tailscale node.
func (t StatusTarget) Observe(ctx context.Context) (Server, error) {
	return t.observe(ctx, base.ResolveServer, routeClient)
}

func (t StatusTarget) observe(ctx context.Context, resolve func(context.Context, string, string, bool) (string, error), clientFor func(string) *http.Client) (Server, error) {
	address, err := resolve(ctx, t.host, t.local, t.remote)
	if err != nil {
		return Server{}, err
	}
	endpoint := Server{Host: t.host, Address: address}
	client := clientFor(net.JoinHostPort(endpoint.Address, "443"))
	reply, err := readStatus(ctx, client, endpoint.StatusURL())
	if err != nil {
		return Server{}, errors.New("Could not verify the Server over HTTPS. Check DNS, the status route, the certificate and the Portainer version.")
	}
	endpoint.Version, endpoint.InstanceID = reply.Version, reply.InstanceID
	return endpoint, nil
}

type statusReply struct{ Version, InstanceID string }

func routeClient(listener string) *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		Transport: &http.Transport{
			DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
			TLSHandshakeTimeout: 10 * time.Second,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", listener)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func readStatus(ctx context.Context, client *http.Client, url string) (statusReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return statusReply{}, err
	}
	response, err := client.Do(req)
	if err != nil {
		return statusReply{}, err
	}
	defer response.Body.Close()
	var data statusReply
	b, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if response.StatusCode != http.StatusOK || err != nil || len(b) > 65536 ||
		!uniqueFields(b, false) || json.Unmarshal(b, &data) != nil || !serverVersion.MatchString(data.Version) || !version.MatchString(data.InstanceID) {
		return statusReply{}, errors.New("Incomplete Portainer identity.")
	}
	return data, nil
}

// The public status path may be available to additional peers. The backup
// API must use the actual administration route on this same local Server.
// In loopback mode we never rely on an operator's external forward.
type administration struct {
	Origin, Listener string
	Server           Server
}

func adminRoute(s Server, origin string) (administration, error) {
	address := net.JoinHostPort(s.Address, "443")
	switch origin {
	case "https://" + s.Host:
	case "https://" + s.Host + ":9443":
		address = base.AdminListener
	default:
		return administration{}, errors.New("Check portainer.json. Use this Server's management name with https:// and add :9443 only for loopback administration.")
	}
	return administration{Origin: origin, Listener: address, Server: s}, nil
}

func (a administration) verify(ctx context.Context, client *http.Client) error {
	// /api/status is the status-only route. /api/system/status returns the
	// same identity but must pass the administration route's access check.
	r, err := readStatus(ctx, client, a.Origin+"/api/system/status")
	if err != nil || r.InstanceID != a.Server.InstanceID || r.Version != a.Server.Version {
		return errors.New("Could not verify the administration route for this Server. Check the HTTPS certificate, management port and whether this host already has administrator access.")
	}
	return nil
}

// Read only the management fields in Core's generated .env. Never eval,
// expand, copy to a child or include the file's credentials in messages.
func managementFields(env []byte) map[string]string {
	fields := map[string]string{}
	for line := range strings.SplitSeq(string(env), "\n") {
		key, value, ok := strings.Cut(line, "=")
		switch key {
		case "TRAEFIK_TAILSCALE_IP", "PORTAINER_HOSTNAME", "PORTAINER_ADMIN_ENTRYPOINT", "PORTAINER_ADMIN_AUTHORITY", "PORTAINER_ADMIN_RANGES":
			if _, found := fields[key]; !ok || found || value == "" {
				return nil
			}
			fields[key] = value
		}
	}
	return fields
}

// An Agent's status endpoint tells us nothing about its Server's login
// port. For a local Server use the installed project, never bootstrap.yml.
func (t StatusTarget) browserRoute(env []byte) (origin string, devices []string) {
	fields := managementFields(env)
	if t.remote || t.host == "" || fields["TRAEFIK_TAILSCALE_IP"] != t.local || fields["PORTAINER_HOSTNAME"] != t.host {
		return "", nil
	}
	entry, authority, ranges := fields["PORTAINER_ADMIN_ENTRYPOINT"], fields["PORTAINER_ADMIN_AUTHORITY"], fields["PORTAINER_ADMIN_RANGES"]
	if entry == "portainer-local" && authority == t.host+":9443" && ranges == "127.0.0.1" {
		return "https://" + authority, nil
	}
	// Core through v0.3 had a fixed device route and no authority override.
	cfg := base.Config{AdminIPs: strings.Split(ranges, ",")}
	if (entry == "websecure-tailscale" && authority == t.host || entry == "" && authority == "") && cfg.CheckAccess() == nil {
		return "https://" + t.host, cfg.AdminIPs
	}
	return "", nil
}

// LoginURL identifies a browser route. It does not establish access.
func (t StatusTarget) LoginURL(env []byte) string {
	origin, _ := t.browserRoute(env)
	return origin
}

func (a administration) matchesAccess(env []byte) bool {
	target := StatusTarget{host: a.Server.Host, local: a.Server.Address}
	origin, devices := target.browserRoute(env)
	if origin == "" || origin != a.Origin {
		return false
	}
	if a.Listener == base.AdminListener {
		return devices == nil
	}
	return slices.Contains(devices, a.Server.Address)
}

func localAdministration(ctx context.Context, s discovery.Snapshot, endpoint Server, origin string) (administration, error) {
	if s.Role != "server" && s.Role != "combined" {
		return administration{}, errors.New("Back up Portainer on the Server host.")
	}
	a, err := adminRoute(endpoint, origin)
	if err != nil {
		return administration{}, err
	}
	if a.Listener == base.AdminListener || slices.ContainsFunc(s.Containers, func(c discovery.Container) bool {
		return c.Name == "stacksmith_portainer" && c.Owner == "stacksmith"
	}) {
		env, err := state.Read("/etc/stacksmith/core/.env")
		if err != nil || !a.matchesAccess(env) {
			return administration{}, errors.New("Check the installed management route. For device access this Server must already be an approved administrator address. For loopback use its management name with :9443. Stacksmith will not change access.")
		}
	}
	if err := a.verify(ctx, routeClient(a.Listener)); err != nil {
		return administration{}, err
	}
	return a, nil
}
