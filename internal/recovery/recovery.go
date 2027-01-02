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
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	configDir      = "/etc/stacksmith/recovery"
	private        = state.Home + "/recovery"
	server         = "portainer"
	ProvisionGuide = "https://github.com/j2-ms/stacksmith/blob/main/internal/recovery/README.md#provision-once"
)

var (
	slug    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	sha     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	image   = regexp.MustCompile(`^(sha256:)?[0-9a-f]{64}$`)
	version = regexp.MustCompile(`^[A-Za-z0-9][0-9A-Za-z._+-]{0,79}$`)
)

var ErrNoReceipt = errors.New("No local backup receipt found. Check the app and host. On a replacement host use recover APP@SNAPSHOT with the full Snapshot field from the independent receipt.")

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
	FollowUp     FollowUp    `json:"-"`
	admin        administration
	apiKeyDigest string
	previous     string
	latest       bool
}

// FollowUp identifies the files written by this invocation. A later backup
// may already have moved latest.json by the time the operator reads it.
type FollowUp struct {
	Snapshot, Checksum, Receipt, Archive string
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
	path := configDir + "/" + target + ".json"
	if err := readJSON(path, &s); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, MissingSettings(path)
		}
		return s, err
	}
	if s.Repository == "/" || strings.ContainsAny(s.Repository, ":\n\r\x1b") {
		return s, errors.New("use a dedicated local restic repository or mounted backup volume")
	}
	if err := state.CheckPath(s.Repository, false); err != nil {
		return s, errors.New("Check the backup mount and the repository path and permissions. If you expected a backup here, stop. Do not initialize a repository.")
	}
	if err := state.CheckPath(filepath.Join(s.Repository, "config"), true); err != nil {
		return s, errors.New("Check that the intended restic repository is mounted and its config is private. Do not initialize over a missing or existing backup.")
	}
	password := configDir + "/" + target + ".password"
	pass, err := state.Read(password)
	if err != nil || len(bytes.TrimSpace(pass)) < 16 || bytes.ContainsAny(bytes.TrimSpace(pass), "\n\r") {
		return s, PasswordFileError(password)
	}
	return s, nil
}

// MissingSettingsFor constructs the same diagnostic from a validated local
// selection without trusting a file name from a remote error.
func MissingSettingsFor(target string) error {
	app, _, _ := strings.Cut(target, "@")
	if !slug.MatchString(app) {
		return nil
	}
	return MissingSettings(configDir + "/" + app + ".json")
}

// Both errors carry only a locally constructed path. Keep their v1 messages
// stable for scripts and exact matching by earlier fleet clients.
type MissingSettings string

func (path MissingSettings) Error() string {
	return "No recovery settings found. Check the app ID and " + string(path) +
		". If backups should exist, check the mount and restore the original settings and password. Do not initialize a repository there. For a new repository only, see " + ProvisionGuide
}

type PasswordFileError string

func (path PasswordFileError) Error() string {
	return "Check " + string(path) + " for a private, single-line restic password of at least 16 bytes."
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
	if !r.validFor(target) {
		return r, errors.New("invalid recovery receipt")
	}
	return r, nil
}

func (r receipt) validFor(target string) bool {
	return r.Target == target && sha.MatchString(r.Snapshot) && sha.MatchString(r.Checksum) &&
		image.MatchString(r.ImageID) && sha.MatchString(r.ContainerID) &&
		image.MatchString(r.RepoDigest) && version.MatchString(r.Version) && !r.Created.IsZero() &&
		(r.InstanceID == "" || version.MatchString(r.InstanceID))
}

// ValidateTarget checks the selection before requesting access or reading
// settings. Older scripts can select latest with either staging command.
func ValidateTarget(action, target string, interactive bool) error {
	name, snapshot, explicit := strings.Cut(target, "@")
	switch action {
	case "backup":
		if explicit || !slug.MatchString(name) {
			return errors.New("Choose the app to back up, for example backup portainer. Omit any snapshot ID.")
		}
	case "restore", "recover":
		if !explicit && action == "restore" && !slug.MatchString(name) {
			return errors.New("Choose an app, for example restore portainer to stage the latest local backup.")
		}
		if !slug.MatchString(name) || explicit && !sha.MatchString(snapshot) || action == "recover" && interactive && !explicit {
			return errors.New("Use " + action + " APP@SNAPSHOT. Copy the full 64-character Snapshot field from the independent backup receipt. The plan ID identifies a different record.")
		}
	default:
		return errors.New("unknown recovery action")
	}
	return nil
}

