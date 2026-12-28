package base

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
			return false, errors.New("preserve existing filter overrides")
		}
		if props["LoadState"] == "not-found" && vacant(unit) {
			continue
		}
		data, e := state.Read(unit)
		expected, err := asset(name)
		if e != nil || err != nil || !bytes.Equal(data, expected) || props["LoadState"] != "loaded" || props["FragmentPath"] != unit || props["NeedDaemonReload"] != "no" {
			return false, errors.New("unexpected filter unit or ownership; preserve existing installation")
		}
		count++
	}
	if count != 0 && count != len(units) {
		return false, errors.New("partial filter installation; manual review required")
	}
	if count == 0 && (!vacant(filterSocket) || !vacant(unitsDir+"sockets.target.wants/stacksmith-filter.socket")) {
		return false, errors.New("unexpected filter socket or activation link")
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
				return false, errors.New("dedicated filter directory contains unrelated files")
			}
		}
	}
	return count > 0, nil
}

func planFilter(ctx context.Context, c *Change) error {
	exe, err := os.Executable()
	fi, e := os.Lstat(binary)
	if err != nil || exe != binary || e != nil || !trustedFile(fi) || state.CheckPath("/usr/local/bin", false) != nil {
		return errors.New("install the verified root-owned executable at /usr/local/bin/stacksmith first")
	}
	c.FilterExisting, err = filterExists(ctx)
	if err != nil {
		return err
	}
	if c.FilterExisting {
		if _, err = run(ctx, "systemctl", "is-active", "--quiet", "stacksmith-filter.socket"); err != nil {
			return errors.New("existing filter socket inactive; review its installation")
		}
		c.Impact.Preserves = append(c.Impact.Preserves, "Existing Stacksmith filter units")
	} else {
		c.Impact.Changes = append(c.Impact.Changes, "Install systemd socket and Docker discovery filter")
	}
	c.Impact.Verification = append(c.Impact.Verification, "Confirm Docker negotiation through the filtered Unix socket")
	return nil
}

func installFilter(ctx context.Context, c Change) error {
	existing, e := filterExists(ctx)
	if e != nil || existing != c.FilterExisting {
		return errors.New("filter installation changed; re-plan")
	}
	if !existing {
		for _, name := range units {
			data, e := asset(name)
			if e != nil {
				return e
			}
			if e = state.WriteNew(unitsDir+name, data); e != nil {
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
	if e = state.CheckPath(socketDir, false); e != nil {
		return e
	}
	fi, e := os.Lstat(filterSocket)
	if e != nil || !trustedSocket(fi) {
		return progress.Failure("Expected a root-only discovery socket")
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filterSocket)
	}}
	client := http.Client{Timeout: 10 * time.Second, Transport: tr, CheckRedirect: noRedirect}
	req, e := http.NewRequestWithContext(ctx, "GET", "http://docker/_ping", nil)
	if e != nil {
		return e
	}
	resp, e := client.Do(req)
	if e != nil {
		return progress.Failure("Filtered Docker endpoint unavailable")
	}
	defer resp.Body.Close()
	body, e := io.ReadAll(io.LimitReader(resp.Body, 32))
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
		return errors.New("require Engine 28+ for loopback port isolation")
	}
	dir, e := run(ctx, "docker", "info", "--format", "{{.DockerRootDir}}")
	if e != nil || dir != "/var/lib/docker" {
		return errors.New("custom Docker volume directory requires manual Agent provisioning")
	}
	nets, e := run(ctx, "docker", "network", "ls", "--format", "{{.Name}}")
	if e != nil || slices.Contains(strings.Fields(nets), "stacksmith_agent") {
		return errors.New("cannot establish a fresh Agent bridge")
	}
	return nil
}

func checkRouting(ctx context.Context, server bool) error {
	if _, e := run(ctx, "docker", "compose", "version"); e != nil {
		return e
	}
	// Existing opt-in labels would become live when this provider starts.
	labels, e := run(ctx, "docker", "ps", "-aq", "--filter", "label=traefik.enable")
	if e != nil || labels != "" {
		return errors.New("cannot establish an empty Traefik provider; inspect existing container labels before migration")
	}
	checks := map[string][]string{"volume": {"stacksmith_traefik-certificates"}}
	if server {
		checks["volume"] = append(checks["volume"], "stacksmith_portainer-data")
		checks["network"] = []string{"stacksmith_management"}
	}
	for kind, names := range checks {
		out, e := run(ctx, "docker", kind, "ls", "--format", "{{.Name}}")
		if e != nil {
			return e
		}
		for _, n := range names {
			if slices.Contains(strings.Fields(out), n) {
				return fmt.Errorf("refusing to reuse existing %s", n)
			}
		}
	}
	return nil
}

func checkBindings(s discovery.Snapshot, c Change) error {
	for _, v := range s.Containers {
		for _, p := range v.Ports {
			if p.Protocol != "tcp" {
				continue
			}
			all := p.HostIP == "" || p.HostIP == "::" || p.HostIP == "0.0.0.0"
			if c.agent() && p.HostPort == 9001 && (all || p.HostIP == "127.0.0.1") ||
				c.routing() && (p.HostPort == 80 || p.HostPort == 443) && (all || p.HostIP == c.Address || p.HostIP == "127.0.0.2") ||
				c.routing() && p.HostPort == 8082 && (all || p.HostIP == "127.0.0.2") {
				return fmt.Errorf("preserve existing Docker listener on TCP %d", p.HostPort)
			}
		}
	}
	return nil
}

func checkCoreState(s discovery.Snapshot, role string) bool {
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

func checkAgentState(s discovery.Snapshot, combined bool) bool {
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
