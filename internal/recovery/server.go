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

// ObserveServer uses the installed status destination, never a bootstrap
// file left behind after installation. A joined Agent may only check a
// different Tailscale node. Recovery never sends a key to that node.
func ObserveServer(ctx context.Context, s discovery.Snapshot) (Server, error) {
	var endpoint Server
	if !s.Docker || !s.Tailscale.Known || !s.Tailscale.Connected ||
		(s.Role != "agent" && s.Role != "server" && s.Role != "combined") {
		return endpoint, errors.New("Check Docker, Tailscale and the local Portainer role before continuing.")
	}
	var local string
	for _, ip := range s.Tailscale.IPs {
		a, err := netip.ParseAddr(ip)
		if err == nil && a.Is4() {
			if local != "" {
				return endpoint, errors.New("The host needs one Tailscale IPv4 address.")
			}
			local = ip
		}
	}
	data, err := state.Read("/etc/stacksmith/status-url")
	status := strings.TrimSpace(string(data))
	if errors.Is(err, os.ErrNotExist) && s.Maintenance.ConfigKnown {
		// Older installations can have just the protected updater settings.
		status = s.Maintenance.StatusURL
	} else if err != nil {
		return endpoint, errors.New("Check the private Portainer endpoint in /etc/stacksmith/status-url.")
	}
	endpoint.Host = strings.TrimSuffix(strings.TrimPrefix(status, "https://"), "/api/status")
	if !base.ValidServer(endpoint.Host) || status != endpoint.StatusURL() ||
		s.Maintenance.Installed && (!s.Maintenance.ConfigKnown || s.Maintenance.StatusURL != status) {
		return endpoint, errors.New("Check the installed Portainer status URL and maintenance settings. Both must identify the same Server.")
	}
	endpoint.Address, err = base.ResolveServer(ctx, endpoint.Host, local, s.Role == "agent")
	if err != nil {
		return Server{}, err
	}
	client := routeClient(net.JoinHostPort(endpoint.Address, "443"))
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
func (a administration) matchesAccess(env []byte) bool {
	fields := map[string]string{}
	for line := range strings.SplitSeq(string(env), "\n") {
		key, value, ok := strings.Cut(line, "=")
		switch key {
		case "TRAEFIK_TAILSCALE_IP", "PORTAINER_HOSTNAME", "PORTAINER_ADMIN_ENTRYPOINT", "PORTAINER_ADMIN_AUTHORITY", "PORTAINER_ADMIN_RANGES":
			if _, found := fields[key]; !ok || found || value == "" {
				return false
			}
			fields[key] = value
		}
	}
	if fields["TRAEFIK_TAILSCALE_IP"] != a.Server.Address || fields["PORTAINER_HOSTNAME"] != a.Server.Host {
		return false
	}
	entry, authority, ranges := fields["PORTAINER_ADMIN_ENTRYPOINT"], fields["PORTAINER_ADMIN_AUTHORITY"], fields["PORTAINER_ADMIN_RANGES"]
	if a.Listener == base.AdminListener {
		return entry == "portainer-local" && "https://"+authority == a.Origin && ranges == "127.0.0.1"
	}
	// Core through v0.3 had a fixed device route and no authority override.
	return (entry == "websecure-tailscale" && authority == a.Server.Host || entry == "" && authority == "") &&
		slices.Contains(strings.Split(ranges, ","), a.Server.Address)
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
