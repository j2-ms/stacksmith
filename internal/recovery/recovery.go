// Package recovery archives a Portainer-native backup or a complete staged
// application export to an operator-provisioned, encrypted restic repository.
// Recovery never extracts archives as root or writes to application storage.
package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	configDir = "/etc/stacksmith/recovery"
	private   = state.Home + "/recovery"
	server    = "portainer"
)

var (
	slug    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	sha     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	image   = regexp.MustCompile(`^(sha256:)?[0-9a-f]{64}$`)
	version = regexp.MustCompile(`^[A-Za-z0-9][0-9A-Za-z._+-]{0,79}$`)
)

type settings struct {
	Repository string `json:"repository"`
	Server     string `json:"server,omitempty"`
	Export     string `json:"export,omitempty"`
	Container  string `json:"container,omitempty"`
	Version    string `json:"version,omitempty"`
}

type Change struct {
	Action       string      `json:"action"`
	Target       string      `json:"target"`
	Host         string      `json:"host"`
	Source       string      `json:"source"`
	ImageID      string      `json:"imageID,omitempty"`
	ContainerID  string      `json:"containerID,omitempty"`
	Snapshot     string      `json:"snapshot,omitempty"`
	ConfigDigest string      `json:"configDigest"`
	Impact       plan.Impact `json:"impact"`
	admin        administration
	apiKeyDigest string
	previous     string
}

type receipt struct {
	Target, Host, Source, ContainerID, ImageID, RepoDigest, Version, Snapshot, Checksum string
	Created                                                                             time.Time
	InstanceID                                                                          string `json:",omitempty"`
}

func readJSON(path string, into any) error {
	b, err := state.Read(path)
	if err != nil {
		return err
	}
	return decodePrivate(b, into)
}

// encoding/json otherwise accepts duplicate keys and case variants.
func uniqueFields(b []byte, rejectNull bool) bool {
	keys := json.NewDecoder(bytes.NewReader(b))
	if token, err := keys.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for keys.More() {
		token, err := keys.Token()
		key, ok := token.(string)
		key = strings.ToLower(key)
		var value json.RawMessage
		if err != nil || !ok || seen[key] || keys.Decode(&value) != nil || rejectNull && bytes.Equal(value, []byte("null")) {
			return false
		}
		seen[key] = true
	}
	return true // The caller decodes and validates the complete document.
}

func decodePrivate(b []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if !uniqueFields(b, true) || dec.Decode(into) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return errors.New("invalid recovery settings or receipt")
	}
	return nil
}

func readSettings(target string) (settings, error) {
	var s settings
	if !slug.MatchString(target) {
		return s, errors.New("invalid recovery target")
	}
	if err := readJSON(configDir+"/"+target+".json", &s); err != nil {
		return s, err
	}
	if s.Repository == "/" || strings.ContainsAny(s.Repository, ":\n\r\x1b") {
		return s, errors.New("use a dedicated local restic repository or mounted backup volume")
	}
	if err := state.CheckPath(s.Repository, false); err != nil {
		return s, err
	}
	if err := state.CheckPath(filepath.Join(s.Repository, "config"), true); err != nil {
		return s, errors.New("initialize a private restic repository first")
	}
	pass, err := state.Read(configDir + "/" + target + ".password")
	if err != nil || len(bytes.TrimSpace(pass)) < 16 || bytes.ContainsAny(bytes.TrimSpace(pass), "\n\r") {
		return s, errors.New("provide a private single-line restic password of at least 16 bytes")
	}
	return s, nil
}

func (s settings) source(target string) (string, error) {
	if target == server {
		u, err := url.Parse(s.Server)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || s.Server != "https://"+u.Host || s.Export != "" || s.Version != "" || s.Container != "" {
			return "", errors.New("set server to the exact Portainer HTTPS origin")
		}
		return s.Server, nil
	}
	if s.Server != "" || !strings.HasSuffix(s.Export, ".tar.gz") || !version.MatchString(s.Version) || !version.MatchString(s.Container) {
		return "", errors.New("provide a container, running version and private application-consistent .tar.gz export")
	}
	return s.Export, nil
}