func selectedSettings(action, target string) (settings, error) {
	if err := ValidateTarget(action, target, false); err != nil {
		return settings{}, err
	}
	name, _, _ := strings.Cut(target, "@")
	return readSettings(name)
}

func Plan(ctx context.Context, s discovery.Snapshot, action, target string) (Change, error) {
	cfg, err := selectedSettings(action, target)
	if err != nil {
		return Change{}, err
	}
	return describe(ctx, s, action, target, cfg)
}

func describe(ctx context.Context, s discovery.Snapshot, action, target string, cfg settings) (Change, error) {
	name, snapshot, explicit := strings.Cut(target, "@")
	c := Change{Action: action, Target: name, Host: s.Host, Source: cfg.Repository, ConfigDigest: plan.Digest(cfg)}
	c.Impact = plan.Impact{Downtime: "No service restarts", Preserves: []string{"live applications and volumes", "previous backup generations"}, Recovery: "Original data remains in place. Retain the repository and its password separately."}
	switch action {
	case "backup":
		if !s.Docker {
			return Change{}, errors.New("backup requires a complete host inventory")
		}
		var err error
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
		c.describeBackup(cfg.Repository)
	case "restore", "recover":
		c.latest = !explicit
		if !explicit {
			r, err := pendingReceipt(name)
			if errors.Is(err, os.ErrNotExist) {
				return Change{}, ErrNoReceipt
			}
			if err != nil {
				return Change{}, err
			}
			snapshot = r.Snapshot
		}
		c.Snapshot = snapshot
		c.describeStaging()
	}
	return c, ctx.Err()
}

// Preserve spaces in a standalone path line. Make any invisible characters
// explicit rather than letting a terminal silently drop them.
func reviewPath(path string) string {
	if strings.ContainsFunc(path, func(r rune) bool { return !strconv.IsPrint(r) }) {
		return strconv.Quote(path)
	}
	return path
}

func (c *Change) describeBackup(repository string) {
	scope := "Only the prepared export is included. Check that it contains everything needed to restore this app."
	version := "configured app version"
	if c.Target == server {
		scope = "This covers Portainer's own data. Back up deployed apps separately."
		version = "running Portainer version"
	}
	c.Impact.Changes = []string{scope, "Source", reviewPath(c.Source), "Encrypt and verify a new restic snapshot in", reviewPath(repository),
		"Mark the verified backup as latest. Keep earlier backups."}
	c.Impact.Verification = []string{"Read back the exact encrypted snapshot and verify archive structure and checksum",
		"Record the snapshot, " + version + ", image and archive checksum."}
	c.Impact = c.Impact.WithReview(append(c.Impact.Changes, c.Impact.Downtime, "Keep a separate copy of the repository password.")...)
}

func (c *Change) describeStaging() {
	selected := "Selected snapshot"
	if c.latest {
		selected = "Using the latest local backup receipt"
	}
	c.Impact.Changes = []string{selected, c.Snapshot, "Read the encrypted backup from", reviewPath(c.Source),
		"Write a private plaintext archive in a new directory under", private + "/" + c.Target}
	c.Impact.Verification = []string{"Check archive integrity. Compare the snapshot and checksum with the independent receipt before an isolated import."}
	lines := append(c.Impact.Changes, "Live services and data stay in place. Import separately in isolation.",
		"Compare the snapshot with your independent receipt before proceeding.")
	check := "Stacksmith checks the archive and compares its checksum if a local receipt matches this snapshot."
	if c.latest {
		check = "Check archive integrity and compare its checksum with the latest local receipt."
	}
	c.Impact = c.Impact.WithReviewChecks(lines, []string{check})
}

func recent(when, now time.Time) bool { return !when.After(now) && now.Sub(when) < 24*time.Hour }

