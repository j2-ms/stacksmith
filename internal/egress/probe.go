package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/progress"
)

const defaultProbes = `{"host":"example.com","allowed":"/","denied":"/blocked"}`

type Probe struct {
	Host    string `json:"host"`
	Allowed string `json:"allowed"`
	Denied  string `json:"denied"`
}

var dnsName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
var safePath = regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,255}$`)

func decode(b []byte) (Probe, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var p Probe
	if d.Decode(&p) != nil || d.Decode(&p) != io.EOF || len(p.Host) > 253 || !dnsName.MatchString(p.Host) || !safePath.MatchString(p.Allowed) || !safePath.MatchString(p.Denied) || p.Allowed == p.Denied || strings.Contains(p.Allowed+p.Denied, "..") {
		return Probe{}, errors.New("invalid probes.json; use one DNS host and two distinct plain HTTPS paths")
	}
	return p, nil
}

func topology(s discovery.Snapshot) (string, error) {
	var proxy discovery.Container
	for _, v := range s.Containers {
		if v.Name == container {
			proxy = v
		}
		if slices.Contains(v.Networks, network) && v.Name != container {
			if len(v.Networks) != 1 || v.Privileged || v.DockerSocket || v.HostNetwork || v.WritableHostRoot {
				return "", errors.New("Iron client has alternate network or excessive access; verify isolation before testing")
			}
		}
	}
	if proxy.ID == "" || proxy.Service != "iron-proxy" || proxy.State != "running" || proxy.Health != "healthy" || proxy.Privileged || proxy.HostNetwork || proxy.DockerSocket || proxy.WritableHostRoot || !proxy.ReadOnly || len(proxy.Ports) != 0 || len(proxy.Networks) != 2 || !slices.Contains(proxy.Networks, network) {
		return "", errors.New("expected a healthy, restricted Iron Proxy catalogue service on its two dedicated networks")
	}
	for _, n := range proxy.Networks {
		if n == network {
			continue
		}
		for _, v := range s.Containers {
			if v.ID != proxy.ID && slices.Contains(v.Networks, n) {
				return "", errors.New("Iron outbound network has unexpected peers")
			}
		}
	}
	return proxy.ID, nil
}

func address(ctx context.Context, id string) (string, error) {
	// Request only the scoped connection properties. Never log raw inspect data.
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "network", "inspect", "--format",
		`{{.Driver}} {{.Internal}} {{with index .Containers "`+id+`"}}{{.IPv4Address}}{{end}}`, network)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/root", "DOCKER_CONFIG=/etc/stacksmith/docker", "DOCKER_HOST=unix:///var/run/docker.sock"}
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("unable to check Iron client bridge")
	}
	return bridgeAddress(string(out))
}

func bridgeAddress(s string) (string, error) {
	fields := strings.Fields(s)
	if len(fields) == 3 && fields[0] == "bridge" && fields[1] == "true" {
		prefix, e := netip.ParsePrefix(fields[2])
		if e == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			return netip.AddrPortFrom(prefix.Addr(), 8080).String(), nil
		}
	}
	return "", errors.New("Iron must have a private IPv4 address on the internal client bridge")
}

func verify(ctx context.Context, p Probe, pool *x509.CertPool, addr string) error {
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: addr}),
		TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return check(ctx, p, client.Do)
}

func check(ctx context.Context, p Probe, do func(*http.Request) (*http.Response, error)) error {
	for _, test := range []struct {
		label string
		path  string
		want  int
	}{{"allowed", p.Allowed, http.StatusOK}, {"denied", p.Denied, http.StatusForbidden}} {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+p.Host+test.path, nil)
		if err != nil {
			return errors.New("invalid probe target")
		}
		progress.Step(ctx, "Testing the "+test.label+" request through Iron Proxy")
		resp, err := do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return progress.Failure("Could not complete the " + test.label + " request. Check proxy health, certificate, client network and policy")
		}
		resp.Body.Close()
		if resp.StatusCode != test.want {
			return progress.Failure(fmt.Sprintf("The %s request expected HTTP %d but received %d. Check the destination and proxy policy", test.label, test.want, resp.StatusCode))
		}
	}
	return nil
}
