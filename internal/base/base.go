// Package base installs a new management plane, an agent, or the independent
// Traefik filter. Existing installations belong to the adoption workflow.
package base

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"go.yaml.in/yaml/v3"
)

//go:embed assets/*
var assets embed.FS

const root = "/etc/stacksmith"
const core = root + "/core"
const binary = "/usr/local/bin/stacksmith"

type Config struct {
	Server      string   `yaml:"server"`
	Email       string   `yaml:"email,omitempty"`
	AdminAccess string   `yaml:"adminAccess,omitempty"`
	AdminIPs    []string `yaml:"adminIPs,omitempty"`
	AgentIPs    []string `yaml:"agentIPs,omitempty"`
	Forward     bool     `yaml:"forwardAgent,omitempty"`
	Routing     bool     `yaml:"routing,omitempty"`
}
type Change struct {
	Impact                                                        plan.Impact
	Target, Address, ServerAddress, Version, Settings, Credential string
	ServerConfig                                                  Config
	RoutingToken                                                  string
	FilterExisting                                                bool
}

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
var email = regexp.MustCompile(`^[a-zA-Z0-9+_.-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,63}$`)
var token = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func parse(b []byte, mode string) (Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if len(b) > 65536 || dec.Decode(&cfg) != nil || dec.Decode(&struct{}{}) != io.EOF || !ValidServer(cfg.Server) {
		return cfg, errors.New("provide a single valid bootstrap YAML document with the management FQDN")
	}
	if mode == "join" {
		if cfg.AdminAccess != "" || len(cfg.AdminIPs) != 0 || len(cfg.AgentIPs) != 0 || cfg.Routing != (cfg.Email != "") || cfg.Routing && !ValidEmail(cfg.Email) {
			return cfg, errors.New("agent accepts server, forwardAgent, and an optional routing flag with ACME email only")
		}
		return cfg, nil
	}
	if mode != "server" && mode != "combined" {
		return cfg, errors.New("invalid bootstrap role")
	}
	if !ValidEmail(cfg.Email) || cfg.Forward || cfg.Routing {
		return cfg, errors.New("server needs an ACME email and no Agent routing options")
	}
	return cfg, cfg.CheckAccess()
}
func command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	c.Dir = "/"
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_CONFIG=/etc/stacksmith/docker"}
	c.WaitDelay = time.Second
	return c
}
func run(ctx context.Context, exe string, args ...string) (string, error) {
	data, e := command(ctx, exe, args...).Output()
	if e != nil {
		return "", progress.Failure(exe + " " + args[0] + " failed. Inspect local service state")
	}
	return strings.TrimSpace(string(data)), nil
}
func serverVersion(ctx context.Context, host, endpoint string) (string, error) {
	// Never probe a public, LAN or loopback endpoint supplied by bootstrap data.
	ip, e := netip.ParseAddr(endpoint)
	if e != nil || !tailnet.Contains(ip) {
		return "", errors.New("expected exactly one Tailscale IPv4 endpoint")
	}
	return versionAt(ctx, host, net.JoinHostPort(endpoint, "443"))
}

func versionAt(ctx context.Context, host, listener string) (string, error) {
	client := http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp4", listener)
	}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+host+"/api/status", nil)
	if err != nil {
		return "", err
	}
	resp, e := client.Do(req)
	if e != nil {
		return "", errors.New("Portainer status HTTPS validation failed")
	}
	defer resp.Body.Close()
	var out struct{ Version string }
	data, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if resp.StatusCode != 200 || e != nil || len(data) > 65536 || json.Unmarshal(data, &out) != nil || !version.MatchString(out.Version) {
		return "", errors.New("expected HTTPS 200 and a numeric Portainer Server version")
	}
	return out.Version, nil
}
func credential(target string) (string, error) {
	name := "cloudflare-token"
	if target == "join" {
		name = "agent-secret"
	}
	b, e := state.Read(root + "/" + name)
	if e != nil {
		return "", e
	}
	t := strings.TrimSpace(string(b))
	if !validToken(t) {
		return "", errors.New("expected a private high-entropy token file, 32–256 characters")
	}
	return t, nil
}

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

