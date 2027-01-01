package base

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

const unitsDir = "/etc/systemd/system/"
const socketDir = "/run/stacksmith"
const filterSocket = socketDir + "/docker.sock"

// These descriptions are part of saved setup reviews. Keep the reader in
// FilterPlan compatible when changing them.
const installFilterChange = "Install the systemd Docker socket filter."
const preserveFilterUnits = "existing filter units"

var units = []string{"stacksmith-filter.service", "stacksmith-filter.socket"}

func asset(name string) ([]byte, error) {
	data, e := assets.ReadFile("assets/" + name)
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), e
}

// Verify both loaded systemd metadata and the exact unit bodies. A local
// override or shadowed unit belongs to the operator and must not be enabled.
func filterExists(ctx context.Context) (bool, error) {
	count := 0
	for _, name := range units {
		unit := unitsDir + name
		out, e := run(ctx, "systemctl", "show", "--no-pager", "--property=FragmentPath,DropInPaths,LoadState,NeedDaemonReload", name)
		if e != nil {
			return false, e
		}
		props := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			k, v, _ := strings.Cut(line, "=")
			props[k] = v
		}
		if props["DropInPaths"] != "" || !vacant(unit+".d") {
			return false, errors.New("Preserve the existing filter overrides and check who manages them.")
		}
		if props["LoadState"] == "not-found" && vacant(unit) {
			continue
		}
		data, e := state.Read(unit)
		expected, err := asset(name)
		if e != nil || err != nil || !bytes.Equal(data, expected) || props["LoadState"] != "loaded" || props["FragmentPath"] != unit || props["NeedDaemonReload"] != "no" {
			return false, errors.New("The filter unit or its owner differs from the expected installation. Preserve the existing files for review.")
		}
		count++
	}
	if count != 0 && count != len(units) {
		return false, errors.New("The existing filter installation is incomplete. Review its systemd units before continuing.")
	}
	if count == 0 && (!vacant(filterSocket) || !vacant(unitsDir+"sockets.target.wants/stacksmith-filter.socket")) {
		return false, errors.New("Check the existing filter socket or activation link before setup.")
	}
	if !vacant(socketDir) {
		if e := state.CheckPath(socketDir, false); e != nil {
			return false, e
		}
		entries, e := os.ReadDir(socketDir)
		if e != nil {
			return false, e
		}
		for _, entry := range entries {
			if entry.Name() != "docker.sock" || entry.Type()&os.ModeSocket == 0 {
				return false, errors.New("The filter directory contains unrelated files. Check their owner and purpose before setup.")
			}
		}
	}
	return count > 0, nil
}

func planFilter(ctx context.Context, c *Change) error {
	exe, err := os.Executable()
	fi, e := os.Lstat(binary)
	if err != nil || exe != binary || e != nil || !trustedFile(fi) || state.CheckPath("/usr/local/bin", false) != nil {
		return errors.New("Install the verified root-owned executable at /usr/local/bin/stacksmith first.")
	}
	c.FilterExisting, err = filterExists(ctx)
	if err != nil {
		return err
	}
	if c.FilterExisting {
		if _, err = run(ctx, "systemctl", "is-active", "--quiet", "stacksmith-filter.socket"); err != nil {
			return errors.New("The existing filter socket is inactive. Check its installation before continuing.")
		}
		c.Impact.Preserves = append(c.Impact.Preserves, preserveFilterUnits)
	} else {
		c.Impact.Changes = append(c.Impact.Changes, installFilterChange)
	}
	c.Impact.Verification = append(c.Impact.Verification, "Confirm Docker negotiation through the filtered Unix socket")
	return nil
}