func pendingReceipt(target string) (receipt, error) {
	var r receipt
	err := readJSON(private+"/"+target+"/latest.json", &r)
	if err != nil {
		return r, err
	}
	if r.Target != target || !sha.MatchString(r.Snapshot) || !sha.MatchString(r.Checksum) ||
		!image.MatchString(r.ImageID) || !sha.MatchString(r.ContainerID) ||
		!image.MatchString(r.RepoDigest) || !version.MatchString(r.Version) || r.Created.IsZero() ||
		r.InstanceID != "" && !version.MatchString(r.InstanceID) {
		return r, errors.New("invalid recovery receipt")
	}
	return r, nil
}

func Plan(ctx context.Context, s discovery.Snapshot, action, target string) (Change, error) {
	name, snapshot, explicit := strings.Cut(target, "@")
	if !slug.MatchString(name) || explicit && !sha.MatchString(snapshot) {
		return Change{}, errors.New("use an app ID and optional @full-restic-snapshot-id for restore")
	}
	cfg, err := readSettings(name)
	if err != nil {
		return Change{}, err
	}
	c := Change{Action: action, Target: name, Host: s.Host, Source: cfg.Repository, ConfigDigest: plan.Digest(cfg)}
	c.Impact = plan.Impact{Downtime: "No service restarts", Preserves: []string{"live applications and volumes", "previous backup generations"}, Recovery: "Original data remains in place. Retain the repository and its password separately."}
	switch action {
	case "backup":
		if explicit || !s.Docker {
			return Change{}, errors.New("backup requires a complete host inventory and a target without a snapshot suffix")
		}
		c.Source, err = cfg.source(name)
		if err != nil {
			return Change{}, err
		}
		container := cfg.Container
		if name == server {
			c.Impact.Downtime = "No restart. Portainer may briefly delay writes while creating its archive."
			container = "stacksmith_portainer"
			if s.Role != "server" && s.Role != "combined" {
				return Change{}, errors.New("Run the Portainer backup on the Server host.")
			}
			endpoint, err := ObserveServer(ctx, s)
			if err != nil {
				return Change{}, err
			}
			c.admin, err = localAdministration(ctx, s, endpoint, c.Source)
			if err != nil {
				return Change{}, err
			}
			key, err := apiKey()
			if err != nil {
				return Change{}, err
			}
			c.apiKeyDigest = plan.Digest(key)
			c.previous, err = previousReceipt()
			if err != nil {
				return Change{}, err
			}
			c.ConfigDigest = plan.Digest([]any{cfg, c.admin, c.apiKeyDigest, c.previous})
		} else {
			if strings.ContainsAny(cfg.Export, "\n\r\x1b") {
				return Change{}, errors.New("invalid export path")
			}
			if err := state.CheckPath(cfg.Export, true); err != nil {
				return Change{}, err
			}
			fi, err := os.Stat(cfg.Export)
			if err != nil || fi.Size() < 1 || !recent(fi.ModTime(), time.Now()) {
				return Change{}, errors.New("prepare a complete private export from the past 24 hours")
			}
			c.ConfigDigest = plan.Digest([]any{cfg, fi.Size(), fi.ModTime().UTC()})
		}
		for _, v := range s.Containers {
			if v.Name != container {
				continue
			}
			if c.ContainerID != "" || v.State != "running" || name == server && v.Kind != "portainer" {
				return Change{}, errors.New("expected one running container matching the backup target")
			}
			c.ImageID = v.ImageID
			c.ContainerID = v.ID
		}
		if !image.MatchString(c.ImageID) || !sha.MatchString(c.ContainerID) {
			return Change{}, errors.New("missing matching local container and image identity")
		}
		c.Impact.Changes = []string{"Archive " + c.Source + " in " + cfg.Repository + " using restic", "Record snapshot, running version, image and archive digest"}
		if name == server && c.previous != "" {
			c.Impact.Changes = append(c.Impact.Changes, "After verification, mark the new backup as latest. Keep the previous snapshot and its receipt.")
		}
		c.Impact.Verification = []string{"Read back the exact encrypted snapshot and verify archive structure and checksum"}
	case "restore", "recover":
		if !explicit {
			r, err := pendingReceipt(name)
			if err != nil {
				return Change{}, err
			}
			snapshot = r.Snapshot
		}
		c.Snapshot = snapshot
		c.Impact.Changes = []string{"Stage " + snapshot + " as a private archive in a new directory under " + private + "/" + name}
		c.Impact.Verification = []string{"Verify archive integrity. Run the application's restore rehearsal in isolation before any cutover."}
	default:
		return Change{}, errors.New("unknown recovery action")
	}
	return c, ctx.Err()
}

