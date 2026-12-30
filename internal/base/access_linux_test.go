package base

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

// The test driver cannot reliably check privileged ports on a shared runner.
// Move only HTTP and HTTPS to unprivileged ports on the same loopback aliases.
func routeTestEndpoint(address string) netip.AddrPort {
	ep := netip.MustParseAddrPort(address)
	switch ep.Port() {
	case 80:
		return netip.AddrPortFrom(ep.Addr(), 18080)
	case 443:
		return netip.AddrPortFrom(ep.Addr(), 18443)
	}
	return ep
}

func TestManagementRoutePorts(t *testing.T) {
	// A client and server sharing the same wrong port could still connect.
	for address, want := range map[string]string{
		"127.0.0.2:80":   "127.0.0.2:18080",
		"127.0.0.5:443":  "127.0.0.5:18443",
		"127.0.0.2:8082": "127.0.0.2:8082",
		"127.0.0.1:9443": "127.0.0.1:9443",
		"127.0.0.5:9443": "127.0.0.5:9443",
	} {
		if got := routeTestEndpoint(address).String(); got != want {
			t.Errorf("test endpoint for %s is %s, want %s", address, got, want)
		}
	}
}

func routeTestArgs(t *testing.T, command []string, mode string) ([]string, []routeListener) {
	t.Helper()
	// Check the real Compose result before substituting any test ports.
	want := map[string]string{
		"web-tailscale":       "127.0.0.5:80",
		"websecure-tailscale": "127.0.0.5:443",
		"web-secondary":       "127.0.0.2:80",
		"websecure-secondary": "127.0.0.2:443",
		"health":              "127.0.0.2:8082",
	}
	if mode == Loopback {
		want["portainer-local"] = AdminListener
	}
	var args []string
	var listeners []routeListener
	for _, flag := range command {
		entry, ok := strings.CutPrefix(flag, "--entrypoints.")
		if !ok && !strings.HasPrefix(flag, "--providers.docker") {
			continue
		}
		if name, address, found := strings.Cut(entry, ".address="); ok && found {
			if expected, known := want[name]; !known {
				t.Fatal("unexpected or duplicate Traefik listener in access test")
			} else if address != expected {
				t.Fatalf("expected Traefik listener %s on %s", name, expected)
			}
			delete(want, name)
			ep := routeTestEndpoint(address)
			listeners = append(listeners, routeListener{name, address})
			flag = "--entrypoints." + name + ".address=" + ep.String()
		}
		args = append(args, flag)
	}
	if len(want) != 0 {
		t.Fatalf("missing Traefik listeners in access test: %v", want)
	}
	return args, listeners
}

type routeService struct {
	Image      string
	Command    []string
	Labels     map[string]string
	User       string
	Privileged bool
	CapAdd     []string `json:"cap_add"`
	CapDrop    []string `json:"cap_drop"`
}

func renderRouteServices(t *testing.T, dir string, cfg Config, peers []discovery.Device) map[string]routeService {
	t.Helper()
	if err := cfg.CheckAccess(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.matchDevices(peers); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "docker", "compose", "-p", "access-test", "-f", "docker-compose.yml",
		"-f", "traefik.yml", "config", "--format", "json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "AGENT_SECRET=test-only", "ACME_EMAIL=ops@mydomain.test",
		"CLOUDFLARE_DNS_API_TOKEN=test-only", "TRAEFIK_TAILSCALE_IP=127.0.0.5", "TRAEFIK_SECONDARY_IP=127.0.0.2",
		"TRAEFIK_DYNAMIC_CONFIG_DIR="+dir, "TRAEFIK_CERTS_DIR="+dir)
	for _, v := range cfg.managementEnv("100.64.0.5") {
		cmd.Env = append(cmd.Env, strings.ReplaceAll(v, "100.64.0.", "127.0.0."))
	}
	var spec struct{ Services map[string]routeService }
	data, err := cmd.Output()
	if err != nil || json.Unmarshal(data, &spec) != nil {
		t.Fatal("could not render access fixture", err)
	}
	return spec.Services
}

