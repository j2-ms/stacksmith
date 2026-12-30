package base

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type routeListener struct{ name, address string }

func (l routeListener) String() string {
	if l.address == "" {
		return "endpoint unknown"
	}
	return l.name + " " + l.address
}

func (l routeListener) flag() string {
	return "--entrypoints." + l.name + ".address=" + l.address
}

// Only report evidence that belongs to one bind error. A listener mentioned
// elsewhere in a provider log need not be the one which failed to start.
func bindFailure(logs string, known []routeListener) (routeListener, string) {
	unknown := "no recognized listener error"
	for _, line := range strings.Split(strings.ToLower(logs), "\n") {
		for _, reason := range []string{"address already in use", "permission denied", "cannot assign requested address"} {
			if !strings.Contains(line, reason) {
				continue
			}
			unknown = reason
			before, _, found := strings.Cut(line, ": bind: "+reason)
			if !found {
				continue
			}
			for _, l := range known {
				if strings.HasSuffix(before, "listen tcp "+l.address) || strings.HasSuffix(before, "listen tcp4 "+l.address) {
					return l, reason
				}
			}
		}
	}
	return routeListener{}, unknown
}

type routeState struct {
	Running  bool
	ExitCode int
}

func containerState(t *testing.T, container string) (s routeState) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .State}}", container).Output()
	if err != nil || json.Unmarshal(data, &s) != nil {
		t.Fatal("could not check test container state")
	}
	return s
}

func startupFailure(t *testing.T, container, mode string, known []routeListener, exit int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	logs, _ := exec.CommandContext(ctx, "docker", "logs", "--tail", "80", container).CombinedOutput()
	l, reason := bindFailure(string(logs), known)
	return fmt.Sprintf("%s: Traefik startup failed: %s: %s (exit %d)", mode, l, reason, exit)
}

func requireRouter(t *testing.T, container, mode string, known []routeListener) {
	t.Helper()
	if state := containerState(t, container); !state.Running {
		t.Fatal(startupFailure(t, container, mode, known, state.ExitCode))
	}
}

func TestBindFailure(t *testing.T) {
	l := routeListener{"web-tailscale", "127.0.0.5:80"}
	for _, tc := range []struct {
		log, reason string
		want        routeListener
	}{
		{"private: listen tcp 127.0.0.5:80: bind: address already in use", "address already in use", l},
		{"listen tcp4 127.0.0.5:80: bind: permission denied (private)", "permission denied", l},
		{"private 127.0.0.5:80\nlisten tcp 127.0.0.5:8080: bind: address already in use", "address already in use", routeListener{}},
		{"private: address already in use", "address already in use", routeListener{}},
		{"private web-tailscale 127.0.0.5:80: provider error", "no recognized listener error", routeListener{}},
	} {
		got, reason := bindFailure(tc.log, []routeListener{l})
		if got != tc.want || reason != tc.reason || (got.name == "" && got.String() != "endpoint unknown") {
			t.Errorf("unexpected listener diagnosis: %s (%s)", got, reason)
		}
	}
}

// The namespace holder has no capabilities, published ports or mounts. An
// occupied low port may also return EACCES. Check that it is free first, and
// check the restriction again after Traefik joins this network namespace.
const permissionProbe = `
import errno, os, socket, sys
status = dict(line.split(":", 1) for line in open("/proc/self/status"))
if os.geteuid() == 0 or any(int(status[k], 16) for k in ("CapEff", "CapPrm", "CapBnd")):
    sys.exit("unexpected credentials")
if int(open("/proc/sys/net/ipv4/ip_unprivileged_port_start").read()) != 1024:
    sys.exit("unexpected port policy")
for table in ("/proc/net/tcp", "/proc/net/tcp6"):
    if table == "/proc/net/tcp" or os.path.exists(table):
        for row in open(table).readlines()[1:]:
            if int(row.split()[1].split(":")[1], 16) == 81:
                print("address already in use")
                sys.exit(1)
with socket.socket() as sock:
    try:
        sock.bind(("127.0.0.5", 81))
    except OSError as error:
        if error.errno == errno.EACCES:
            print("permission denied")
            sys.exit(0)
        if error.errno == errno.EADDRINUSE:
            print("address already in use")
        sys.exit(1)
    sys.exit("low ports are not protected")
`

