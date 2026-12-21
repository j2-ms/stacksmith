// Package base installs a new management plane, an agent, or the independent
// Traefik filter. Existing installations belong to the adoption workflow.
package base

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"github.com/MichaelSchmidle/stacksmith-core/internal/plan"
	"github.com/MichaelSchmidle/stacksmith-core/internal/state"
	"go.yaml.in/yaml/v3"
)

//go:embed assets/*
var assets embed.FS

const root = "/etc/stacksmith"
const core = root + "/core"
const binary = "/usr/local/bin/stacksmith"

type Config struct {
	Server   string   `yaml:"server"`
	AdminIPs []string `yaml:"adminIPs"`
	AgentIPs []string `yaml:"agentIPs"`
	Email    string   `yaml:"email"`
	Forward  bool     `yaml:"forwardAgent"`
}
type Change struct {
	Impact                                         plan.Impact
	Target, Address, Version, Settings, Credential string
	ServerConfig                                   Config
}

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
var email = regexp.MustCompile(`^[a-zA-Z0-9+_.-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,63}$`)
var token = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func parse(b []byte, mode string) (Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if dec.Decode(&cfg) != nil || dec.Decode(&struct{}{}) != io.EOF || !hostname.MatchString(cfg.Server) || strings.HasSuffix(cfg.Server, ".example.com") {
		return cfg, errors.New("provide a single valid bootstrap YAML document with the management FQDN")
	}
	if mode == "join" {
		return cfg, nil
	}
	if !email.MatchString(cfg.Email) || len(cfg.AdminIPs) == 0 || cfg.Forward {
		return cfg, errors.New("server needs ACME email and at least one admin IP")
	}
	for _, ip := range slices.Concat(cfg.AdminIPs, cfg.AgentIPs) {
		a, e := netip.ParseAddr(ip)
		if e != nil || !netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
			return cfg, errors.New("use individual Tailscale IPv4 addresses for admins and agents")
		}
	}
	return cfg, nil
}
func run(ctx context.Context, exe string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	c.Dir = "/"
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_CONFIG=/etc/stacksmith/docker"}
	data, e := c.Output()
	if e != nil {
		return "", fmt.Errorf("%s %s failed; inspect local service state before retrying", exe, args[0])
	}
	return strings.TrimSpace(string(data)), nil
}
func serverVersion(ctx context.Context, host string) (string, error) {
	client := http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || !version.MatchString(out.Version) {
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
	if !token.MatchString(t) || strings.Contains(strings.ToLower(t), "change-me") {
		return "", errors.New("expected a private high-entropy token file, 32–256 characters")
	}
	return t, nil
}
func Plan(ctx context.Context, s discovery.Snapshot, target, path string) (Change, error) {
	c := Change{Target: target, Impact: plan.Impact{Preserves: []string{"Existing applications, volumes and timers"}, Restarts: []string{}, Downtime: "None expected for new resources", Recovery: "No automatic teardown. Inspect partial resources before retrying.", Verification: []string{}}}
	if !s.Docker {
		return c, errors.New("Docker inventory required")
	}
	if target != "join" {
		if target != "server" && target != "combined" && target != "filter" {
			return c, errors.New("choose server, combined or filter")
		}
		exe, err := os.Executable()
		if err != nil || exe != binary {
			return c, errors.New("install the verified executable at /usr/local/bin/stacksmith first")
		}
		c.Impact.Changes = []string{"Install systemd socket and Docker discovery filter"}
		c.Impact.Verification = []string{"Confirm systemd discovery socket is active"}
		if target == "filter" {
			return c, nil
		}
	}
	for _, x := range s.Containers {
		if x.Kind == "portainer" || x.Kind == "agent" || x.Kind == "traefik" && target != "join" || x.Project == "stacksmith" {
			return c, errors.New("existing infrastructure detected; use adopt")
		}
	}
	if s.Maintenance.Installed {
		return c, errors.New("existing maintenance detected; use adopt")
	}
	if !s.Tailscale.Connected {
		return c, errors.New("connect Tailscale first")
	}
	for _, ip := range s.Tailscale.IPs {
		a, e := netip.ParseAddr(ip)
		if e == nil && netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
			c.Address = ip
			break
		}
	}
	if c.Address == "" {
		return c, errors.New("no Tailscale IPv4 address detected")
	}
	if path == "" {
		path = root + "/bootstrap.yml"
	}
	b, e := state.Read(path)
	if e != nil {
		return c, e
	}
	cfg, e := parse(b, target)
	if e != nil {
		return c, e
	}
	c.ServerConfig = cfg
	c.Settings = plan.Digest(b)
	secret, e := credential(target)
	if e != nil {
		return c, e
	}
	c.Credential = plan.Digest(secret)
	if _, e := os.Lstat(root + "/status-url"); !errors.Is(e, os.ErrNotExist) {
		return c, errors.New("existing status-url found; use adopt")
	}
	if target == "join" {
		v, e := run(ctx, "docker", "version", "--format", "{{.Server.Version}}")
		if e != nil {
			return c, e
		}
		a, _, _ := strings.Cut(v, ".")
		major, _ := strconv.Atoi(a)
		if major < 28 {
			return c, errors.New("require Engine 28+ for loopback port isolation")
		}
		c.Version, e = serverVersion(ctx, cfg.Server)
		if e != nil {
			return c, e
		}
		c.Impact.Changes = []string{"Grant " + cfg.Server + " Docker administration via portainer/agent:" + c.Version + " on 127.0.0.1:9001"}
		if !s.Tailscale.ServeKnown || slices.Contains(s.Tailscale.ServeTCP, 9001) || s.Tailscale.AgentFunnel {
			return c, errors.New("cannot establish an unused private Tailscale listener on 9001")
		}
		if cfg.Forward {
			c.Impact.Changes = append(c.Impact.Changes, "Forward Tailscale TCP 9001. Confirm tailnet policy restricts this to the management host before approval.")
		}
		c.Impact.Verification = []string{"Check standalone agent listener and state", "Confirm registration and access controls independently in Portainer"}
	} else {
		if _, err := os.Lstat(core); !errors.Is(err, os.ErrNotExist) {
			return c, errors.New("core directory already present; review before adoption")
		}
		for _, pair := range [][2]string{{"volume", "stacksmith_portainer-data"}, {"volume", "stacksmith_traefik-certificates"}, {"network", "stacksmith_management"}} {
			result, e := run(ctx, "docker", pair[0], "ls", "--format", "{{.Name}}")
			if e != nil {
				return c, e
			}
			if slices.Contains(strings.Fields(result), pair[1]) {
				return c, errors.New("refusing to reuse existing " + pair[1])
			}
		}
		c.Impact.Changes = append(c.Impact.Changes, "Create private management bridge, generate server and agent credentials", "Deploy Portainer and Traefik on "+c.Address+" and loopback", "Allow administration only from "+strings.Join(cfg.AdminIPs, ", "))
		c.Impact.Verification = append(c.Impact.Verification, "Verify Portainer via trusted HTTPS on "+cfg.Server)
	}
	return c, nil
}

