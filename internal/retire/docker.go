package retire

import (
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
)

const (
	dataVolume = "stacksmith_portainer-data"
	certVolume = "stacksmith_traefik-certificates"
	management = "stacksmith_management"
	agentNet   = "stacksmith_agent"
	server     = "stacksmith_portainer"
	agent      = "portainer_agent"
	router     = "stacksmith_traefik"
	core       = "/etc/stacksmith/core"
)

var (
	errOwnership = errors.New("Cannot prove ownership of the installed services. Check the original setup record, protected project, containers and Docker resources with their owner.")
	errShared    = errors.New("Another workload may depend on the reviewed network, volume, route, filter or private files. Hand off shared resources before removal.")
	errDrift     = errors.New("The removal inventory changed. Inspect this host and review a new removal.")
)

type volumeInspect struct {
	Name, CreatedAt, Mountpoint, Scope, Driver string
	Labels, Options                            map[string]string
}

func ownedVolume(name string, data []byte) (resource, error) {
	var v volumeInspect
	if name != dataVolume && name != certVolume || json.Unmarshal(data, &v) != nil ||
		v.Name != name || v.CreatedAt == "" || v.Scope != "local" || v.Driver != "local" || len(v.Options) != 0 ||
		v.Mountpoint != "/var/lib/docker/volumes/"+name+"/_data" ||
		v.Labels["com.docker.compose.project"] != "stacksmith" ||
		v.Labels["com.docker.compose.volume"] != strings.TrimPrefix(name, "stacksmith_") {
		return resource{}, errOwnership
	}
	return resource{Name: name, Digest: plan.Digest(v)}, nil
}

type networkInspect struct {
	Name, ID, Created, Driver, Scope string
	Labels                           map[string]string
	Containers                       map[string]json.RawMessage
}

func ownedNetwork(name string, data []byte, expected []string) (resource, error) {
	var n networkInspect
	if name != management && name != agentNet || json.Unmarshal(data, &n) != nil || n.Name != name ||
		!plan.ValidID.MatchString(n.ID) || n.Driver != "bridge" || n.Scope != "local" || n.Containers == nil ||
		name == management && (n.Labels["com.docker.compose.project"] != "stacksmith" || n.Labels["com.docker.compose.network"] != "management-web") ||
		name == agentNet && n.Labels["io.stacksmith.managed"] != "true" {
		return resource{}, errOwnership
	}
	if len(n.Containers) != len(expected) {
		return resource{}, errShared
	}
	for _, id := range expected {
		if _, ok := n.Containers[id]; !ok || !plan.ValidID.MatchString(id) {
			return resource{}, errShared
		}
	}
	n.Containers = nil // endpoints disappear as their owners are removed
	return resource{Name: name, ID: n.ID, Digest: plan.Digest(n)}, nil
}

type mount struct {
	Type, Source, Destination, Name string
	RW                              bool
}

// Select the fields relevant to replacement and sharing. Never log, store
// or forward Docker inspect output. It can contain credentials and commands.
type containerInspect struct {
	ID, Name, Image string
	Config          *struct {
		Image  string
		Env    []string
		Labels map[string]string
	}
	State      *struct{ Status string }
	HostConfig *struct {
		NetworkMode, IpcMode, PidMode string
		VolumesFrom                   []string
	}
	NetworkSettings *struct{ Networks map[string]json.RawMessage }
	Mounts          []mount
}

func decodeContainer(id string, data []byte) (containerInspect, error) {
	var c containerInspect
	if !plan.ValidID.MatchString(id) || json.Unmarshal(data, &c) != nil || c.ID != id || c.Config == nil ||
		c.State == nil || c.HostConfig == nil || c.NetworkSettings == nil || c.NetworkSettings.Networks == nil || c.Mounts == nil ||
		c.Name == "" || c.Image == "" || c.Config.Image == "" {
		return containerInspect{}, errOwnership
	}
	// Docker may enumerate the same mounts in a different order after a
	// stop. Bind their identities and destinations, never map iteration.
	slices.SortFunc(c.Mounts, func(a, b mount) int { return strings.Compare(a.Destination, b.Destination) })
	return c, nil
}

func (c containerInspect) identity() resource {
	// Keep stable across the requested stop. The ID is immutable and the
	// Docker bindings are checked independently before removal.
	return resource{Name: strings.TrimPrefix(c.Name, "/"), ID: c.ID, Digest: plan.Digest([]any{
		c.ID, c.Name, c.Image, c.Config, c.HostConfig, c.Mounts,
	})}
}

