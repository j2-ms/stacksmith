package base

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func waitFor(ctx context.Context, attempts int, ok func() bool, message progress.Failure) error {
	for i := 0; i < attempts; i++ {
		if e := ctx.Err(); e != nil {
			return e
		}
		if ok() {
			return nil
		}
		if i+1 == attempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return message
}

func healthyRouter(ctx context.Context, address string) bool {
	conn, e := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort(address, "443"))
	if e != nil {
		return false
	}
	conn.Close()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 3 * time.Second, CheckRedirect: noRedirect}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.2:8082/ping", nil)
	if e != nil {
		return false
	}
	resp, e := client.Do(req)
	if e != nil {
		return false
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 16))
	return e == nil && resp.StatusCode == 200 && strings.TrimSpace(string(b)) == "OK"
}

func healthyAgent(ctx context.Context, expected string) bool {
	// The standalone Agent generates its own certificate. The only target
	// permitted for this non-authenticating health probe is fixed loopback.
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}}
	client := &http.Client{Timeout: 3 * time.Second, Transport: tr, CheckRedirect: noRedirect}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1:9001/ping", nil)
	if e != nil {
		return false
	}
	resp, e := client.Do(req)
	if e != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent && resp.Header.Get("Portainer-Agent") == expected
}

func agentArgs(version string, combined bool) []string {
	args := []string{"run", "--detach", "--name", "portainer_agent", "--restart", "always", "--label", "io.stacksmith.managed=true", "--publish", "127.0.0.1:9001:9001", "--env-file", "/dev/stdin", "--mount", "type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock", "--mount", "type=bind,src=/var/lib/docker/volumes,dst=/var/lib/docker/volumes"}
	if combined {
		args = append(args, "--network", "stacksmith_management")
	} else {
		args = append(args, "--network", "stacksmith_agent")
	}
	return append(args, "portainer/agent:"+version)
}

func startAgent(ctx context.Context, expected, secret string, c Change) error {
	if !version.MatchString(expected) || !validToken(secret) {
		return errors.New("invalid Agent version or secret")
	}
	combined := c.Target == "combined"
	if !combined {
		if _, err := run(ctx, "docker", "network", "create", "--driver", "bridge", "--label", "io.stacksmith.managed=true", "stacksmith_agent"); err != nil {
			return err
		}
	}
	cmd := command(ctx, "docker", agentArgs(expected, combined)...)
	cmd.Stdin = strings.NewReader("AGENT_SECRET=" + secret + "\n")
	if cmd.Run() != nil {
		return progress.Failure("Agent creation failed. Inspect the standalone container")
	}
	if e := waitFor(ctx, 15, func() bool { return healthyAgent(ctx, expected) }, "Agent failed local version and health verification"); e != nil {
		return e
	}
	s, e := discovery.Collect(ctx)
	if e != nil || !s.Docker || !checkAgentState(s, combined) || !vacantAgentTCP(s.Tailscale) {
		return progress.Failure("Agent metadata or listener changed. Check Docker and Serve before registration")
	}
	if c.ServerConfig.Forward {
		if combined {
			return errors.New("refusing remote forwarding for a local Agent")
		}
		if _, e = run(ctx, "tailscale", "serve", "--bg", "--tcp=9001", "tcp://127.0.0.1:9001"); e != nil {
			return e
		}
		s, e = discovery.Collect(ctx)
		if e != nil || !s.Tailscale.ServeKnown || !s.Tailscale.AgentForward || s.Tailscale.AgentFunnel {
			return progress.Failure("Could not verify private Tailscale forwarding. Inspect access immediately")
		}
	}
	return nil
}
