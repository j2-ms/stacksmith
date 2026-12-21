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

	"github.com/MichaelSchmidle/stacksmith-core/internal/state"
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

func (repo repository) archive(ctx context.Context, c Change, cfg settings) (receipt, error) {
	r := receipt{Target: c.Target, Host: c.Host, Source: c.Source, ImageID: c.ImageID, ContainerID: c.ContainerID, Version: cfg.Version, Created: time.Now().UTC()}
	var err error
	r.RepoDigest, err = readDigest(ctx, c.ImageID)
	if err != nil {
		return r, err
	}
	var reader io.ReadCloser
	if c.Target == server {
		auth, err := state.Read(configDir + "/portainer.api-key")
		if err != nil {
			return r, err
		}
		client := http.Client{
			Timeout:       10 * time.Minute,
			Transport:     &http.Transport{DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		reader, r.Version, err = requestArchive(ctx, &client, cfg.Server, strings.TrimSpace(string(auth)))
		if err != nil {
			return r, err
		}
	} else {
		reader, err = os.Open(cfg.Export)
		if err != nil {
			return r, err
		}
	}
	defer reader.Close()
	return repo.save(ctx, r, reader)
}

func (repo repository) save(ctx context.Context, r receipt, reader io.Reader) (receipt, error) {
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

func requestArchive(ctx context.Context, client *http.Client, origin, key string) (io.ReadCloser, string, error) {
	if key == "" || len(key) > 4096 || strings.ContainsAny(key, "\n\r") {
		return nil, "", errors.New("invalid Portainer API key file")
	}
	status, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/status", nil)
	if err != nil {
		return nil, "", err
	}
	response, err := client.Do(status)
	if err != nil {
		return nil, "", errors.New("Portainer HTTPS status unavailable")
	}
	defer response.Body.Close()
	var info struct{ Version string }
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&info) != nil || !version.MatchString(info.Version) {
		return nil, "", errors.New("invalid Portainer status response")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/backup", strings.NewReader("{}"))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errors.New("Portainer backup request failed")
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment; filename=portainer-backup_") {
		resp.Body.Close()
		return nil, "", errors.New("Portainer did not return a native backup archive")
	}
	return resp.Body, info.Version, nil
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
