package retire

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

func dockerInspect(ctx context.Context, kind, id string) ([]byte, error) {
	data, err := run(ctx, "docker", kind, "inspect", "--format", "{{json .}}", id)
	if err != nil {
		return nil, errOwnership
	}
	return []byte(data), nil
}

func readContainer(ctx context.Context, id string) (containerInspect, error) {
	data, err := dockerInspect(ctx, "container", id)
	if err != nil {
		return containerInspect{}, err
	}
	return decodeContainer(id, data)
}

func readNetwork(ctx context.Context, name string, expected []string) (resource, error) {
	data, err := dockerInspect(ctx, "network", name)
	if err != nil {
		return resource{}, err
	}
	return ownedNetwork(name, data, expected)
}

func readVolume(ctx context.Context, name string) (resource, error) {
	data, err := dockerInspect(ctx, "volume", name)
	if err != nil {
		return resource{}, err
	}
	v, err := ownedVolume(name, data)
	if err != nil {
		return resource{}, err
	}
	// A Docker volume has a reusable name rather than an immutable ID.
	// Also bind the protected local volume directory, not its changing data.
	dir := "/var/lib/docker/volumes/" + name
	if state.CheckPath(dir, false) != nil {
		return resource{}, errOwnership
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return resource{}, errOwnership
	}
	st := fi.Sys().(*syscall.Stat_t)
	v.Digest = plan.Digest([]any{v.Digest, st.Dev, st.Ino, st.Ctim.Nano()})
	return v, nil
}

func installationSettings(e Evidence, routed, logo bool) (map[string]string, string, error) {
	values := map[string]string{}
	var binds []string
	url, err := state.Read(settings + "/status-url")
	if err != nil || e.Server != "" && strings.TrimSpace(string(url)) != "https://"+e.Server+"/api/status" {
		return nil, "", errOwnership
	}
	binds = append(binds, plan.Digest(url))
	if routed {
		for _, dir := range []string{core + "/dynamic", core + "/certs"} {
			files, err := os.ReadDir(dir)
			if err != nil || len(files) > 0 {
				return nil, "", errors.New("Check additional Traefik routes and certificates. Hand off other sites and preserve their files first.")
			}
		}
		for _, name := range []string{"traefik.yml", ".env", "docker-compose.yml", "admin-password", "stacksmith.svg"} {
			if e.Role == "agent" && name != "traefik.yml" && name != ".env" || name == "stacksmith.svg" && !logo {
				// A joined Agent or an earlier Server never installed this file.
				// Do not treat an extra private file as ours during erasure.
				if !absent(core + "/" + name) {
					return nil, "", errOwnership
				}
				continue
			}
			body, err := state.Read(core + "/" + name)
			if err != nil {
				return nil, "", errOwnership
			}
			binds = append(binds, plan.Digest(body))
			if name == ".env" {
				for line := range strings.SplitSeq(string(body), "\n") {
					key, val, ok := strings.Cut(line, "=")
					if !ok || key != "AGENT_SECRET" && key != "CLOUDFLARE_DNS_API_TOKEN" {
						continue
					}
					if _, found := values[key]; found || val == "" {
						return nil, "", errOwnership
					}
					values[key] = val
				}
			}
		}
	}
	if e.Role == "agent" {
		secret, err := state.Read(settings + "/agent-secret")
		if err != nil || values["AGENT_SECRET"] != "" {
			return nil, "", errOwnership
		}
		values["AGENT_SECRET"] = strings.TrimSpace(string(secret))
		binds = append(binds, plan.Digest(secret))
	}
	return values, plan.Digest(binds), nil
}