func installFilter(ctx context.Context) error {
	for _, name := range []string{"stacksmith-filter.service", "stacksmith-filter.socket"} {
		b, e := assets.ReadFile("assets/" + name)
		if e != nil {
			return e
		}
		if e = state.Exact("/etc/systemd/system/"+name, b); e != nil {
			return e
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "stacksmith-filter.socket"}, {"is-active", "--quiet", "stacksmith-filter.socket"}} {
		if _, e := run(ctx, "systemctl", args...); e != nil {
			return e
		}
	}
	return nil
}
func fresh() string { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func Apply(ctx context.Context, c Change) error {
	if c.Target != "join" {
		if err := installFilter(ctx); err != nil {
			return err
		}
	}
	if c.Target == "filter" {
		return nil
	}
	cfg := c.ServerConfig
	secret, err := credential(c.Target)
	if err != nil || plan.Digest(secret) != c.Credential {
		return errors.New("credential changed")
	}
	if c.Target == "join" {
		if v, e := serverVersion(ctx, cfg.Server); e != nil || v != c.Version {
			return errors.New("server version changed")
		}
		// Read the coordinated secret from stdin. Keep it out of argv and logs.
		args := []string{"run", "--detach", "--name", "portainer_agent", "--restart", "always", "--label", "io.stacksmith.managed=true", "--publish", "127.0.0.1:9001:9001", "--env-file", "/dev/stdin", "--mount", "type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock", "--mount", "type=bind,src=/var/lib/docker/volumes,dst=/var/lib/docker/volumes", "portainer/agent:" + c.Version}
		cmd := exec.CommandContext(ctx, "/usr/bin/docker", args...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_CONFIG=/etc/stacksmith/docker"}
		cmd.Stdin = strings.NewReader("AGENT_SECRET=" + secret + "\n")
		if cmd.Run() != nil {
			return errors.New("agent creation failed; inspect the standalone container")
		}
		status, e := run(ctx, "docker", "inspect", "--format", "{{.State.Running}}", "portainer_agent")
		if e != nil || status != "true" {
			return errors.New("agent startup failed")
		}
		if cfg.Forward {
			if _, e = run(ctx, "tailscale", "serve", "--bg", "--tcp=9001", "tcp://127.0.0.1:9001"); e != nil {
				return e
			}
		}
	} else {
		if err := state.PrivateDir(core); err != nil {
			return err
		}
		for _, name := range []string{"dynamic", "certs"} {
			if err := state.PrivateDir(core + "/" + name); err != nil {
				return err
			}
		}
		for _, name := range []string{"docker-compose.yml", "traefik.yml"} {
			b, e := assets.ReadFile("assets/" + name)
			if e != nil {
				return e
			}
			if e = state.WriteNew(core+"/"+name, b); e != nil {
				return e
			}
		}
		if err = state.WriteNew(core+"/admin-password", []byte(fresh())); err != nil {
			return err
		}
		env := strings.Join([]string{"PORTAINER_HOSTNAME=" + cfg.Server, "PORTAINER_ADMIN_RANGES=" + strings.Join(cfg.AdminIPs, ","), "PORTAINER_STATUS_RANGES=" + strings.Join(append([]string{c.Address}, cfg.AgentIPs...), ","), "TRAEFIK_TAILSCALE_IP=" + c.Address, "TRAEFIK_SECONDARY_IP=127.0.0.2", "ACME_EMAIL=" + cfg.Email, "CLOUDFLARE_DNS_API_TOKEN=" + secret, "AGENT_SECRET=" + fresh(), "TRAEFIK_DYNAMIC_CONFIG_DIR=" + core + "/dynamic", "TRAEFIK_CERTS_DIR=" + core + "/certs", ""}, "\n")
		if err = state.WriteNew(core+"/.env", []byte(env)); err != nil {
			return err
		}
		for _, args := range [][]string{{"config", "--quiet"}, {"up", "-d", "--wait"}} {
			pre := []string{"compose", "--project-directory", core, "--env-file", core + "/.env", "-p", "stacksmith", "-f", core + "/docker-compose.yml", "-f", core + "/traefik.yml"}
			if _, e := run(ctx, "docker", append(pre, args...)...); e != nil {
				return e
			}
		}
		for n := 0; n < 30; n++ {
			_, err = serverVersion(ctx, cfg.Server)
			if err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
		if err != nil {
			return errors.New("core created; HTTPS not verified. Inspect DNS, ACME, admin and maintenance IPs before adoption")
		}
	}
	return state.WriteNew(root+"/status-url", []byte("https://"+cfg.Server+"/api/status\n"))
}