func ValidServer(host string) bool {
	return len(host) <= 253 && hostname.MatchString(host) && !placeholder(host)
}

func placeholder(host string) bool {
	for _, suffix := range []string{"example.com", "example.net", "example.org", "invalid", "localhost", "example"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}
func ValidEmail(value string) bool {
	_, domain, _ := strings.Cut(value, "@")
	return len(value) <= 254 && email.MatchString(value) && hostname.MatchString(strings.ToLower(domain)) && !placeholder(strings.ToLower(domain))
}
func validToken(value string) bool {
	if !token.MatchString(value) {
		return false
	}
	lower := strings.ToLower(value)
	for _, marker := range []string{"change-me", "change_me", "changeme", "placeholder", "replace-with", "your-cloudflare"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return strings.Trim(value, value[:1]) != ""
}

func vacant(path string) bool {
	_, e := os.Lstat(path)
	return errors.Is(e, os.ErrNotExist)
}
func containerCollision(s discovery.Snapshot, routing bool) bool {
	for _, v := range s.Containers {
		if v.Kind == "portainer" || v.Kind == "agent" || v.Project == "stacksmith" || v.Name == "stacksmith_portainer" || v.Name == "portainer_agent" || routing && (v.Kind == "traefik" || v.Name == "stacksmith_traefik") {
			return true
		}
	}
	return false
}
func (c Change) routing() bool { return c.Target != "join" || c.ServerConfig.Routing }
func (c Change) agent() bool   { return c.Target == "join" || c.Target == "combined" }

const bootstrapPath = root + "/bootstrap.yml"

func (c *Change) loadBootstrap(path string) error {
	b, err := state.Read(path)
	if err != nil {
		if c.Target == "server" && path == bootstrapPath && errors.Is(err, os.ErrNotExist) {
			return ErrServerInputs
		}
		return err
	}
	c.ServerConfig, err = parse(b, c.Target)
	c.Settings = plan.Digest(b)
	return err
}

func Plan(ctx context.Context, s discovery.Snapshot, target, path string) (Change, error) {
	c := Change{Target: target, Impact: plan.Impact{Changes: []string{}, Preserves: []string{"Existing applications, volumes and timers"}, Restarts: []string{}, Downtime: "None expected for new resources", Recovery: "No automatic teardown. Inspect partial resources before retrying.", Verification: []string{}}}
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	// For Server, checkHost includes missing Docker evidence in its report.
	if s.OS != "linux" || !s.Docker && target != "server" {
		return c, errors.New("complete Linux Docker inventory required")
	}
	if target == "filter" {
		if path != "" {
			return c, errors.New("init filter does not accept a bootstrap configuration")
		}
		if !vacant(root + "/docker") {
			return c, errors.New("reserved Docker configuration path already present; preserve it for review")
		}
		err := planFilter(ctx, &c)
		return c, err
	}
	if target != "join" && target != "server" && target != "combined" {
		return c, errors.New("choose server, combined or filter")
	}
	if path == "" {
		path = bootstrapPath
	}
	// Only join needs the configuration to decide whether to check routing.
	if target == "join" {
		if err := c.loadBootstrap(path); err != nil {
			return c, err
		}
	}
	local := checkHost(ctx, s, c)
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	if err := local.Err(); err != nil {
		return c, err
	}
	c.Address = local.Address
	if target != "join" {
		if err := c.loadBootstrap(path); err != nil {
			return c, err
		}
	}
	cfg := c.ServerConfig
	if cfg.AdminAccess == Loopback {
		local.loopback(&s)
		if err := local.Err(); err != nil {
			return c, err
		}
	}
	var err error
	c.ServerAddress, err = resolveServer(ctx, cfg.Server, c.Address, target == "join")
	if err != nil {
		return c, err
	}
	secret, e := credential(target)
	if e != nil {
		if target == "server" && path == bootstrapPath && errors.Is(e, os.ErrNotExist) {
			return c, ErrServerInputs
		}
		return c, e
	}
	c.Credential = plan.Digest(secret)
	if c.routing() {
		if e = planFilter(ctx, &c); e != nil {
			return c, e
		}
		if target == "join" {
			token, e := credential("cloudflare")
			if e != nil {
				return c, e
			}
			c.RoutingToken = plan.Digest(token)
		}
		c.Impact.Changes = append(c.Impact.Changes, "Deploy host-network Traefik on "+c.Address+" and loopback using the dedicated Cloudflare token")
		c.Impact.Verification = append(c.Impact.Verification, "Confirm Traefik HTTPS listener and private ping endpoint")
	}
	if c.agent() {
		if !vacantAgentTCP(s.Tailscale) {
			return c, errors.New("cannot establish an unused private Tailscale listener on 9001")
		}
		if e = checkAgent(ctx); e != nil {
			return c, e
		}
		c.Impact.Verification = append(c.Impact.Verification, "Verify local version and loopback-only agent listener. Confirm authenticated registration independently in Portainer")
	}
	if target == "join" {
		c.Version, e = serverVersion(ctx, cfg.Server, c.ServerAddress)
		if e != nil {
			return c, e
		}
		c.Impact.Changes = append(c.Impact.Changes, "Create a dedicated stacksmith_agent bridge and grant "+cfg.Server+" Docker administration via portainer/agent:"+c.Version+" on 127.0.0.1:9001")
		if cfg.Forward {
			c.Impact.Changes = append(c.Impact.Changes, "Forward Tailscale TCP 9001. Confirm tailnet policy restricts this to the management host before approval.")
		}
	} else {
		c.Impact.Changes = append(c.Impact.Changes, "Create private management bridge, deploy Portainer Server with a locally served Stacksmith logo and generate initial credentials")
		c.Impact.Changes = append(c.Impact.Changes, cfg.AccessSummary(c.Address)...)
		c.Impact.Preserves = append(c.Impact.Preserves, "Operator-managed access policy and forwarding")
		if target == "combined" {
			c.Impact.Changes = append(c.Impact.Changes, "Grant local Docker administration to the version-matched standalone Agent via stacksmith_management and loopback only. Register portainer_agent:9001 in Portainer.")
		} else {
			c.Impact.Changes = append(c.Impact.Changes, "Grant local Docker administration directly to Portainer Server")
		}
		c.Impact.Verification = append(c.Impact.Verification, "Verify Portainer status via trusted HTTPS on "+cfg.Server)
		if cfg.AdminAccess == Loopback {
			c.Impact.Verification = append(c.Impact.Verification, "Check the same version via the loopback TLS listener. Test permitted, denied and revoked clients independently.")
		}
	}
	return c, nil
}

func vacantAgentTCP(t discovery.Tailscale) bool {
	return t.ServeKnown && !slices.Contains(t.ServeTCP, 9001) && !t.AgentFunnel && !t.AgentForward
}

func fresh() string { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

func serverCompose(combined bool) ([]byte, error) {
	data, e := asset("docker-compose.yml")
	if e != nil {
		return nil, e
	}
	if combined {
		// Combined hosts use the dedicated standalone Agent for local administration.
		data = bytes.ReplaceAll(data, []byte("      - /var/run/docker.sock:/var/run/docker.sock\n"), nil)
		if bytes.Contains(data, []byte("docker.sock")) {
			return nil, errors.New("unexpected management socket mount")
		}
	}
	return data, nil
}

func provision(ctx context.Context, c Change, token, agent string) error {
	server := c.Target != "join"
	if e := checkRouting(ctx, c); e != nil {
		return e
	}
	if e := state.CheckPath(root, false); e != nil {
		return e
	}
	if e := os.Mkdir(core, 0700); e != nil {
		return e
	}
	for _, name := range []string{"dynamic", "certs"} {
		if e := state.PrivateDir(core + "/" + name); e != nil {
			return e
		}
	}
	cfg := c.ServerConfig
	env := []string{"TRAEFIK_TAILSCALE_IP=" + c.Address, "TRAEFIK_SECONDARY_IP=127.0.0.2", "ACME_EMAIL=" + cfg.Email, "CLOUDFLARE_DNS_API_TOKEN=" + token, "TRAEFIK_DYNAMIC_CONFIG_DIR=" + core + "/dynamic", "TRAEFIK_CERTS_DIR=" + core + "/certs"}
	pre := []string{"compose", "--project-directory", core, "--env-file", core + "/.env", "-p", "stacksmith"}
	if server {
		app, e := serverCompose(c.Target == "combined")
		if e != nil {
			return e
		}
		if e = state.WriteNew(core+"/docker-compose.yml", app); e != nil {
			return e
		}
		if e = state.WriteNew(core+"/stacksmith.svg", stacksmith.PortainerLogo()); e != nil {
			return e
		}
		pre = append(pre, "-f", core+"/docker-compose.yml")
		if e = state.WriteNew(core+"/admin-password", []byte(fresh())); e != nil {
			return e
		}
		env = append(env, cfg.managementEnv(c.Address)...)
		env = append(env, "AGENT_SECRET="+agent)
	}
	tf, e := cfg.traefikCompose()
	if e != nil {
		return e
	}
	if e = state.WriteNew(core+"/traefik.yml", tf); e != nil {
		return e
	}
	pre = append(pre, "-f", core+"/traefik.yml")
	if e = state.WriteNew(core+"/.env", []byte(strings.Join(env, "\n")+"\n")); e != nil {
		return e
	}
	for _, args := range [][]string{{"config", "--quiet"}, {"up", "-d", "--no-recreate", "--wait", "--wait-timeout", "90"}} {
		if _, e := run(ctx, "docker", append(pre, args...)...); e != nil {
			if args[0] == "up" {
				return progress.Failure("Compose startup unconfirmed. Preserve partial resources and inspect host port conflicts and Docker state")
			}
			return e
		}
	}
	if e = waitFor(ctx, 30, func() bool { return healthyRouter(ctx, c.Address) }, "Traefik listener check failed. Inspect service logs and port conflicts"); e != nil {
		return e
	}
	s, e := discovery.Collect(ctx)
	if e != nil || !checkCoreState(s, c.Target) {
		return progress.Failure("Unexpected Docker metadata after provisioning. Inspect core services")
	}
	return nil
}

func Apply(ctx context.Context, c Change) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.Target == "filter" {
		return installFilter(ctx, c)
	}
	if c.Target != "server" && c.Target != "combined" && c.Target != "join" {
		return errors.New("invalid bootstrap target")
	}
	if !vacant(root+"/status-url") || !vacant(core) {
		return errors.New("existing status URL or core configuration found")
	}
	cfg := c.ServerConfig
	secret, err := credential(c.Target)
	if err != nil || plan.Digest(secret) != c.Credential {
		return errors.New("credential changed")
	}
	dns, agent := secret, ""
	v := c.Version
	if c.Target == "join" {
		agent = secret
		if cfg.Routing {
			dns, err = credential("cloudflare")
			if err != nil || plan.Digest(dns) != c.RoutingToken {
				return errors.New("routing credential changed")
			}
		}
	} else {
		agent = fresh()
	}
	if c.routing() {
		if err = checkRouting(ctx, c); err != nil {
			return err
		}
		if err = installFilter(ctx, c); err != nil {
			return err
		}
		if err = provision(ctx, c, dns, agent); err != nil {
			return err
		}
	}
	if c.Target != "join" {
		err = waitFor(ctx, 30, func() bool {
			var e error
			v, e = serverVersion(ctx, cfg.Server, c.ServerAddress)
			if e == nil && cfg.AdminAccess == Loopback {
				local, err := versionAt(ctx, cfg.authority(), adminListener)
				return err == nil && local == v
			}
			return e == nil
		}, "Core created. HTTPS not verified. Inspect DNS, ACME, listeners and status access before adoption")
		if err != nil {
			return err
		}
	}
	if c.agent() {
		current, e := serverVersion(ctx, cfg.Server, c.ServerAddress)
		if e != nil || current != v {
			return errors.New("server version changed")
		}
		if err = startAgent(ctx, v, agent, c); err != nil {
			return err
		}
	}
	return state.WriteNew(root+"/status-url", []byte("https://"+cfg.Server+"/api/status\n"))
}