func (s *services) inspectDocker(ctx context.Context, e Evidence, snapshot discovery.Snapshot, purge bool) error {
	active := e.Role != "" && e.Retired == nil
	if !absent(settings + "/docker") {
		return errOwnership
	}
	if !snapshot.Docker {
		// A CLI-only installation need not have Docker or systemd installed.
		if active || !absent(core) || s.Filter != nil || len(e.Apps) > 0 || !absent("/var/run/docker.sock") ||
			!absent("/var/lib/docker") || e.Retired != nil && len(e.Retired.Volumes) > 0 {
			return errors.New("Check Docker on this host. A complete local inventory is required before retiring managed resources.")
		}
		return nil
	}
	if active {
		if !plan.ValidID.MatchString(e.SetupID) || e.Role != snapshot.Role {
			return errOwnership
		}
		logo, err := maintenance.CheckManagedDefinitions(ctx, snapshot)
		if err != nil {
			return err
		}
		routed := !absent(core)
		values, digest, err := installationSettings(e, routed, logo)
		if err != nil {
			return err
		}
		s.Settings = digest
		t := snapshot.Tailscale
		if e.Role != "server" {
			if !t.ServeKnown || t.AgentFunnel || slices.Contains(t.ServeTCP, 9001) != t.AgentForward || t.AgentForward && !e.Forward {
				return errors.New("Cannot verify exclusive ownership of the private Agent route. Check Tailscale Serve, Funnel and external forwarding before removing the Agent.")
			}
			s.Forward = t.AgentForward
			if !agentRoute(ctx, s.Forward) {
				return errOwnership
			}
		}
		var endpoints []string
		for _, name := range []string{router, server, agent} {
			if name == router && !routed || name == server && e.Role == "agent" || name == agent && e.Role == "server" {
				continue
			}
			index := slices.IndexFunc(snapshot.Containers, func(c discovery.Container) bool { return c.Name == name })
			if index < 0 {
				return errOwnership
			}
			raw, err := readContainer(ctx, snapshot.Containers[index].ID)
			if err != nil || !raw.matches(name, e.Role, values, logo) {
				return errOwnership
			}
			s.Containers = append(s.Containers, raw.identity())
			if name != router {
				endpoints = append(endpoints, raw.ID)
			}
		}
		name := management
		if e.Role == "agent" {
			name = agentNet
		}
		s.Network, err = readNetwork(ctx, name, endpoints)
		if err != nil {
			return err
		}
		for _, v := range []string{certVolume, dataVolume} {
			if !routed || v == dataVolume && e.Role == "agent" {
				continue
			}
			resource, err := readVolume(ctx, v)
			if err != nil {
				return err
			}
			s.Volumes = append(s.Volumes, resource)
		}
	} else {
		if e.Retired == nil && !absent(core) {
			return errOwnership
		}
		if e.Retired != nil {
			if e.Role != "" {
				// After retirement there is no running Compose project to check.
				// The receipt binds the exact files, including any logo, instead.
				_, digest, err := installationSettings(e, !absent(core), !absent(core+"/stacksmith.svg"))
				if err != nil || digest != e.Retired.Settings {
					return errDrift
				}
				s.Settings = digest
			} else if !absent(core) {
				return errOwnership
			}
			for _, prior := range e.Retired.Volumes {
				v, err := readVolume(ctx, prior.Name)
				if err != nil || v != prior {
					return errDrift
				}
				s.Volumes = append(s.Volumes, v)
			}
		}
	}
	if !s.reservedResources(ctx) {
		return errOwnership
	}
	return s.checkConsumers(ctx, purge)
}

// Reject even unused resources bearing a reserved name unless the exact
// local project and its installation records account for each one.
func (s services) reservedResources(ctx context.Context) bool {
	for _, name := range []string{certVolume, dataVolume} {
		present := slices.ContainsFunc(s.Volumes, func(r resource) bool { return r.Name == name })
		names, err := run(ctx, "docker", "volume", "ls", "--format", "{{.Name}}")
		if err != nil || slices.Contains(strings.Fields(names), name) != present {
			return false
		}
	}
	names, err := run(ctx, "docker", "network", "ls", "--format", "{{.Name}}")
	if err != nil {
		return false
	}
	for _, name := range []string{management, agentNet} {
		count := 0
		for _, found := range strings.Fields(names) {
			if found == name {
				count++
			}
		}
		if count > 1 || (count == 1) != (s.Network.Name == name) {
			return false
		}
	}
	return true
}