// A request to an existing systemd socket can start its service. This
// needs a decision even though there are no unit files to install.
func (c *Change) describeStandaloneFilter() {
	const handoff = "Existing containers keep their mounts. Switching Traefik is a separate step."
	if c.FilterExisting {
		c.Impact.Recovery = "Keep the existing units and investigate any failed socket check before switching Traefik."
		c.Impact.Verification = append(c.Impact.Verification, "Testing the installed socket may start the Docker filter service.")
		c.Impact = c.Impact.WithReview("The Docker filter is already installed. Testing the socket may start its service.",
			filterSocket, handoff)
		return
	}
	c.Impact = c.Impact.WithReview("Install the systemd Docker filter. Enable its socket now and at boot.",
		"Only root can use this socket for filtered Docker access", filterSocket, handoff,
		"If installation stops, partial files can remain.")
}

func installFilter(ctx context.Context, c Change) error {
	existing, e := filterExists(ctx)
	if e != nil || existing != c.FilterExisting {
		return progress.Failure("The filter installation changed. Review the systemd units and socket before continuing")
	}
	if !existing {
		for _, name := range units {
			data, e := asset(name)
			if e != nil {
				return e
			}
			if e = writeNew(ctx, unitsDir+name, data); e != nil {
				return e
			}
		}
		if _, e = run(ctx, "systemd-analyze", "verify", unitsDir+units[0], unitsDir+units[1]); e != nil {
			return e
		}
		if _, e = run(ctx, "systemctl", "daemon-reload"); e != nil {
			return e
		}
		if ok, err := filterExists(ctx); err != nil || !ok {
			return progress.Failure("New filter units did not load as expected")
		}
		if _, e = run(ctx, "systemctl", "enable", "--now", "stacksmith-filter.socket"); e != nil {
			return e
		}
	}
	if _, e = run(ctx, "systemctl", "is-active", "--quiet", "stacksmith-filter.socket"); e != nil {
		return e
	}
	return verifyFilterSocket(ctx)
}

// VerifyFilter checks the installed units and live discovery route without
// enabling the socket or deliberately activating an idle service. Installation
// alone may use a first ping to activate a newly installed filter.
func VerifyFilter(ctx context.Context) error {
	var check Change
	if err := planFilter(ctx, &check); err != nil {
		return err
	}
	if !check.FilterExisting {
		return errors.New("The discovery filter is missing. Check how Traefik reaches Docker before continuing.")
	}
	if _, err := run(ctx, "systemctl", "is-active", "--quiet", "stacksmith-filter.service"); err != nil {
		return errors.New("The discovery filter service is inactive or unavailable. Check its status before continuing.")
	}
	return verifyFilterSocket(ctx)
}

func verifyFilterSocket(ctx context.Context) error {
	if e := state.CheckPath(socketDir, false); e != nil {
		return e
	}
	fi, e := os.Lstat(filterSocket)
	if e != nil || !trustedSocket(fi) {
		return progress.Failure("Expected a root-only discovery socket")
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filterSocket)
	}}
	return pingFilter(ctx, tr)
}

func pingFilter(ctx context.Context, tr http.RoundTripper) error {
	client := http.Client{Timeout: 10 * time.Second, Transport: tr, CheckRedirect: noRedirect}
	req, e := http.NewRequestWithContext(ctx, "GET", "http://docker/_ping", nil)
	if e != nil {
		return e
	}
	resp, e := client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return progress.Failure("Filtered Docker endpoint unavailable")
	}
	defer resp.Body.Close()
	body, e := io.ReadAll(io.LimitReader(resp.Body, 32))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if resp.StatusCode != 200 || e != nil || string(body) != "OK" || resp.Header.Get("API-Version") == "" {
		return progress.Failure("Discovery socket failed Docker negotiation")
	}
	return nil
}
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func checkAgent(ctx context.Context) error {
	v, e := run(ctx, "docker", "version", "--format", "{{.Server.Version}}")
	if e != nil {
		return e
	}
	a, _, _ := strings.Cut(v, ".")
	major, _ := strconv.Atoi(a)
	if major < 28 {
		return errors.New("Use Docker Engine 28 or later for loopback port isolation")
	}
	dir, e := run(ctx, "docker", "info", "--format", "{{.DockerRootDir}}")
	if e != nil || dir != "/var/lib/docker" {
		return errors.New("Check Docker storage. An Agent with a custom volume directory needs a manual installation")
	}
	nets, e := run(ctx, "docker", "network", "ls", "--format", "{{.Name}}")
	if e != nil || slices.Contains(strings.Fields(nets), "stacksmith_agent") {
		return errors.New("Check the Docker network list and preserve any existing stacksmith_agent bridge")
	}
	return nil
}

