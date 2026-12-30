package base

import (
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func routeTestArgs(t *testing.T, command []string, loopback bool) []string {
	t.Helper()
	// Check the real Compose result before substituting any test ports.
	want := map[string]string{
		"web-tailscale":       "127.0.0.5:80",
		"websecure-tailscale": "127.0.0.5:443",
		"web-secondary":       "127.0.0.2:80",
		"websecure-secondary": "127.0.0.2:443",
		"health":              "127.0.0.2:8082",
	}
	if loopback {
		want["portainer-local"] = adminListener
	}
	var args []string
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
			if err := probeTCP(ep.Addr(), int(ep.Port())); err != nil {
				t.Fatalf("fixture needs free TCP %s: %v", ep, err)
			}
			flag = "--entrypoints." + name + ".address=" + ep.String()
		}
		args = append(args, flag)
	}
	if len(want) != 0 {
		t.Fatalf("missing Traefik listeners in access test: %v", want)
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
	// The forward is managed by this test, outside of Traefik.
	if err := probeTCP(netip.MustParseAddr("127.0.0.5"), 9443); err != nil {
		t.Fatalf("fixture needs free TCP 127.0.0.5:9443: %v", err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
		"-subj", "/CN=admin.mydomain.test", "-addext", "subjectAltName=DNS:admin.mydomain.test,DNS:app.mydomain.test",
		"-keyout", "key.pem", "-out", "cert.pem")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("tls.yml", "tls:\n  certificates:\n    - certFile: /tls/cert.pem\n      keyFile: /tls/key.pem\n")
	write("admin-password", fresh())
	compose, err := serverCompose(true)
	if err != nil {
		t.Fatal(err)
	}
	write("docker-compose.yml", string(compose))
	startContainer(t, "--network", network, "--label", "traefik.enable=true",
		"--label", "traefik.http.routers.app.rule=Host(`app.mydomain.test`)",
		"--label", "traefik.http.routers.app.tls=true", "--label", "traefik.http.services.app.loadbalancer.server.port=80", "nginx:alpine")
	for _, mode := range []string{"devices", Loopback} {
		t.Run(mode, func(t *testing.T) {
			cfg := Config{Server: "admin.mydomain.test", AgentIPs: []string{"100.64.0.3"}}
			if mode == Loopback {
				cfg.AdminAccess = Loopback
			} else {
				cfg.AdminIPs = []string{"100.64.0.2"}
			}
			router, err := cfg.traefikCompose()
			if err != nil {
				t.Fatal(err)
			}
			write("traefik.yml", string(router))
			cmd := exec.CommandContext(t.Context(), "docker", "compose", "-p", "access-test", "-f", "docker-compose.yml",
				"-f", "traefik.yml", "config", "--format", "json")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "AGENT_SECRET=test-only", "ACME_EMAIL=ops@mydomain.test",
				"CLOUDFLARE_DNS_API_TOKEN=test-only", "TRAEFIK_TAILSCALE_IP=127.0.0.5", "TRAEFIK_SECONDARY_IP=127.0.0.2",
				"TRAEFIK_DYNAMIC_CONFIG_DIR="+dir, "TRAEFIK_CERTS_DIR="+dir)
			for _, v := range cfg.managementEnv("100.64.0.5") {
				cmd.Env = append(cmd.Env, strings.ReplaceAll(v, "100.64.0.", "127.0.0."))
			}
			var spec struct {
				Services map[string]struct {
					Image   string
					Command []string
					Labels  map[string]string
				}
			}
			data, err := cmd.Output()
			if err != nil || json.Unmarshal(data, &spec) != nil {
				t.Fatal("could not render access fixture", err)
			}
			for _, name := range []string{"portainer", "traefik"} {
				service := spec.Services[name]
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
				if name == "portainer" {
					args = append(args, "--network", network, "--mount", "type=bind,src="+dir+"/admin-password,dst=/run/secrets/bootstrap,readonly", service.Image)
					args = append(args, service.Command...)
				} else {
					args = append(args, "--network", "host", "--mount", "type=bind,src="+dir+",dst=/tls,readonly",
						"--mount", "type=bind,src=/run/stacksmith,dst=/run/stacksmith,readonly", service.Image,
						"--providers.file.filename=/tls/tls.yml", "--global.checknewversion=false")
					args = append(args, routeTestArgs(t, service.Command, mode == Loopback)...)
				}
				startContainer(t, args...)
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
					t.Fatalf("client %s %s %s:%s%s got %s (%v), want %s", client, method, name, port, path, got, err, want)
				}
			}
			deadline := time.Now().Add(45 * time.Second)
			for {
				status, err := probe("3", "admin", "443", "GET", "/api/status")
				if status == "200" && err == nil {
					break
				}
				if time.Now().After(deadline) {
					app, appErr := probe("4", "app", "443", "GET", "/")
					t.Fatalf("status route HTTP %s (%v), app HTTP %s (%v)", status, err, app, appErr)
				}
				time.Sleep(time.Second)
			}
			check("200", "4", "app", "443", "GET", "/")
			check("403", "4", "admin", "443", "GET", "/api/status")
			denied, management := "403", "443"
			if mode == Loopback {
				denied, management = "404", "9443"
				check("404", "2", "admin", "443", "GET", "/")
				check("000", "2", "admin", management, "GET", "/") // no forward
				revoked := controlledForward(t)
				check("200", "2", "admin", management, "GET", "/")
				check("000", "4", "admin", management, "GET", "/")
				check("000", "4", "admin", management, "GET", "/api/users")
				revoked.Store(true)
				check("000", "2", "admin", management, "GET", "/")
				check("000", "2", "admin", management, "GET", "/api/users")
				check("200", "2", "app", "443", "GET", "/")
				check("200", "3", "admin", "443", "GET", "/api/status")
				revoked.Store(false)
			}
			check("200", "2", "admin", management, "GET", "/")
			check("401", "2", "admin", management, "GET", "/api/users")
			for _, client := range []string{"3", "4"} {
				check(denied, client, "admin", "443", "GET", "/")
				check(denied, client, "admin", "443", "GET", "/api/users")
				check(denied, client, "admin", "443", "POST", "/api/status")
			}
		})
	}
}

func startContainer(t *testing.T, args ...string) {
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
}

// Stand-in for an operator's separately managed TCP policy. Change the
// decision without editing Core inputs or restarting a router or application.
func controlledForward(t *testing.T) *atomic.Bool {
	listener, err := net.Listen("tcp4", "127.0.0.5:9443")
	if err != nil {
		t.Fatal(err)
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
				local, err := net.DialTimeout("tcp4", adminListener, 2*time.Second)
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
