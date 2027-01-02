package base

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

// Readiness describes only local prerequisites for a new installation.
// Neither a successful check nor a plan reserves resources on the host.
type Readiness struct {
	SchemaVersion int              `json:"schemaVersion"`
	Host          string           `json:"host"`
	Address       string           `json:"address,omitempty"`
	Checks        []ReadinessCheck `json:"checks"`
}

type ReadinessCheck struct {
	ID       string `json:"id"`
	Resource string `json:"resource"`
	Status   string `json:"status"` // clear, blocked, unchecked
	Message  string `json:"message,omitempty"`
}

func (r *Readiness) add(id, resource, status, message string) {
	r.Checks = append(r.Checks, ReadinessCheck{id, resource, status, message})
}

// ReadinessError retains each check for the terminal while keeping the
// original failure description and classification for other callers.
type ReadinessError struct {
	Report Readiness
	cause  progress.Failure
}

func (e *ReadinessError) Error() string { return e.cause.Error() }
func (e *ReadinessError) Unwrap() error { return e.cause }

// Err returns only fixed descriptions and validated addresses. Apply can
// safely include these in diagnostics without exposing subprocess output.
func (r Readiness) Err() error {
	if len(r.Checks) == 0 {
		return errors.New("local readiness unchecked")
	}
	var issues []string
	for _, check := range r.Checks {
		if check.Status != "clear" {
			issues = append(issues, check.Resource+" "+check.Status+". "+strings.TrimSuffix(check.Message, "."))
		}
	}
	if len(issues) != 0 {
		return &ReadinessError{Report: r, cause: progress.Failure(strings.Join(issues, ". ") + ".")}
	}
	return nil
}

// CheckServer does not read bootstrap settings or credentials, take the host
// lock, create private state or stage a plan.
func CheckServer(ctx context.Context) (Readiness, error) {
	defer progress.Wait(ctx, "Checking this host for Portainer and Traefik")()
	return checkRoleReadiness(ctx, Change{Target: "server"})
}

func checkRoleReadiness(ctx context.Context, c Change) (Readiness, error) {
	if runtime.GOOS != "linux" {
		return Readiness{}, errors.New("Check Server readiness locally on the Linux host.")
	}
	s, err := discovery.Collect(ctx)
	if err != nil {
		return Readiness{}, err
	}
	r := checkHost(ctx, s, c)
	return r, ctx.Err()
}

func checkHost(ctx context.Context, s discovery.Snapshot, c Change) Readiness {
	progress.Report(ctx, "Checking reserved Docker resources and local ports on "+s.Host)
	r := Readiness{SchemaVersion: 1, Host: s.Host}
	if err := s.MaintenanceBlocker(); err != nil {
		status := "blocked"
		if errors.Is(err, discovery.ErrMaintenanceUnchecked) {
			status = "unchecked"
		}
		r.add("maintenance", "Maintenance", status, err.Error())
	} else {
		r.add("maintenance", "Maintenance", "clear", "")
	}
	if !s.Docker {
		r.add("docker.inventory", "Docker containers and published ports", "unchecked", "Check local Docker inventory access")
	} else {
		r.add("docker.inventory", "Docker container inventory", "clear", "")
	}
	if containerCollision(s, c.routing()) {
		r.add("docker.containers", "Management containers", "blocked", "Preserve the existing deployment and review its ownership")
	}
	r.path("status", root+"/status-url")
	r.path("core", core)
	r.tailscale(s.Tailscale)
	c.Address = r.Address
	r.resources(ctx, &s, c)
	if c.agent() && r.Err() == nil {
		if !vacantAgentTCP(s.Tailscale) {
			r.add("agent.serve", "Agent TCP 9001", "blocked", "Check for an existing Tailscale Serve or Funnel listener")
		} else if err := checkAgent(ctx); err != nil {
			r.add("agent.docker", "Agent requirements", "unchecked", err.Error())
		}
	}
	return r
}

func (r *Readiness) tailscale(t discovery.Tailscale) {
	for _, ip := range t.IPs {
		if a, err := netip.ParseAddr(ip); err == nil && tailnet.Contains(a) {
			r.Address = ip
			break
		}
	}
	switch {
	case !t.Known:
		r.add("tailscale", "Tailscale", "unchecked", "Check local Tailscale status and access")
	case !t.Connected || r.Address == "":
		r.add("tailscale", "Tailscale", "blocked", "Connect this host and confirm its Tailscale IPv4 address")
	default:
		r.add("tailscale", "Tailscale IPv4 "+r.Address, "clear", "")
	}
	if !t.ServeKnown {
		r.add("tailscale.serve", "Tailscale Serve", "unchecked", "Confirm Serve status on this host")
	} else {
		r.add("tailscale.serve", "Tailscale Serve inventory", "clear", "")
	}
}