func (service routeService) labels(network string) []string {
	var args []string
	for key, value := range service.Labels {
		switch {
		case key == "traefik.docker.network":
			value = network
		case strings.HasSuffix(key, ".tls.certresolver"):
			key, value = strings.TrimSuffix(key, ".certresolver"), "true"
		}
		args = append(args, "--label", key+"="+value)
	}
	return args
}

// Run only inside tests/live-filter.sh. Use actual Compose expansion, the
// filtered Docker provider and Portainer without any Docker access. Replace
// tailnet addresses with loopback aliases and ACME with a disposable CA.
func TestManagementRoutes(t *testing.T) {
	network := os.Getenv("STACKSMITH_ACCESS_NETWORK")
	if network == "" {
		t.Skip("run via tests/live-filter.sh")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" ||
		network != "ss-filter-"+os.Getenv("GITHUB_RUN_ID")+"-"+os.Getenv("GITHUB_RUN_ATTEMPT") ||
		os.Getenv("DOCKER_HOST") != "unix:///var/run/docker.sock" {
		t.Fatal("requires a disposable GitHub-hosted filter test")
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
		"-subj", "/CN=admin.mydomain.test", "-addext", "subjectAltName=DNS:admin.mydomain.test,DNS:app.mydomain.test",
		"-keyout", "key.pem", "-out", "cert.pem")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	roots := routeRoots(t, dir+"/cert.pem")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("tls.yml", "tls:\n  certificates:\n    - certFile: /tls/cert.pem\n      keyFile: /tls/key.pem\n")
	compose, err := serverCompose(true)
	if err != nil {
		t.Fatal(err)
	}
	write("docker-compose.yml", string(compose))
	startContainer(t, "--network", network, "--label", "traefik.enable=true",
		"--label", "traefik.http.routers.app.rule=Host(`app.mydomain.test`)",
		"--label", "traefik.http.routers.app.tls=true", "--label", "traefik.http.services.app.loadbalancer.server.port=80", "nginx:alpine")
	peers := []discovery.Device{
		{Name: "desk", ID: "test-desk", Address: "100.64.0.2"},
		{Name: "tablet", ID: "test-tablet", Address: "100.64.0.6"},
		{Name: "kiosk", ID: "test-kiosk", Address: "100.64.0.4"},
	}
	for _, mode := range []string{"devices", Loopback} {
		t.Run(mode, func(t *testing.T) {
			// Use a separate password per Server. Only Portainer gets the file,
			// and the password never enters Docker arguments or the environment.
			password := fresh()
			ctx, err := WithFirstPassword(t.Context(), strings.Repeat("a", 64), []byte(password))
			if err != nil {
				t.Fatal("could not select the disposable first password")
			}
			passwordFile := filepath.Join(t.TempDir(), "admin-password")
			if os.WriteFile(passwordFile, bootstrapPassword(ctx), 0600) != nil {
				t.Fatal("could not prepare the disposable Portainer password file")
			}
			cfg := Config{Server: "admin.mydomain.test", AgentIPs: []string{"100.64.0.3"}}
			if mode == Loopback {
				cfg.AdminAccess = Loopback
			} else {
				cfg.Devices = peers[:2]
				for _, d := range cfg.Devices {
					cfg.AdminIPs = append(cfg.AdminIPs, d.Address)
				}
			}
			router, err := cfg.traefikCompose()
			if err != nil {
				t.Fatal(err)
			}
			write("traefik.yml", string(router))
			services := renderRouteServices(t, dir, cfg, peers)
			service := services["traefik"]
			if service.Image == "" || service.Privileged || service.User != "" || len(service.CapAdd)+len(service.CapDrop) > 0 {
				t.Fatal("recheck the access fixture against the Traefik image, user and capabilities")
			}
			flags, listeners := routeTestArgs(t, service.Command, mode)
			t.Run("privileged-ports", func(t *testing.T) {
				testPrivilegedPorts(t, service.Image, mode, listeners)
			})
			for i, l := range listeners {
				ep := routeTestEndpoint(l.address)
				listeners[i].address = ep.String()
				if err := probeTCP(ep.Addr(), int(ep.Port())); err != nil {
					t.Fatalf("%s: port check failed: %s: %v (before startup)", mode, listeners[i], err)
				}
			}
			forward := routeListener{"controlled forward", "127.0.0.5:9443"}
			if mode == Loopback {
				if err := probeTCP(netip.MustParseAddr("127.0.0.5"), 9443); err != nil {
					t.Fatalf("%s: port check failed: %s: %v (before startup)", mode, forward, err)
				}
			}
			var routerID, serverID string
			for _, name := range []string{"portainer", "traefik"} {
				service := services[name]
				args := service.labels(network)
				if name == "portainer" {
					args = append(args, "--network", network, "--mount", "type=volume,dst=/data",
						"--mount", "type=bind,src="+passwordFile+",dst=/run/secrets/bootstrap,readonly", service.Image)
					args = append(args, service.Command...)
				} else {
					args = append(args, "--network", "host", "--mount", "type=bind,src="+dir+",dst=/tls,readonly",
						"--mount", "type=bind,src=/run/stacksmith,dst=/run/stacksmith,readonly", service.Image,
						"--providers.file.filename=/tls/tls.yml", "--global.checknewversion=false")
					args = append(args, flags...)
				}
				id := startContainer(t, args...)
				if name == "traefik" {
					routerID = id
				} else {
					serverID = id
				}
			}
			probe := func(client, name, port, method, path string) (string, error) {
				host := name + ".mydomain.test"
				// Change only the connection destination. Keep the original
				// URL, HTTP Host, TLS name, certificate and source IP checks.
				target := routeTestEndpoint("127.0.0.5:" + port)
				b, err := exec.CommandContext(t.Context(), "curl", "-q", "--silent", "--noproxy", "*", "--max-time", "3",
					"--cacert", dir+"/cert.pem", "--interface", "127.0.0."+client,
					"--connect-to", host+":"+port+":"+target.String(), "-X", method, "-o", "/dev/null", "-w", "%{http_code}",
					"-H", "X-Forwarded-For: 127.0.0.2", "https://"+host+":"+port+path).Output()
				return string(b), err
			}
			check := func(want, client, name, port, method, path string) {
				t.Helper()
				if got, err := probe(client, name, port, method, path); got != want || (err != nil) != (want == "000") {
					requireRouter(t, routerID, mode, listeners)
					target := routeListener{"websecure-tailscale", routeTestEndpoint("127.0.0.5:443").String()}
					if port == "9443" {
						target = forward
					}
					t.Fatalf("%s: HTTPS check failed: %s: client %s %s %s:%s%s got %s (%v), want %s (Traefik running)",
						mode, target, client, method, name, port, path, got, err, want)
				}
			}
			deadline := time.Now().Add(45 * time.Second)
			for {
				status, err := probe("3", "admin", "443", "GET", "/api/status")
				if status == "200" && err == nil {
					break
				}
				requireRouter(t, routerID, mode, listeners)
				if time.Now().After(deadline) {
					app, appErr := probe("4", "app", "443", "GET", "/")
					t.Fatalf("%s: HTTPS check failed: websecure-tailscale %s: status HTTP %s (%v), app HTTP %s (%v) (Traefik running)",
						mode, routeTestEndpoint("127.0.0.5:443"), status, err, app, appErr)
				}
				time.Sleep(time.Second)
			}
			check("200", "4", "app", "443", "GET", "/")
			check("403", "4", "admin", "443", "GET", "/api/status")
			denied, management := "403", "443"
			var revoked *atomic.Bool
			if mode == Loopback {
				denied, management = "404", "9443"
				check("404", "2", "admin", "443", "GET", "/")
				check("000", "2", "admin", management, "GET", "/") // no forward
				revoked = controlledForward(t, mode)
				check("200", "2", "admin", management, "GET", "/")
			}
			if revoked != nil {
				checkFirstLogin(t, cfg, roots, password)
				check("000", "4", "admin", management, "GET", "/")
				check("000", "4", "admin", management, "GET", "/api/users")
				check("000", "3", "admin", management, "GET", "/api/system/status")
				check("000", "3", "admin", management, "POST", "/api/backup")
				revoked.Store(true)
				check("000", "2", "admin", management, "GET", "/")
				check("000", "2", "admin", management, "GET", "/api/users")
				check("200", "2", "app", "443", "GET", "/")
				check("200", "3", "admin", "443", "GET", "/api/status")
			}
			// The backup must work even while the external forward is revoked.
			checkBackupRoutes(t, cfg, roots, password)
			if revoked != nil {
				revoked.Store(false)
			}
			check("200", "2", "admin", management, "GET", "/")
			check("401", "2", "admin", management, "GET", "/api/users")
			for _, client := range []string{"3", "4"} {
				check(denied, client, "admin", "443", "GET", "/")
				check(denied, client, "admin", "443", "GET", "/api/users")
				check(denied, client, "admin", "443", "POST", "/api/status")
				check(denied, client, "admin", "443", "GET", "/api/system/status")
				check(denied, client, "admin", "443", "POST", "/api/backup")
			}
			if mode == Loopback {
				return
			}
			check("200", "6", "admin", "443", "GET", "/")
			check("401", "6", "admin", "443", "GET", "/api/users")
			check("200", "6", "admin", "443", "GET", "/api/status")

			desk := testRoute{cfg.authority(), "127.0.0.2", routeTestEndpoint("127.0.0.5:443"), roots}
			verifyPassword := rotateDisposablePassword(t, desk, password)
			verifyPassword()

			// Traefik enforces the IP snapshot on the installed Docker labels.
			// Revoke the tablet and keep the desk. Recreate only the disposable Server with
			// new labels and its original data and read-only bootstrap mount.
			statusPeer := testRoute{cfg.Server, "127.0.0.3", routeTestEndpoint("127.0.0.5:443"), roots}
			var before, after struct{ InstanceID string }
			statusPeer.readJSON(t, "/api/status", nil, &before)
			cfg.Devices, cfg.AdminIPs = cfg.Devices[:1], cfg.AdminIPs[:1]
			replacement := renderRouteServices(t, dir, cfg, peers)["portainer"]
			if err := exec.CommandContext(t.Context(), "docker", "stop", "--timeout", "10", serverID).Run(); err != nil {
				t.Fatal("could not stop the disposable Server before replacing its labels")
			}
			args := append(replacement.labels(network), "--network", network, "--volumes-from", serverID, replacement.Image)
			replacementID := startContainer(t, append(args, replacement.Command...)...)

			// Each probe starts a new curl process. Wait for the Docker provider
			// to observe both the removal and the new backend before asserting.
			deadline = time.Now().Add(30 * time.Second)
			for {
				tablet, err := probe("6", "admin", "443", "GET", "/")
				status, statusErr := probe("3", "admin", "443", "GET", "/api/status")
				if tablet == "403" && err == nil && status == "200" && statusErr == nil {
					break
				}
				requireRouter(t, routerID, mode, listeners)
				if !containerState(t, replacementID).Running {
					t.Fatal("the disposable Server stopped after replacing its access labels")
				}
				if time.Now().After(deadline) {
					t.Fatalf("after revocation, tablet got %s and status peer got %s", tablet, status)
				}
				time.Sleep(time.Second)
			}
			for _, path := range []string{"/", "/api/users", "/api/status", "/api/system/status"} {
				check("403", "6", "admin", "443", "GET", path)
			}
			check("200", "6", "app", "443", "GET", "/")
			check("403", "4", "admin", "443", "GET", "/")
			check("403", "3", "admin", "443", "GET", "/")
			check("200", "2", "admin", "443", "GET", "/")
			verifyPassword()
			statusPeer.readJSON(t, "/api/status", nil, &after)
			if before.InstanceID == "" || before != after {
				t.Fatal("device revocation changed the Portainer identity")
			}
		})
	}
}

// Use the authenticated Portainer account API only on the disposable desk
// route. Leave the bootstrap file untouched. Check both logins on fresh
// connections, first now and then after recreating the Server on the same data.
func rotateDisposablePassword(t *testing.T, desk testRoute, bootstrap string) func() {
	t.Helper()
	origin := desk.browserOrigin()
	if origin != "https://admin.mydomain.test" {
		t.Fatal("refusing a password change outside the disposable desk route")
	}
	login := func(password string) string {
		t.Helper()
		var session struct{ JWT string }
		desk.readJSON(t, "/api/auth", disposableLogin(t, password), &session)
		if session.JWT == "" {
			t.Fatal("the disposable login did not return a session")
		}
		return session.JWT
	}

	// Keep the session and both passwords out of subprocesses and diagnostics.
	// No proxy, redirects, saved cookies or connection reuse.
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(desk.source)}, Timeout: 3 * time.Second}
	client := http.Client{
		Timeout: 10 * time.Second, CheckRedirect: noRedirect,
		Transport: &http.Transport{
			DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: desk.roots},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", desk.target.String())
			},
		},
	}
	request := func(method, path, token string, body []byte, want int, result any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, origin+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal("could not prepare the disposable account request")
		}
		req.Header.Set("Origin", origin)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal("disposable account HTTPS request failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != want || resp.TLS == nil || resp.TLS.ServerName != desk.authority || len(resp.TLS.VerifiedChains) == 0 {
			t.Fatalf("expected verified HTTPS %s %s to return %d, got %d", method, path, want, resp.StatusCode)
		}
		if result != nil {
			data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
			if err != nil || len(data) > 65536 || json.Unmarshal(data, result) != nil {
				t.Fatal("invalid disposable account response")
			}
		}
	}

	token := login(bootstrap)
	var me struct {
		ID       int
		Username string
	}
	request(http.MethodGet, "/api/users/me", token, nil, http.StatusOK, &me)
	if me.ID <= 0 || me.Username != "admin" {
		t.Fatal("unexpected disposable Portainer account")
	}
	chosen := fresh()
	change, err := json.Marshal(struct{ Password, NewPassword string }{bootstrap, chosen})
	if err != nil {
		t.Fatal("could not prepare the disposable password change")
	}
	request(http.MethodPut, "/api/users/"+strconv.Itoa(me.ID)+"/passwd", token, change, http.StatusNoContent, nil)
	return func() {
		t.Helper()
		request(http.MethodPost, "/api/auth", "", disposableLogin(t, bootstrap), http.StatusUnprocessableEntity, nil)
		login(chosen)
	}
}

