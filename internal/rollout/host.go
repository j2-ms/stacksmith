package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	progressPath = state.Home + "/rollout.json"
	settingsPath = "/etc/stacksmith/rollout.json"
)

var ErrSettings = errors.New("expected a private root-owned /etc/stacksmith/rollout.json")

var ErrToken = errors.New("expected a single private Portainer token in /etc/stacksmith/rollout-key")

type management struct {
	origin, key string
	client      *http.Client
}

func readSettings(b []byte) (settings, error) {
	var cfg settings
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if !json.Valid(b) || d.Decode(&cfg) != nil {
		return cfg, errors.New("expected strict /etc/stacksmith/rollout.json")
	}
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || cfg.Server != "https://"+u.Host {
		return cfg, errors.New("expected a bare HTTPS Portainer origin, with no credentials, path or trailing slash")
	}
	return cfg, nil
}

func (m management) get(ctx context.Context, path string, auth bool, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.origin+path, nil)
	if err != nil {
		return err
	}
	if auth {
		req.Header.Set("X-API-Key", m.key)
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("management endpoint denied or unavailable")
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, out) != nil {
		return errors.New("unexpected management response")
	}
	return nil
}

func (m management) status(ctx context.Context) (string, error) {
	const phase = "Checking the Portainer Server version"
	progress.Report(ctx, phase)
	defer progress.Wait(ctx, phase)()
	var s struct{ Version string }
	err := m.get(ctx, "/api/status", false, &s)
	return s.Version, err
}

func (m management) check(ctx context.Context, id int, a discovery.Container) error {
	phase := fmt.Sprintf("Checking Agent access in Portainer environment %d", id)
	progress.Report(ctx, phase)
	defer progress.Wait(ctx, phase)()
	var rows []struct {
		ID, Image, ImageID, State string
		Names                     []string
	}
	path := fmt.Sprintf("/api/endpoints/%d/docker/containers/json", id)
	if err := m.get(ctx, path, true, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == a.ID && r.Image == a.Image && r.ImageID == a.ImageID && r.State == "running" && slices.Contains(r.Names, "/portainer_agent") {
			return nil
		}
	}
	return errors.New("Portainer endpoint does not report the observed running agent")
}

func save(p Progress) error {
	dir, err := os.Open(state.Home)
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp, err := os.CreateTemp(state.Home, ".rollout-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = json.NewEncoder(tmp).Encode(p); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), progressPath); err != nil {
		return err
	}
	if err = dir.Sync(); err != nil {
		return err
	}
	return state.Audit(map[string]any{"action": "rollout", "time": time.Now().UTC(), "progress": p})
}

// Run is an explicit coordinator operation. It never calls SSH with an empty
// host, propagates API credentials over SSH, or uses a server's SSH identity.
func Run(ctx context.Context, inv fleet.Inventory, target string) (Progress, error) {
	if os.Geteuid() != 0 {
		return Progress{}, errors.New("rollout requires the trusted Linux coordinator operator")
	}
	if target != "status" {
		unlock, err := state.Lock()
		if err != nil {
			return Progress{}, err
		}
		defer unlock()
	}
	digest, err := state.RunningDigest()
	if err != nil {
		return Progress{}, err
	}
	return run(ctx, inv, target, state.Read, time.Now, fmt.Sprintf("%x", digest))
}

func run(ctx context.Context, inv fleet.Inventory, target string, read func(string) ([]byte, error), now func() time.Time, executable string) (Progress, error) {
	p := Progress{}
	raw, err := read(progressPath)
	if err == nil {
		if json.Unmarshal(raw, &p) != nil || !p.ValidSaved() {
			return p, errors.New("unreadable rollout state; preserve it and review manually")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	c := coordinator{inv: inv, now: now, executable: executable}
	if target == "status" && p.Status == "" {
		return c.run(ctx, p, target)
	}
	data, err := read(settingsPath)
	if err != nil {
		err = ErrSettings
	} else {
		c.config, err = readSettings(data)
	}
	if target == "status" {
		if err != nil {
			c.config = settings{}
		}
		return c.run(ctx, p, target)
	}
	if err != nil {
		return p, err
	}
	if strings.HasPrefix(target, "discard:") {
		c.save = save
		return c.run(ctx, p, target)
	}
	key, err := read("/etc/stacksmith/rollout-key")
	token := strings.TrimSpace(string(key))
	if err != nil || token == "" || len(token) > 4096 || strings.ContainsAny(token, " \t\r\n") {
		return p, ErrToken
	}
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	m := management{origin: c.config.Server, key: token, client: &http.Client{Timeout: 15 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	c.remote, c.status, c.check, c.save = fleet.Run, m.status, m.check, save
	return c.run(ctx, p, target)
}
