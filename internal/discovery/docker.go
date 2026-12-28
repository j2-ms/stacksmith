package discovery

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func dockerReader() func(context.Context, string, any) error {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	client := http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", "/var/run/docker.sock")
			},
			MaxResponseHeaderBytes: 64 << 10, DisableCompression: true, IdleConnTimeout: time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context, path string, v any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
		if err != nil {
			return errProbe
		}
		resp, err := client.Do(req)
		if err != nil {
			return errProbe
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return errProbe
		}
		body, err := limitedRead(resp.Body)
		if err != nil || json.Unmarshal(body, v) != nil {
			return errProbe
		}
		return nil
	}
}

var (
	apiPattern   = regexp.MustCompile("^1[.][0-9]{1,3}$")
	fullID       = regexp.MustCompile("^[0-9a-f]{64}$")
	imagePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,511}(@sha256:[0-9a-f]{64})?$")
	safeCap      = regexp.MustCompile("^[A-Za-z0-9_]{1,80}$")
)

const maxContainers = 4096

func observeDocker(ctx context.Context, s *Snapshot, p probes) {
	var version struct{ APIVersion string }
	if p.docker(ctx, "/version", &version) != nil || !apiPattern.MatchString(version.APIVersion) {
		s.issue("docker.unavailable")
		return
	}
	base := "/v" + version.APIVersion + "/containers/"
	list := func() ([]string, bool) {
		var entries []struct{ ID string }
		if p.docker(ctx, base+"json?all=1", &entries) != nil || entries == nil || len(entries) > maxContainers {
			return nil, false
		}
		ids := make([]string, len(entries))
		for i, e := range entries {
			if !fullID.MatchString(e.ID) {
				return nil, false
			}
			ids[i] = e.ID
		}
		sort.Strings(ids)
		for i := 1; i < len(ids); i++ {
			if ids[i] == ids[i-1] {
				return nil, false
			}
		}
		return ids, true
	}
	ids, ok := list()
	if !ok {
		s.issue("docker.list-incomplete")
		return
	}
	var server, agent bool
	complete := true
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		var raw inspect
		if p.docker(ctx, base+id+"/json", &raw) != nil || raw.ID != id {
			s.issue("docker.inspect-incomplete")
			complete = false
			continue
		}
		c, ok := container(raw)
		if !ok {
			s.issue("docker.metadata-incomplete")
			complete = false
			continue
		}
		s.Containers = append(s.Containers, c)
		if c.Name != "portainer_agent__stacksmith_previous" {
			server = server || c.Kind == "portainer"
			agent = agent || c.Kind == "agent"
		}
	}
	// A replacement between listing and inspection invalidates adoption plans.
	if after, ok := list(); !ok || strings.Join(ids, "") != strings.Join(after, "") {
		s.issue("docker.inventory-changed")
		complete = false
	}
	s.Docker = complete
	sort.Slice(s.Containers, func(i, j int) bool { return s.Containers[i].Name < s.Containers[j].Name })
	if complete {
		switch {
		case server && agent:
			s.Role = "combined"
		case server:
			s.Role = "server"
		case agent:
			s.Role = "agent"
		}
	}
}

type bindings map[string][]struct{ HostIP, HostPort string }

// Only select required fields. In particular inspect may contain private
// environment entries, arbitrary labels, commands, paths and healthcheck logs.
type inspect struct {
	ID, Name, Image string
	State           *struct {
		Status string
		Health *struct{ Status string }
	}
	Config *struct {
		Image    string
		Labels   map[string]string
		Env, Cmd []string
	}
	HostConfig *struct {
		NetworkMode                string
		Privileged, ReadonlyRootfs bool
		CapAdd                     []string
		PortBindings               bindings
	}
	NetworkSettings *struct {
		Networks map[string]json.RawMessage
		Ports    bindings
	}
	Mounts []struct {
		Type, Source, Destination, Name string
		RW                              bool
	}
}

