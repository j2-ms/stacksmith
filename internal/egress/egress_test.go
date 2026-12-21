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

	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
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