func (r *Readiness) path(id, path string) bool {
	_, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.add(id, path, "clear", "")
		return true
	case err != nil:
		r.add(id, path, "unchecked", "Check access to the reserved path")
	default:
		r.add(id, path, "blocked", "Preserve the existing path and inspect its contents privately")
	}
	return false
}

// resources is shared by the optional check, planning, and the last checks
// before filter installation and provisioning. Apply has just rebuilt the
// plan with fresh Docker and Serve inventories under the host lock.
func (r *Readiness) resources(ctx context.Context, s *discovery.Snapshot, c Change) {
	safe := r.path("docker.config", root+"/docker")
	if err := state.CheckPath(root, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.add("config", root, "unchecked", "Check root ownership, permissions and symlinks before using Docker")
		safe = false
	}
	if c.routing() {
		if safe {
			r.dockerResources(ctx, c.Target != "join", run)
		} else {
			r.add("docker.resources", "Compose, labels and reserved Docker names", "unchecked", "Review the reserved Docker configuration path first")
		}
		for _, port := range []int{80, 443} {
			r.endpoint(s, "tailscale", c.Address, port, probeTCP)
			r.endpoint(s, "secondary", "127.0.0.2", port, probeTCP)
		}
		r.endpoint(s, "health", "127.0.0.2", 8082, probeTCP)
		if c.ServerConfig.AdminAccess == Loopback {
			r.loopback(s)
		}
	}
	if c.agent() {
		r.endpoint(s, "agent", "127.0.0.1", 9001, probeTCP)
	}
}

func checkRouting(ctx context.Context, c Change) error {
	var r Readiness
	r.resources(ctx, nil, c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return r.Err()
}

// CheckLoopback verifies the optional management endpoint only after the
// operator selects that policy. An unrelated listener does not block defaults.
func CheckLoopback(ctx context.Context) error {
	s, err := discovery.Collect(ctx)
	if err != nil {
		return err
	}
	if !s.Docker {
		return errors.New("Check access to Docker on this host before checking the management port.")
	}
	var r Readiness
	r.loopback(&s)
	return r.Err()
}

func (r *Readiness) loopback(s *discovery.Snapshot) {
	r.endpoint(s, "management", adminEndpoint.Addr().String(), int(adminEndpoint.Port()), probeTCP)
}

// Docker can publish ports without a host listener. Serve can intercept
// tailnet traffic. Neither is a substitute for testing the actual host bind.
func (r *Readiness) endpoint(s *discovery.Snapshot, name, address string, port int, bind func(netip.Addr, int) error) {
	id := fmt.Sprintf("%s.%d", name, port)
	resource := fmt.Sprintf("TCP %s:%d", address, port)
	if address == "" {
		resource = fmt.Sprintf("Tailscale TCP %d", port)
	}
	if s != nil {
		if dockerBinding(s.Containers, address, port) {
			r.add("docker."+id, "Docker "+resource, "blocked", "Preserve the published port and review the container owner")
		}
		if name == "tailscale" && slices.Contains(s.Tailscale.ServeTCP, port) {
			r.add("serve."+id, "Serve "+resource, "blocked", "Preserve the existing Tailscale Serve listener")
		}
	}
	resource = "Host " + resource
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		r.add("host."+id, resource, "unchecked", "Confirm the intended IPv4 address first")
		return
	}
	switch err := bind(ip, port); {
	case err == nil:
		r.add("host."+id, resource, "clear", "")
	case errors.Is(err, syscall.EADDRINUSE):
		r.add("host."+id, resource, "blocked", "Address in use. Identify the owner before changing any listener")
	default:
		r.add("host."+id, resource, "unchecked", "Check local address assignment and permission to bind")
	}
}

func dockerBinding(containers []discovery.Container, address string, port int) bool {
	for _, v := range containers {
		for _, p := range v.Ports {
			if p.Protocol == "tcp" && p.HostPort == port &&
				(p.HostIP == "" || p.HostIP == "::" || p.HostIP == "0.0.0.0" || p.HostIP == address) {
				return true
			}
		}
	}
	return false
}
