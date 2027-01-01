package maintenance

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/j2-ms/stacksmith/internal/progress"
)

//go:embed assets/upgrade.py
var oneTimePolicy []byte

func (u Upgrade) upgradeScript(step string) ([]byte, error) {
	downloads := []string{}
	for _, c := range u.Services {
		if !c.imageCurrent() && c.Proposed.Manifest != "" {
			downloads = append(downloads, c.Name)
		}
	}
	// Match Go's exact cutoff even when the last probes cross a second.
	var expiresNS int64
	if !u.Backup.Expires.IsZero() {
		expiresNS = u.Backup.Expires.UnixNano()
	}
	settings, err := json.Marshal(struct {
		Upgrade
		ExpiresNS int64
		Downloads []string
	}{u, expiresNS, downloads})
	if err != nil {
		return nil, err
	}
	const entry = `if __name__ == "__main__":`
	source, _, ok := bytes.Cut(lf(legacy), []byte(entry))
	// The one-time policy and Go inspection share an empty Docker config.
	// Never inherit the scheduler's saved Docker credentials or context.
	from := []byte("/var/lib/stacksmith-maintenance/docker")
	if !ok || bytes.Count(source, from) != 1 {
		return nil, errors.New("Cannot load the local upgrade policy.")
	}
	var script bytes.Buffer
	script.Write(bytes.Replace(source, from, []byte("/etc/stacksmith/docker"), 1))
	script.Write(lf(oneTimePolicy))
	fmt.Fprintf(&script, "\nrun_upgrade(json.loads(%q),%q,%q)\n", settings, step, journalDir)
	return script.Bytes(), nil
}

func (u Upgrade) policy(ctx context.Context, lock *os.File, step string) (string, error) {
	script, err := u.upgradeScript(step)
	if err != nil {
		return "", err
	}
	if lock != nil {
		ctx = context.WithValue(ctx, guardKey{}, lock)
	}
	return command(ctx, script, "python3", "-I", "-B", "-")
}

func (u Upgrade) check(ctx context.Context) error {
	progress.Report(ctx, "Checking service ownership, configuration and local health")
	out, err := u.policy(ctx, nil, "check")
	if err != nil {
		return errors.New("Check /usr/bin/python3 version 3.10 or newer, Docker and the local maintenance prerequisites.")
	}
	switch out {
	case "ready":
		return nil
	case "settings":
		return errors.New("Cannot confirm the protected Compose files, credentials or logo destination. Check the installed project before continuing.")
	case "agent":
		return errors.New("Check the standalone Agent, private mounts, management secret and loopback health on port 9001.")
	case "traefik":
		return errors.New("Check the managed Traefik project, certificate volume, read-only mounts, local HTTPS listener and private ping endpoint.")
	case "portainer":
		return errors.New("Check Portainer Server ownership, the protected Compose project, data volume, private mounts and HTTPS status.")
	default:
		return errors.New("Review maintenance journals and running services before upgrading.")
	}
}

type guardKey struct{}