func container(raw inspect) (Container, bool) {
	h, n, cfg := raw.HostConfig, raw.NetworkSettings, raw.Config
	name := strings.TrimPrefix(raw.Name, "/")
	if h == nil || n == nil || cfg == nil || raw.State == nil || !identifier.MatchString(name) ||
		!fullID.MatchString(strings.TrimPrefix(raw.Image, "sha256:")) ||
		!imagePattern.MatchString(cfg.Image) || !identifier.MatchString(raw.State.Status) {
		return Container{}, false
	}
	c := Container{
		ID: raw.ID, Name: name, Image: cfg.Image, ImageID: raw.Image, State: raw.State.Status,
		Kind: kind(cfg.Image), Owner: "unknown", HostNetwork: h.NetworkMode == "host",
		Privileged: h.Privileged, ReadOnly: h.ReadonlyRootfs,
		Capabilities: []string{}, Networks: []string{}, Volumes: []string{}, Ports: []Port{},
	}
	if raw.State.Health != nil && identifier.MatchString(raw.State.Health.Status) {
		c.Health = raw.State.Health.Status
	}
	labels := cfg.Labels
	if hash := labels["com.docker.compose.config-hash"]; fullID.MatchString(hash) {
		c.ConfigHash = hash
	}
	project, service := labels["com.docker.compose.project"], labels["com.docker.compose.service"]
	if identifier.MatchString(project) && identifier.MatchString(service) {
		c.Project, c.Service, c.Owner = project, service, "compose"
		// Portainer Git stacks use /data/compose/<stack-id>. No paths are exported.
		if strings.HasPrefix(labels["com.docker.compose.project.working_dir"], "/data/compose/") {
			c.Owner = "portainer"
		}
	}
	if labels["io.stacksmith.managed"] == "true" {
		c.Owner = "stacksmith"
	}
	for _, cap := range h.CapAdd {
		if !safeCap.MatchString(cap) {
			return Container{}, false
		}
		c.Capabilities = append(c.Capabilities, strings.TrimPrefix(strings.ToUpper(cap), "CAP_"))
	}
	for network := range n.Networks {
		if !identifier.MatchString(network) {
			return Container{}, false
		}
		c.Networks = append(c.Networks, network)
	}
	for _, mount := range raw.Mounts {
		source := path.Clean(mount.Source)
		if mount.Type == "bind" {
			if source == "/" && mount.RW {
				c.WritableHostRoot = true
			}
			// Read-only directory binds still permit connecting to sockets.
			switch source {
			case "/", "/run", "/var", "/var/run":
				c.DockerSocket = true
			}
		}
		if strings.HasSuffix(source, "/docker.sock") || strings.HasSuffix(path.Clean(mount.Destination), "/docker.sock") {
			c.DockerSocket = true
		}
		if mount.Type == "volume" {
			if !identifier.MatchString(mount.Name) {
				return Container{}, false
			}
			c.Volumes = append(c.Volumes, mount.Name)
		}
	}
	sort.Strings(c.Capabilities)
	sort.Strings(c.Networks)
	sort.Strings(c.Volumes)
	// Runtime bindings include actual ephemeral ports and dual-stack expansion.
	// A stopped container may only have the creation-time binding specification.
	ports := n.Ports
	if len(ports) == 0 {
		ports = h.PortBindings
	}
	for key, values := range ports {
		if len(values) == 0 {
			continue
		}
		containerPort, proto, _ := strings.Cut(key, "/")
		cp, err := strconv.Atoi(containerPort)
		if err != nil || cp < 1 || cp > 65535 || (proto != "tcp" && proto != "udp" && proto != "sctp") {
			return Container{}, false
		}
		for _, b := range values {
			ip := b.HostIP
			if ip != "" {
				addr, err := netip.ParseAddr(ip)
				if err != nil || addr.Zone() != "" {
					return Container{}, false
				}
				ip = addr.Unmap().String()
			}
			hp := 0
			if b.HostPort != "" {
				hp, err = strconv.Atoi(b.HostPort)
				if err != nil || hp < 0 || hp > 65535 {
					return Container{}, false
				}
			}
			c.Ports = append(c.Ports, Port{HostIP: ip, HostPort: hp, ContainerPort: cp, Protocol: proto})
		}
	}
	sort.Slice(c.Ports, func(i, j int) bool {
		a, b := c.Ports[i], c.Ports[j]
		if a.ContainerPort != b.ContainerPort {
			return a.ContainerPort < b.ContainerPort
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		if a.HostIP != b.HostIP {
			return a.HostIP < b.HostIP
		}
		return a.HostPort < b.HostPort
	})
	switch c.Kind {
	case "agent", "portainer":
		for _, e := range cfg.Env {
			if v, ok := strings.CutPrefix(e, "AGENT_SECRET="); ok {
				c.AgentSecret = v != ""
			}
		}
	case "traefik":
		for _, arg := range cfg.Cmd {
			if strings.EqualFold(arg, "--api.insecure=true") || strings.EqualFold(arg, "--api.insecure") {
				c.InsecureAPI = true
			}
		}
		for key, val := range labels {
			if !strings.HasPrefix(key, "traefik.http.routers.") || !strings.HasSuffix(key, ".service") || val != "api@internal" {
				continue
			}
			c.DashboardRoute = true
			mw := labels[strings.TrimSuffix(key, ".service")+".middlewares"]
			if mw != "" && mw != "secure-headers@docker" && mw != "secure-headers" {
				c.DashboardGuardUnknown = true
			}
		}
	}
	return c, true
}

func kind(image string) string {
	repo, _, _ := strings.Cut(image, "@")
	if pos := strings.LastIndex(repo, ":"); pos > strings.LastIndex(repo, "/") {
		repo = repo[:pos]
	}
	repo = strings.TrimPrefix(repo, "docker.io/")
	switch repo {
	case "portainer/portainer-ce", "portainer/portainer-ee":
		return "portainer"
	case "portainer/agent":
		return "agent"
	case "traefik", "library/traefik":
		return "traefik"
	default:
		return "other"
	}
}