func startContainer(t *testing.T, args ...string) string {
	t.Helper()
	id, err := exec.CommandContext(t.Context(), "docker", append([]string{"run", "--detach"}, args...)...).Output()
	if err != nil {
		t.Fatal("could not start test container", err)
	}
	container := strings.TrimSpace(string(id))
	t.Cleanup(func() {
		if t.Failed() {
			// Keep raw provider logs, response bodies, environment and secrets private.
			state, _ := exec.Command("docker", "inspect", "--format", "{{.Config.Image}} {{.State.Status}} {{.State.ExitCode}}", container).Output()
			t.Logf("test container: %s", strings.TrimSpace(string(state)))
			logs, _ := exec.Command("docker", "logs", "--tail", "80", container).CombinedOutput()
			output := strings.ToLower(string(logs))
			for _, reason := range []string{"address already in use", "permission denied", "connection refused", "certificate", "does not exist", "provider error", "timeout"} {
				if strings.Contains(output, reason) {
					t.Logf("test container reported %q", reason)
				}
			}
		}
		if err := exec.Command("docker", "rm", "-fv", container).Run(); err != nil {
			t.Error("could not remove test container", err)
		}
	})
	return container
}

// Stand-in for an operator's separately managed TCP policy. Change the
// decision without editing Core inputs or restarting a router or application.
func controlledForward(t *testing.T, mode string) *atomic.Bool {
	listener, err := net.Listen("tcp4", "127.0.0.5:9443")
	if err != nil {
		t.Fatalf("%s: port check failed: controlled forward 127.0.0.5:9443: %v", mode, err)
	}
	t.Cleanup(func() { listener.Close() })
	var revoked atomic.Bool
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			if revoked.Load() || client.RemoteAddr().(*net.TCPAddr).IP.String() != "127.0.0.2" {
				client.Close()
				continue
			}
			go func() {
				defer client.Close()
				local, err := net.DialTimeout("tcp4", AdminListener, 2*time.Second)
				if err != nil {
					return
				}
				defer local.Close()
				go func() {
					_, _ = io.Copy(local, client)
					local.Close()
				}()
				_, _ = io.Copy(client, local)
			}()
		}
	}()
	return &revoked
}