func (s services) checkConsumers(ctx context.Context, purge bool) error {
	ids, err := run(ctx, "docker", "ps", "--all", "--quiet", "--no-trunc")
	if err != nil {
		return errOwnership
	}
	for _, id := range strings.Fields(ids) {
		if !plan.ValidID.MatchString(id) {
			return errOwnership
		}
		raw, err := readContainer(ctx, id)
		if err != nil {
			return err
		}
		if slices.Contains(s.Containers, raw.identity()) {
			continue
		}
		if slices.Contains([]string{"/" + agent, "/" + server, "/" + router, "/portainer_agent__stacksmith_previous"}, raw.Name) ||
			!raw.independent(s, purge) {
			return errShared
		}
	}
	after, err := run(ctx, "docker", "ps", "--all", "--quiet", "--no-trunc")
	if err != nil || ids != after {
		return errDrift
	}
	return nil
}

func dockerAbsent(ctx context.Context, kind, name string) bool {
	args := []string{kind, "ls", "--format", "{{.Name}}"}
	if kind == "container" {
		args = []string{"ps", "--all", "--format", "{{.Names}}"}
	}
	out, err := run(ctx, "docker", args...)
	return err == nil && !slices.Contains(strings.Fields(out), name)
}

func (c Change) removeContainer(ctx context.Context, r resource) error {
	if err := c.Services.checkConsumers(ctx, c.Target == "purge"); err != nil {
		return err
	}
	active, err := readContainer(ctx, r.ID)
	if err != nil || active.identity() != r || active.State.Status != "running" {
		return errDrift
	}
	if _, err := run(ctx, "docker", "container", "stop", r.ID); err != nil {
		return err
	}
	stopped, err := readContainer(ctx, r.ID)
	if err != nil || stopped.identity() != r || stopped.State.Status != "exited" {
		return errDrift
	}
	if _, err := run(ctx, "docker", "container", "rm", r.ID); err != nil || !dockerAbsent(ctx, "container", r.Name) {
		return progress.Failure("Check " + r.Name + " and the reviewed volumes in Docker.")
	}
	return nil
}

func (c Change) removeNetwork(ctx context.Context) error {
	n := c.Services.Network
	fresh, err := readNetwork(ctx, n.Name, nil)
	if err != nil || fresh != n {
		return errDrift
	}
	if _, err := run(ctx, "docker", "network", "rm", n.ID); err != nil || !dockerAbsent(ctx, "network", n.Name) {
		return errDrift
	}
	return nil
}

func (c Change) removeVolume(ctx context.Context, v resource) error {
	if err := c.Services.checkConsumers(ctx, true); err != nil {
		return err
	}
	fresh, err := readVolume(ctx, v.Name)
	if err != nil || fresh != v {
		return errDrift
	}
	if _, err := run(ctx, "docker", "volume", "rm", v.Name); err != nil || !dockerAbsent(ctx, "volume", v.Name) {
		return progress.Failure("Check the remaining volume " + v.Name + " with its owner.")
	}
	return nil
}

func agentRoute(ctx context.Context, expected bool) bool {
	data, err := run(ctx, "tailscale", "serve", "status", "--json")
	return err == nil && routeMatches([]byte(data), expected)
}

func removeForward(ctx context.Context) error {
	if !agentRoute(ctx, true) {
		return errDrift
	}
	if _, err := run(ctx, "tailscale", "serve", "--tcp=9001", "tcp://127.0.0.1:9001", "off"); err != nil || !agentRoute(ctx, false) {
		return progress.Failure("Check the private Tailscale route on TCP 9001.")
	}
	return nil
}