const connectionProbe = `
import socket, sys, time
deadline = time.monotonic() + 10
while True:
    try:
        with socket.create_connection((sys.argv[1], int(sys.argv[2])), timeout=0.5):
            print("connected")
            sys.exit(0)
    except OSError as error:
        if time.monotonic() >= deadline:
            print("connection refused" if isinstance(error, ConnectionRefusedError) else "connection failed")
            sys.exit(1)
        time.sleep(0.1)
`

func testPrivilegedPorts(t *testing.T, image, mode string, listeners []routeListener) {
	t.Helper()
	const python = "python:3.13-slim@sha256:8ecf205d1da0963036b80808e1d91b2a92c6eb305ecf9e663b5b4934e33d0f1f"
	holder := startContainer(t, "--network", "none", "--sysctl", "net.ipv4.ip_unprivileged_port_start=1024",
		"--user", "65534:65534", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		python, "python3", "-ISB", "-c", "import time; time.sleep(120)")
	var router string
	probe := func(l routeListener, script, want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		addr := netip.MustParseAddrPort(l.address)
		out, err := exec.CommandContext(ctx, "docker", "exec", holder, "python3", "-ISB", "-c",
			script, addr.Addr().String(), fmt.Sprint(addr.Port())).Output()
		if router != "" {
			requireRouter(t, router, mode, listeners)
		}
		if err != nil || strings.TrimSpace(string(out)) != want {
			reason := "expected " + want
			switch strings.TrimSpace(string(out)) {
			case "address already in use", "connection refused", "connection failed":
				reason = strings.TrimSpace(string(out))
			}
			t.Fatalf("%s: port check failed: %s: %s (%v)", mode, l, reason, err)
		}
	}
	control := routeListener{"permission control", "127.0.0.5:81"}
	probe(control, permissionProbe, "permission denied")
	// Use the Compose image's own user and default capabilities unchanged.
	args := []string{"--network", "container:" + holder, image, "--global.checknewversion=false", "--log.format=json"}
	var low []routeListener
	for _, l := range listeners {
		switch netip.MustParseAddrPort(l.address).Port() {
		case 80, 443:
			low = append(low, l)
			args = append(args, l.flag())
		}
	}
	if len(low) != 4 {
		t.Fatal("expected four privileged listeners")
	}
	router = startContainer(t, args...)
	probe(control, permissionProbe, "permission denied")
	t.Logf("%s: nonroot probe without capabilities: %s: permission denied before and after Traefik startup", mode, control)
	for _, l := range low {
		probe(l, connectionProbe, "connected")
		t.Logf("%s: TCP connection succeeded: %s", mode, l)
	}
	// A second process really tries to bind one of the occupied sockets.
	target := low[0]
	collision := startContainer(t, "--network", "container:"+holder, image, "--global.checknewversion=false", "--log.format=json", target.flag())
	deadline := time.Now().Add(10 * time.Second)
	for {
		state := containerState(t, collision)
		if !state.Running {
			got := startupFailure(t, collision, mode, low, state.ExitCode)
			want := mode + ": Traefik startup failed: " + target.String() + ": address already in use (exit 1)"
			if got != want {
				t.Fatalf("wrong collision diagnostic: %s, want %s", got, want)
			}
			t.Log("expected collision:", got)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: expected a collision on %s, second Traefik still running", mode, target)
		}
		time.Sleep(100 * time.Millisecond)
	}
	requireRouter(t, router, mode, low)
}
