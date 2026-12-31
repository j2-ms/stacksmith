package egress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestTrust(t *testing.T) {
	now := time.Now()
	cert, key, err := newCA(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = trust(cert, key, now); err != nil {
		t.Fatal(err)
	}
	if _, err = trust(cert, nil, now); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err = trust(cert, key, now.AddDate(11, 0, 0)); err == nil {
		t.Fatal("expired CA accepted")
	}
}

func TestProbeSpec(t *testing.T) {
	if _, err := decode([]byte(defaultProbes)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		strings.Replace(defaultProbes, "example.com", "127.0.0.1", 1),
		strings.Replace(defaultProbes, "example.com", "evil@example.org", 1),
		strings.Replace(defaultProbes, "/blocked", "/blocked?token=1", 1),
		strings.Replace(defaultProbes, "/blocked", "/", 1),
		defaultProbes + "{}",
		strings.Replace(defaultProbes, "}", `,"command":"cmd"}`, 1),
	} {
		if _, err := decode([]byte(s)); err == nil {
			t.Errorf("accepted invalid probe %q", s)
		}
	}
}

func TestPolicyPair(t *testing.T) {
	p, err := decode([]byte(defaultProbes))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		first, second int
		success       bool
	}{{200, 403, true}, {200, 200, false}, {403, 403, false}, {301, 403, false}, {200, 0, false}} {
		count := 0
		err := check(context.Background(), p, func(r *http.Request) (*http.Response, error) {
			if r.URL.Scheme != "https" || r.Method != "GET" || r.Host != p.Host || r.URL.Path != []string{p.Allowed, p.Denied}[count] {
				t.Fatal("unexpected request")
			}
			status := []int{test.first, test.second}[count]
			count++
			if status == 0 {
				return nil, errors.New("sensitive detail")
			}
			return &http.Response{Body: io.NopCloser(bytes.NewReader(nil)), StatusCode: status}, nil
		})
		if (err == nil) != test.success || (err == nil && count != 2) || (err != nil && strings.Contains(err.Error(), "sensitive")) {
			t.Errorf("case %+v: %v", test, err)
		}
	}
}

func TestIronApprovalAndHandoff(t *testing.T) {
	c := Change{Target: "init", UID: 981, GID: 982}
	fresh := c.impact()
	if fresh.Result() != nil || !strings.Contains(strings.Join(fresh.Review(), " "), "signing key") {
		t.Fatal("creation requires an explicit decision", fresh.Review())
	}
	for _, lines := range [][]string{fresh.Changes, fresh.Review()} {
		review := strings.Join(lines, " ")
		for _, want := range []string{root, "root", "directory (0750)", "files (0440)", "stacksmith-iron group (GID 982)", "signing key"} {
			if !strings.Contains(review, want) {
				t.Fatalf("missing %q from key access review %q", want, review)
			}
		}
	}
	c.Existing = "checked"
	existing := c.impact()
	text := strings.Join(existing.Result(), "\n")
	for _, want := range []string{"unchanged", "IRON_PROXY_CONFIG_DIR=" + root, "IRON_PROXY_UID=981", "IRON_PROXY_GID=982", "sudo stacksmith egress verify --plan"} {
		if !strings.Contains(text, want) {
			t.Fatal("incomplete deployment handoff", text)
		}
	}
	c.Target = "verify"
	c.Probe = Probe{Host: "example.com", Allowed: "/open", Denied: "/closed"}
	active := c.impact()
	if active.Result() != nil || c.FollowUp().Probe != c.Probe {
		t.Fatal("active verification must ask first and report this exact pair")
	}
	text = strings.Join(active.Review(), " ")
	for _, want := range []string{"two HTTPS GET", "may log", "HTTP 200 from https://example.com/open", "HTTP 403 from https://example.com/closed"} {
		if !strings.Contains(text, want) || !strings.Contains(strings.Join(active.Changes, " "), want) {
			t.Fatal("review omitted a network effect", text)
		}
	}
}

func TestProbeCancellationStopsBeforeSecondRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := check(ctx, Probe{Host: "example.com", Allowed: "/", Denied: "/blocked"}, func(*http.Request) (*http.Response, error) {
		calls++
		cancel()
		return &http.Response{Body: http.NoBody, StatusCode: 200}, nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation after first request: %d, %v", calls, err)
	}
}

func TestBridge(t *testing.T) {
	addr, e := bridgeAddress("bridge true 172.24.0.2/16")
	if addr != "172.24.0.2:8080" || e != nil {
		t.Fatal(addr, e)
	}
	for _, s := range []string{"bridge false 172.24.0.2/16", "bridge true 127.0.0.1/8", "host true 172.24.0.2/16", "bridge true", "bridge true 203.0.113.1/16"} {
		if _, err := bridgeAddress(s); err == nil {
			t.Error("unsafe endpoint", s)
		}
	}
}

func TestSharedNetworks(t *testing.T) {
	proxy := discovery.Container{ID: "abc", Service: "iron-proxy", State: "running", Name: container, Health: "healthy", ReadOnly: true, Networks: []string{network, "out"}}
	client := discovery.Container{ID: "def", Networks: []string{network}}
	s := discovery.Snapshot{Containers: []discovery.Container{proxy, client}}
	if _, e := topology(s); e != nil {
		t.Fatal(e)
	}
	for _, nets := range [][]string{{network, "out"}, {network, "other"}, {"out"}} {
		s.Containers[1].Networks = nets
		if _, err := topology(s); err == nil {
			t.Error("unsafe membership", nets)
		}
	}
	s.Containers[1] = client
	s.Containers[0].Health = "starting"
	if _, err := topology(s); err == nil {
		t.Fatal("untested proxy accepted")
	}
}