func (r *Readiness) dockerResources(ctx context.Context, server bool, invoke func(context.Context, string, ...string) (string, error)) {
	docker := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return invoke(ctx, "docker", args...)
	}
	if _, err := docker("compose", "version"); err != nil {
		r.add("docker.compose", "Docker Compose", "unchecked", "Check that Compose v2 is available")
	} else {
		r.add("docker.compose", "Docker Compose", "clear", "")
	}
	// Existing opt-in labels would become live when this provider starts.
	labels, err := docker("ps", "-aq", "--filter", "label=traefik.enable")
	switch {
	case err != nil:
		r.add("docker.labels", "Traefik provider", "unchecked", "Check access to container labels")
	case labels != "":
		r.add("docker.labels", "Traefik provider", "blocked", "Inspect existing traefik.enable labels before migration")
	default:
		r.add("docker.labels", "Traefik provider", "clear", "")
	}
	reserved := func(kind string, names ...string) {
		out, err := docker(kind, "ls", "--format", "{{.Name}}")
		list := strings.Split(out, "\n")
		for _, name := range names {
			id, resource := "docker."+kind+"."+name, kind+" "+name
			switch {
			case err != nil:
				r.add(id, resource, "unchecked", "Check access to the Docker "+kind+" list")
			case slices.Contains(list, name):
				r.add(id, resource, "blocked", "Already exists. Preserve it and confirm its owner")
			default:
				r.add(id, resource, "clear", "")
			}
		}
	}
	volumes := []string{"stacksmith_traefik-certificates"}
	if server {
		volumes = append(volumes, "stacksmith_portainer-data")
	}
	reserved("volume", volumes...)
	if server {
		reserved("network", "stacksmith_management")
	}
}

// CheckCoreState matches the managed router and Server to the reviewed role.
func CheckCoreState(s discovery.Snapshot, role string) bool {
	if role != "join" && role != "server" && role != "combined" {
		return false
	}
	router, server := false, false
	for _, v := range s.Containers {
		if v.Project != "stacksmith" {
			continue
		}
		if v.State != "running" || v.Owner != "stacksmith" || v.Privileged || len(v.Ports) != 0 {
			return false
		}
		switch v.Name {
		case "stacksmith_traefik":
			router = v.Kind == "traefik" && v.HostNetwork && !v.DockerSocket && !v.InsecureAPI
		case "stacksmith_portainer":
			server = v.Kind == "portainer" && !v.HostNetwork && v.DockerSocket == (role == "server") && v.AgentSecret && slices.Equal(v.Networks, []string{"stacksmith_management"})
			if !server {
				return false
			}
		default:
			return false
		}
	}
	return s.Docker && router && server == (role != "join")
}

// CheckAgentState checks the private Agent listener, network and Docker access.
func CheckAgentState(s discovery.Snapshot, combined bool) bool {
	if !s.Docker {
		return false
	}
	for _, v := range s.Containers {
		if v.Name != "portainer_agent" {
			continue
		}
		if v.State != "running" || v.Kind != "agent" || v.Owner != "stacksmith" || !v.AgentSecret || !v.DockerSocket || len(v.Ports) != 1 || len(v.Networks) != 1 {
			return false
		}
		if combined && v.Networks[0] != "stacksmith_management" || !combined && v.Networks[0] != "stacksmith_agent" {
			return false
		}
		p := v.Ports[0]
		return p.ContainerPort == 9001 && p.HostPort == 9001 && p.Protocol == "tcp" && p.HostIP == "127.0.0.1"
	}
	return false
}