func recent(when, now time.Time) bool { return !when.After(now) && now.Sub(when) < 24*time.Hour }

func Apply(ctx context.Context, c Change) error {
	s, err := discovery.Collect(ctx)
	if err != nil {
		return err
	}
	request := c.Target
	if c.Snapshot != "" {
		request += "@" + c.Snapshot
	}
	built, err := Plan(ctx, s, c.Action, request)
	if err != nil {
		return err
	}
	if plan.Digest(c) != plan.Digest(built) {
		return errors.New("recovery inputs changed, review a fresh plan")
	}
	cfg, err := readSettings(c.Target)
	if err != nil {
		return err
	}
	if c.Action == "backup" && c.Target == server && c.ConfigDigest != plan.Digest([]any{cfg, c.admin, c.apiKeyDigest, c.previous}) {
		return progress.Failure("Backup settings changed. Review the destination again")
	}
	if err := state.PrivateDir(private); err != nil {
		return err
	}
	dir := private + "/" + c.Target
	if err := state.PrivateDir(dir); err != nil {
		return err
	}
	repo := repository{root: cfg.Repository, target: c.Target}
	if c.Action != "backup" {
		stage, err := os.MkdirTemp(dir, "restore-"+c.Snapshot[:12]+"-")
		if err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(stage, c.Target+".tar.gz"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		sum, err := repo.verify(ctx, c.Snapshot, f)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return progress.Failure("Incomplete recovery archive. Do not use without VERIFIED.json")
		}
		if r, e := pendingReceipt(c.Target); e == nil && r.Snapshot == c.Snapshot && r.Checksum != sum {
			return progress.Failure("Archive checksum differs from receipt. Do not use the archive")
		}
		return state.WriteJSON(filepath.Join(stage, "VERIFIED.json"), map[string]string{"snapshot": c.Snapshot, "sha256": sum, "target": c.Target})
	}
	r, err := repo.archive(ctx, c, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.Target == server {
			return progress.Failure("Could not create and verify a Portainer backup. Check the administration route, API key, repository and archive. Preserve any partial snapshot and the previous receipt")
		}
		return err
	}
	if c.Target == server {
		previous, err := previousReceipt()
		current, collectErr := discovery.Collect(ctx)
		if err != nil || previous != c.previous || collectErr != nil || !matching(r, current, c.ImageID, c.Source, time.Now()) {
			return progress.Failure("The Server or backup record changed. Preserve both snapshots and check the private receipts before proceeding")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err = state.WriteJSON(filepath.Join(dir, r.Snapshot+".json"), r); err != nil {
		return err
	}
	return publish(dir, r)
}

func publish(dir string, r receipt) error {
	current := filepath.Join(dir, "latest.json")
	if err := state.CheckPath(current, true); err != nil && !os.IsNotExist(err) {
		return err
	}
	temp := filepath.Join(dir, ".latest-"+r.Snapshot)
	if err := state.WriteJSON(temp, r); err != nil {
		return err
	}
	if err := os.Rename(temp, current); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func matching(r receipt, s discovery.Snapshot, imageID, origin string, now time.Time) bool {
	if !s.Docker || r.Host != s.Host || r.ImageID != imageID || r.Source != origin || r.Target != server || !recent(r.Created, now) {
		return false
	}
	for _, v := range s.Containers {
		if v.Name == "stacksmith_portainer" && v.Kind == server && v.State == "running" && v.ID == r.ContainerID && v.ImageID == r.ImageID {
			return true
		}
	}
	return false
}