func (c containerInspect) matches(name, role string, credentials map[string]string, logo bool) bool {
	if c.Name != "/"+name || c.State.Status != "running" || c.Config.Labels["io.stacksmith.managed"] != "true" ||
		len(c.HostConfig.VolumesFrom) != 0 {
		return false
	}
	labels := c.Config.Labels
	if name != agent {
		files := core + "/traefik.yml"
		if role != "agent" {
			files = core + "/docker-compose.yml," + files
		}
		if labels["com.docker.compose.project"] != "stacksmith" || labels["com.docker.compose.project.working_dir"] != core ||
			labels["com.docker.compose.project.config_files"] != files ||
			labels["com.docker.compose.service"] != strings.TrimPrefix(name, "stacksmith_") {
			return false
		}
	}
	key := "AGENT_SECRET"
	want := map[string]mount{}
	bind := func(from, to string, write bool) {
		want[to] = mount{Type: "bind", Source: from, Destination: to, RW: write}
	}
	volume := func(name, to string) {
		want[to] = mount{Type: "volume", Name: name, Destination: to, Source: "/var/lib/docker/volumes/" + name + "/_data", RW: true}
	}
	switch name {
	case agent:
		bind("/var/lib/docker/volumes", "/var/lib/docker/volumes", true)
		bind("/var/run/docker.sock", "/var/run/docker.sock", true)
	case router:
		key = "CLOUDFLARE_DNS_API_TOKEN"
		bind("/run/stacksmith", "/run/stacksmith", false)
		bind(core+"/dynamic", "/dynamic", false)
		bind(core+"/certs", "/certs", false)
		volume(certVolume, "/letsencrypt")
	case server:
		volume(dataVolume, "/data")
		if role == "server" {
			bind("/var/run/docker.sock", "/var/run/docker.sock", true)
		}
		bind(core+"/admin-password", "/run/secrets/bootstrap", false)
		if logo {
			bind(core+"/stacksmith.svg", "/public/stacksmith.svg", false)
		}
	default:
		return false
	}
	if len(want) != len(c.Mounts) || credentials[key] == "" {
		return false
	}
	for _, m := range c.Mounts {
		if w, exists := want[m.Destination]; !exists || w != m {
			return false
		}
		delete(want, m.Destination)
	}
	found := false
	for _, env := range c.Config.Env {
		if v, ok := strings.CutPrefix(env, key+"="); ok {
			if found || v != credentials[key] {
				return false
			}
			found = true
		}
	}
	return found
}

func routeMatches(data []byte, expected bool) bool {
	var cfg *struct {
		TCP         map[string]json.RawMessage
		AllowFunnel map[string]bool
		Web         map[string]json.RawMessage
	}
	var sections map[string]json.RawMessage
	if json.Unmarshal(data, &cfg) != nil || cfg == nil || json.Unmarshal(data, &sections) != nil {
		return false
	}
	for section := range sections {
		if section != "TCP" && section != "AllowFunnel" && section != "Web" {
			return false
		}
	}
	for key := range cfg.Web {
		if strings.HasSuffix(key, ":9001") {
			return false
		}
	}
	for name, on := range cfg.AllowFunnel {
		if on && strings.HasSuffix(name, ":9001") {
			return false
		}
	}
	route, found := cfg.TCP["9001"]
	if !expected {
		return !found
	}
	var entry map[string]string
	return found && json.Unmarshal(route, &entry) == nil && len(entry) == 1 && entry["TCPForward"] == "127.0.0.1:9001"
}

func overlaps(a, b string) bool {
	a, b = path.Clean(a), path.Clean(b)
	return a == "/" || b == "/" || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func protectedMount(source string) bool {
	// App data is deliberately outside erasure. A parent bind can also
	// expose secrets.env and therefore needs the owner's handoff.
	if rest, ok := strings.CutPrefix(source, "/var/lib/stacksmith/services/"); ok {
		app, leaf, ok := strings.Cut(rest, "/")
		if ok && appName.MatchString(app) && leaf != "secrets.env" && !strings.HasPrefix(leaf, "secrets.env/") {
			return false
		}
	}
	return overlaps(source, settings) || overlaps(source, "/var/lib/stacksmith") || overlaps(source, maintenanceDir) ||
		overlaps(source, "/run/stacksmith-observer") || overlaps(source, "/var/run/stacksmith-observer") ||
		overlaps(source, "/usr/local/bin/stacksmith-recover") || strings.HasPrefix(source, "/usr/local/bin/stacksmith.previous-") ||
		strings.HasPrefix(source, "/usr/local/bin/stacksmith-recover.previous-")
}

func (c containerInspect) independent(s services, purge bool) bool {
	if c.Config.Labels["com.docker.compose.project"] == "stacksmith" ||
		s.Filter != nil && strings.EqualFold(c.Config.Labels["traefik.enable"], "true") {
		return false
	}
	for _, tx := range s.Containers {
		for _, ns := range []string{c.HostConfig.NetworkMode, c.HostConfig.IpcMode, c.HostConfig.PidMode} {
			if ref, ok := strings.CutPrefix(ns, "container:"); ok && (ref == tx.Name || strings.HasPrefix(tx.ID, ref)) {
				return false
			}
		}
		for _, from := range c.HostConfig.VolumesFrom {
			ref, _, _ := strings.Cut(from, ":")
			if ref == tx.Name || strings.HasPrefix(tx.ID, ref) {
				return false
			}
		}
	}
	if _, shared := c.NetworkSettings.Networks[s.Network.Name]; s.Network.Name != "" && (shared || c.HostConfig.NetworkMode == s.Network.Name) {
		return false
	}
	for _, m := range c.Mounts {
		if m.Type == "volume" && (m.Name == dataVolume || m.Name == certVolume) {
			return false
		}
		if m.Type != "bind" {
			continue
		}
		if !path.IsAbs(m.Source) || path.Clean(m.Source) != m.Source || s.Filter != nil && (overlaps(m.Source, "/run/stacksmith") || overlaps(m.Source, "/var/run/stacksmith")) ||
			len(s.Schedules) > 0 && overlaps(m.Source, "/run/stacksmith-observer") ||
			overlaps(m.Source, core) || overlaps(m.Source, "/var/lib/docker/volumes/"+dataVolume) ||
			overlaps(m.Source, "/var/lib/docker/volumes/"+certVolume) ||
			purge && protectedMount(m.Source) {
			return false
		}
	}
	return true
}