func (c *Change) Apply(ctx context.Context, operation string) error {
	c.FollowUp = FollowUp{}
	if !plan.ValidID.MatchString(operation) {
		return errors.New("missing recovery operation ID")
	}
	s, err := discovery.Collect(ctx)
	if err != nil {
		return err
	}
	request := c.Target
	if c.Snapshot != "" && !c.latest {
		request += "@" + c.Snapshot
	}
	// Use the same settings to recheck and execute the selected change.
	// Reading a second file after the comparison could redirect the backup.
	cfg, err := selectedSettings(c.Action, request)
	if err != nil {
		return err
	}
	built, err := describe(ctx, s, c.Action, request, cfg)
	if err != nil {
		return err
	}
	if plan.Digest(c) != plan.Digest(built) {
		return progress.Failure("Recovery inputs changed. Review the source and destination again")
	}
	if err := state.PrivateDir(private); err != nil {
		return err
	}
	dir := private + "/" + c.Target
	if err := state.PrivateDir(dir); err != nil {
		return err
	}
	if err := state.PrivateDir(dir + "/attempts"); err != nil {
		return progress.Failure("Cannot save the recovery attempt. Check the private recovery directory and its permissions")
	}
	record := attempt{Operation: operation, Host: c.Host, Action: c.Action, Target: c.Target}
	repo := repository{root: cfg.Repository, target: c.Target}
	if c.Action != "backup" {
		stage, err := os.MkdirTemp(dir, "restore-"+c.Snapshot[:12]+"-")
		if err != nil {
			return err
		}
		// Persist this exact directory before writing any plaintext. An
		// interruption before this point can leave only an empty directory.
		record.Stage, record.Snapshot = filepath.Base(stage), c.Snapshot
		if syncDirectory(dir) != nil || record.save() != nil {
			return progress.Failure("Cannot confirm the staging directory for this attempt. Check private recovery records. No archive was written")
		}
		progress.Step(ctx, "Staging a private plaintext archive\n"+stage)
		archive := filepath.Join(stage, c.Target+".tar.gz")
		f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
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
		r, e := pendingReceipt(c.Target)
		if err = c.checkStaged(sum, r, e); err != nil {
			return err
		}
		marker := filepath.Join(stage, "VERIFIED.json")
		if err = state.WriteJSON(marker, verification{Snapshot: c.Snapshot, SHA256: sum, Target: c.Target}); err != nil {
			return progress.Failure("Could not confirm VERIFIED.json. Preserve the staged files and do not use the archive")
		}
		c.FollowUp = FollowUp{Snapshot: c.Snapshot, Checksum: sum, Receipt: marker, Archive: archive}
		return nil
	}
	r, err := repo.archive(ctx, *c, cfg, record)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.Target == server {
			return progress.Failure("Could not create and verify a Portainer backup. Check the administration route, API key, repository and archive. Preserve any partial snapshot and the previous receipt")
		}
		return progress.Failure("Could not create and verify the app backup. Check the export, running image and repository. Preserve any partial snapshot and the previous receipt")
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
	path := filepath.Join(dir, r.Snapshot+".json")
	if err = state.WriteJSON(path, r); err != nil {
		return progress.Failure("Could not save the snapshot receipt. Preserve the repository and check the private backup records")
	}
	if err = publish(dir, r); err != nil {
		return progress.Failure("Could not confirm the latest backup receipt. Preserve the snapshot and compare the private receipts before proceeding")
	}
	c.FollowUp = FollowUp{Snapshot: r.Snapshot, Checksum: r.Checksum, Receipt: path}
	return nil
}

func (c Change) checkStaged(sum string, r receipt, readErr error) error {
	// A replacement host may have no local receipt. A selection made from
	// latest.json, however, still depends on that receipt after readback.
	if c.latest && (readErr != nil || r.Snapshot != c.Snapshot) {
		return progress.Failure("The latest local receipt changed or cannot be read. Do not use the archive")
	}
	if readErr == nil && r.Snapshot == c.Snapshot && r.Checksum != sum {
		return progress.Failure("Archive checksum differs from receipt. Do not use the archive")
	}
	return nil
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
	return syncDirectory(dir)
}

func syncDirectory(dir string) error {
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
