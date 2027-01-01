package recovery

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

type repository struct{ root, target, password string }

func tool(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (r repository) restic(ctx context.Context, args ...string) *exec.Cmd {
	password := r.password
	if password == "" {
		password = configDir + "/" + r.target + ".password"
	}
	return tool(ctx, "restic", append([]string{"--no-cache", "--repo", r.root, "--password-file", password}, args...)...)
}

func readDigest(ctx context.Context, id string) (string, error) {
	var digests []string
	raw, err := tool(ctx, "docker", "image", "inspect", "--format", "{{json .RepoDigests}}", id).Output()
	if err == nil && json.Unmarshal(raw, &digests) == nil {
		for _, d := range digests {
			if _, sum, ok := strings.Cut(d, "@sha256:"); ok && sha.MatchString(sum) {
				return "sha256:" + sum, nil
			}
		}
	}
	return "", errors.New("cannot establish running registry image digest")
}

func (repo repository) archive(ctx context.Context, c Change, cfg settings, record attempt) (receipt, error) {
	r := receipt{Target: c.Target, Host: c.Host, Source: c.Source, ImageID: c.ImageID, ContainerID: c.ContainerID, Version: cfg.Version, Created: time.Now().UTC()}
	var err error
	r.RepoDigest, err = readDigest(ctx, c.ImageID)
	if err != nil {
		return r, err
	}
	var reader io.ReadCloser
	if c.Target == server {
		auth, err := apiKey()
		if err != nil || plan.Digest(auth) != c.apiKeyDigest {
			return r, errors.New("Portainer API key changed")
		}
		progress.Report(ctx, "Requesting a private archive from the verified Portainer administration route")
		reader, err = c.admin.requestArchive(ctx, routeClient(c.admin.Listener), auth)
		if err != nil {
			return r, err
		}
		r.Version, r.InstanceID = c.admin.Server.Version, c.admin.Server.InstanceID
	} else {
		reader, err = os.Open(cfg.Export)
		if err != nil {
			return r, err
		}
	}
	defer reader.Close()
	return repo.save(ctx, r, reader, func(r receipt) error {
		record.Snapshot, record.ReceiptDigest = r.Snapshot, plan.Digest(r)
		return record.save()
	})
}

func (repo repository) save(ctx context.Context, r receipt, reader io.Reader, record func(receipt) error) (receipt, error) {
	hash := sha256.New()
	cmd := repo.restic(ctx, "backup", "--json", "--stdin", "--stdin-filename", r.Target+".tar.gz",
		"--tag", "service="+r.Target, "--tag", "version="+r.Version, "--tag", "image="+r.RepoDigest)
	cmd.Stdin = io.TeeReader(reader, hash)
	output, err := cmd.Output()
	if err != nil {
		return r, errors.New("restic backup failed, no recovery receipt published")
	}
	r.Snapshot, err = summary(output)
	if err != nil {
		return r, err
	}
	r.Checksum = hex.EncodeToString(hash.Sum(nil))
	// Capture the new snapshot before a potentially long readback. The
	// separate receipt is published only after all verification succeeds.
	if err := record(r); err != nil {
		return r, err
	}
	progress.Step(ctx, "Reading back the new encrypted snapshot to check the archive before saving its receipt")
	digest, err := repo.verify(ctx, r.Snapshot, io.Discard)
	if err != nil || digest != r.Checksum {
		return r, errors.New("backup readback or structural verification failed, no receipt published")
	}
	return r, nil
}

func summary(output []byte) (string, error) {
	var summary struct {
		Kind string `json:"message_type"`
		ID   string `json:"snapshot_id"`
	}
	lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
	if json.Unmarshal(lines[len(lines)-1], &summary) != nil || summary.Kind != "summary" || !sha.MatchString(summary.ID) {
		return "", errors.New("missing complete restic snapshot ID")
	}
	return summary.ID, nil
}

func apiKey() (string, error) {
	data, err := state.Read(configDir + "/portainer.api-key")
	key := strings.TrimSpace(string(data))
	if err != nil || key == "" || len(key) > 4096 || strings.ContainsAny(key, "\n\r") {
		return "", errors.New("Check the private, single-line Portainer administrator key in /etc/stacksmith/recovery/portainer.api-key.")
	}
	return key, nil
}

func (a administration) requestArchive(ctx context.Context, client *http.Client, key string) (io.ReadCloser, error) {
	if err := a.verify(ctx, client); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Origin+"/api/backup", strings.NewReader("{}"))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Portainer backup request failed")
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment; filename=portainer-backup_") {
		resp.Body.Close()
		return nil, errors.New("Portainer did not return a native backup archive")
	}
	return resp.Body, nil
}

func (repo repository) verify(ctx context.Context, id string, w io.Writer) (string, error) {
	if !sha.MatchString(id) {
		return "", errors.New("invalid snapshot identifier")
	}
	cmd := repo.restic(ctx, "--no-lock", "dump", id, "/"+repo.target+".tar.gz")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	sum, validation := checkArchive(stdout, w, repo.target == server)
	stdout.Close()
	if err := cmd.Wait(); err != nil {
		return "", errors.New("encrypted snapshot unavailable or incomplete")
	}
	return sum, validation
}

// Read every byte, including the gzip trailer, without extracting an archive.
// Only stage compressed bytes. Archive paths can never decide a host path.
func checkArchive(raw io.Reader, stage io.Writer, portainer bool) (string, error) {
	hash := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(raw, io.MultiWriter(hash, stage)))
	if err != nil {
		return "", errors.New("backup is not gzip")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	payload := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", errors.New("invalid or truncated tar archive")
		}
		clean := path.Clean(h.Name)
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(h.Name, "\\\x00") ||
			(h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg) {
			return "", errors.New("unsupported archive path or entry type")
		}
		if h.Typeflag == tar.TypeReg && h.Size > 0 && (!portainer || path.Base(clean) == "portainer.db") {
			payload = true
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil || !payload {
		return "", errors.New("invalid gzip checksum or required payload missing")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
