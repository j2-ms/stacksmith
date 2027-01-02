// Package filter serves only the Docker metadata needed for Traefik's standalone provider.
package filter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var endpoint = regexp.MustCompile("^(/v[0-9]+[.][0-9]+)?/(_ping|version|events|containers/json|containers/[0-9a-f]{64}/json)$")
var eventSlots = make(chan struct{}, 4)
var lifecycle = regexp.MustCompile("^(start|die|stop|destroy|pause|unpause|restart|rename|update|health_status: (healthy|unhealthy|starting))$")

type Handler struct{ Docker http.RoundTripper }

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	match := endpoint.FindStringSubmatch(r.URL.Path)
	if match == nil || r.URL.IsAbs() || r.URL.RawPath != "" || r.ContentLength != 0 || len(r.TransferEncoding) > 0 ||
		(r.Method != "GET" && !(r.Method == "HEAD" && match[2] == "_ping")) || r.Header.Get("Upgrade") != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	// Build a fresh request. Client-supplied headers, path parameters, queries and
	// method overrides must never reach a privileged API.
	path := match[2]
	target := "http://docker" + r.URL.Path
	if path == "events" {
		select {
		case eventSlots <- struct{}{}:
			defer func() { <-eventSlots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		target += "?filters=%7B%22type%22%3A%5B%22container%22%5D%7D"
	}
	ctx := r.Context()
	if path != "events" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, target, nil)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	resp, err := h.Docker.RoundTrip(req)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		w.WriteHeader(resp.StatusCode)
		return
	}
	if path == "_ping" {
		w.Header().Set("API-Version", resp.Header.Get("API-Version"))
		w.WriteHeader(200)
		if r.Method != "HEAD" {
			io.WriteString(w, "OK")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	if path == "events" {
		w.WriteHeader(200)
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		dec := json.NewDecoder(resp.Body)
		for {
			var msg struct {
				Type, Action, Status, ID string
				Actor                    struct{ ID string }
				Time, TimeNano           int64
			}
			if dec.Decode(&msg) != nil {
				return
			}
			// Docker exec events may include command arguments. Only pass
			// lifecycle signals and never relay arbitrary actor attributes.
			if msg.Type == "container" && lifecycle.MatchString(msg.Action) {
				msg.Status = msg.Action
				if enc.Encode(msg) != nil || rc.Flush() != nil {
					return
				}
			}
		}
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	switch path {
	case "containers/json":
		var rows []struct {
			ID string `json:"Id"`
		}
		if dec.Decode(&rows) != nil {
			w.WriteHeader(502)
			return
		}
		_ = enc.Encode(rows)
	case "version":
		var info struct{ Version, ApiVersion, MinAPIVersion, Os, Arch string }
		if dec.Decode(&info) != nil {
			w.WriteHeader(502)
			return
		}
		_ = enc.Encode(info)
	default:
		var item struct {
			ID     string `json:"Id"`
			Name   string
			Config struct {
				Labels       map[string]string
				ExposedPorts map[string]struct{}
			}
			State struct {
				Status  string
				Running bool
				Health  *struct{ Status string }
			}
			HostConfig      struct{ NetworkMode string }
			NetworkSettings struct {
				Ports map[string][]struct {
					HostIP   string `json:"HostIp"`
					HostPort string
				}
				Networks map[string]struct{ IPAddress, GlobalIPv6Address, NetworkID string }
			}
		}
		if dec.Decode(&item) != nil {
			w.WriteHeader(502)
			return
		}
		for k := range item.Config.Labels {
			key := strings.ToLower(k)
			// Suppress the entire route if credentials are embedded in a
			// label. Dropping just an auth label could expose a service.
			if strings.HasPrefix(key, "traefik.") && (strings.Contains(key, ".basicauth.users") ||
				strings.Contains(key, ".digestauth.users") || strings.Contains(key, ".customrequestheaders.authorization") ||
				(strings.HasSuffix(key, ".url") && strings.Contains(item.Config.Labels[k], "@"))) {
				item.Config.Labels = map[string]string{"traefik.enable": "false"}
				break
			}
			if !strings.HasPrefix(key, "traefik.") && key != "com.docker.compose.service" && key != "com.docker.compose.project" {
				delete(item.Config.Labels, k)
			}
		}
		_ = enc.Encode(item)
	}
}

var ErrActivation = errors.New("Only systemd starts socket-filter. To install it on Linux, review stacksmith init filter --plan.")

// Serve accepts only a systemd-owned Unix socket. Socket activation preserves
// the mounted socket inode across restarts of the filtering process.
func Serve() error {
	// File descriptor 3 is only meaningful after systemd socket activation.
	// On Windows treating it as a kernel handle can terminate the process.
	if runtime.GOOS != "linux" || os.Getenv("LISTEN_FDS") != "1" || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return ErrActivation
	}
	f := os.NewFile(3, "stacksmith-filter.socket")
	if f == nil {
		return os.ErrInvalid
	}
	defer f.Close()
	ln, err := net.FileListener(f)
	if err != nil {
		return err
	}
	defer ln.Close()
	if ln.Addr().Network() != "unix" || ln.Addr().String() != "/run/stacksmith/docker.sock" {
		return os.ErrInvalid
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return d.DialContext(ctx, "unix", "/var/run/docker.sock")
	}, MaxConnsPerHost: 16, ResponseHeaderTimeout: 10 * time.Second}
	s := &http.Server{Handler: Handler{tr}, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192, IdleTimeout: 60 * time.Second}
	return s.Serve(ln)
}
