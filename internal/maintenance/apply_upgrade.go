package maintenance

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

const stopped = progress.Failure("A service, image or setting could not be confirmed. Check status and the maintenance records before a new review")
const expiredBackup = progress.Failure("The Portainer backup expired before replacement. No services were replaced. Downloaded images and local tags may remain. Review a new backup, then a new upgrade plan")

func (c upgradeService) pinned() string {
	repository, _, _ := strings.Cut(c.Reference, ":")
	return repository + "@" + c.Proposed.Manifest
}

func (c upgradeService) fetch(ctx context.Context, arch string) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	progress.Step(ctx, "Downloading the reviewed "+c.label()+" image")
	if _, err := command(ctx, nil, "docker", "pull", "--quiet", c.pinned()); err != nil {
		return progress.Failure("Could not download all reviewed images. Check Docker and registry access. No service replacement started")
	}
	meta, err := command(ctx, nil, "docker", "image", "inspect", "--format", "{{json .}}", c.pinned())
	if err != nil || !c.matchesDownload(meta, arch) {
		return progress.Failure("A downloaded image does not match the review or platform. Preserve the images and check the registry. No service replacement started")
	}
	return nil
}

func (c upgradeService) matchesDownload(meta, arch string) bool {
	var record localImage
	if len(meta) > discovery.MaxProbeBytes || json.Unmarshal([]byte(meta), &record) != nil ||
		!record.matches(arch) || record.Config == nil || record.ID != c.Proposed.Manifest && record.ID != c.Proposed.Config ||
		c.Name == "traefik" && strings.TrimPrefix(record.Config.Labels["org.opencontainers.image.version"], "v") != c.Target {
		return false
	}
	// Image-declared volumes are safe only when our existing mounts cover
	// the exact destinations. Never create an anonymous volume on upgrade.
	for path := range record.Config.Volumes {
		if c.Name == "agent" && (path == "/var/lib/docker/volumes" || path == "/var/run/docker.sock") ||
			c.Name == "portainer" && path == "/data" || c.Name == "traefik" && path == "/letsencrypt" {
			continue
		}
		return false
	}
	return true
}

// Strip the registry proposal when comparing the actual running services.
func (u Upgrade) installed() Upgrade {
	u.Services = slices.Clone(u.Services)
	for i := range u.Services {
		u.Services[i].Target = ""
		u.Services[i].Proposed = candidate{}
	}
	u.Backup = recovery.VerifiedBackup{}
	u.Impact = plan.Impact{}
	return u
}

// Verify the intended component and require *all* other identities and
// settings to stay put. A Traefik rollback can recreate the old image
// under a new container ID. An Agent rollback must restore its original ID.
func verified(before, after Upgrade, index int, c upgradeService, outcome string) bool {
	if len(before.Services) != len(after.Services) {
		return false
	}
	want := before.installed()
	expected := &want.Services[index]
	got := after.Services[index]
	if expected.StartedAt == "" || got.StartedAt == "" {
		return false
	}
	// A replacement or rollback can start the affected service again.
	// All other services must retain their original start times.
	expected.StartedAt = got.StartedAt
	switch outcome {
	case "changed":
		if got.ContainerID == expected.ContainerID || !plan.ValidID.MatchString(got.ContainerID) {
			return false
		}
		if c.imageCurrent() {
			if got.ImageID != c.ImageID || got.Manifest != c.Manifest {
				return false
			}
		} else if got.ImageID != c.Proposed.Config && got.ImageID != c.Proposed.Manifest || got.Manifest != "" && got.Manifest != c.Proposed.Manifest {
			return false
		}
		if d := c.Definition; d != nil {
			expected.ConfigHash, expected.FileHash, expected.Definition = d.ConfigHash, d.Hash, nil
			if d.Logo != nil {
				want.Logo, want.LogoDigest = true, sum(d.Logo)
			}
		}
		expected.ContainerID, expected.ImageID, expected.Manifest, expected.Current = got.ContainerID, got.ImageID, got.Manifest, c.Target
		if c.Name == "portainer" {
			want.Server.Version = c.Target
		}
		if c.Name == "agent" {
			expected.Reference = "portainer/agent:" + c.Target
		}
	case "restored":
		if c.Name == "portainer" || c.Definition != nil {
			return false
		}
		if c.Name == "traefik" {
			expected.ContainerID = got.ContainerID
		}
	default:
		return false
	}
	return plan.Digest(want) == plan.Digest(after)
}

func (u Upgrade) prepare(ctx context.Context, lock *os.File) error {
	s, err := lockedSnapshot(ctx, lock)
	if err != nil {
		return stopped
	}
	before, err := readInstallation(ctx, s)
	if err != nil || plan.Digest(before) != plan.Digest(u.installed()) {
		return stopped
	}
	downloads := false
	for _, service := range u.Services {
		if !service.imageCurrent() {
			downloads = true
			if err := service.fetch(ctx, u.Arch); err != nil {
				return err
			}
		}
	}
	// Downloads can take minutes. Re-resolve every tag and read the
	// encrypted snapshot again while holding both locks, before any restart.
	check := recovery.BeforeRestart
	if downloads {
		check = recovery.AfterDownloads
		progress.Step(ctx, "Checking downloaded images before restarting services")
	} else {
		progress.Step(ctx, "Rechecking the live project and unchanged images before replacing Compose settings")
	}
	s, err = lockedSnapshot(ctx, lock)
	if err != nil {
		return stopped
	}
	fresh, err := readInstallation(ctx, s)
	if err != nil {
		return stopped
	}
	if err := fresh.review(ctx, s, registry{manifest: inspectManifest, tags: publicTags}, check.VerifyForUpgrade); err != nil {
		if u.Impact.BackupRequired {
			return progress.Failure("Could not reconfirm the reviewed images and Portainer backup. Preserve the receipt and snapshot. No service replacement started")
		}
		return stopped
	}
	if plan.Digest(fresh) != plan.Digest(u) || !held(lock) {
		return stopped
	}
	ready, err := fresh.policy(ctx, lock, "prepared")
	if err != nil || ready != "ready" {
		return progress.Failure("Local images, tags or running services changed after review. Check the managed image tags and service health. No replacement started")
	}
	for _, c := range fresh.Services {
		if ctx.Err() != nil || !held(lock) {
			return stopped
		}
		if err := c.retain(); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (u Upgrade) Apply(ctx context.Context) error {
	results := make([]Result, len(u.Services))
	for i, service := range u.Services {
		results[i] = Result{Component: service.Name, Status: "skipped"}
	}
	if report, ok := ctx.Value(resultsKey{}).(func([]Result)); ok {
		defer func() { report(results) }()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 || !ValidResults(results) {
		return stopped
	}
	if len(u.Impact.Restarts) == 0 {
		// A verification-only plan does not need a new maintenance directory.
		s, err := discovery.Collect(ctx)
		if err != nil {
			return err
		}
		fresh, err := PlanUpgrade(ctx, s)
		if err != nil || plan.Digest(fresh) != plan.Digest(u) {
			return stopped
		}
		for i := range results {
			results[i] = u.Services[i].result("current")
		}
		return nil
	}
	lock, err := lockUpgrade(u.Scheduled)
	if err != nil {
		return progress.Failure("Maintenance is busy or its lock is unsafe. No service replacement started")
	}
	defer lock.Close()
	if err := u.prepare(ctx, lock); err != nil {
		return err
	}
	return u.run(ctx, results, func(active Upgrade, name string) (string, Upgrade, error) {
		if !held(lock) {
			return "", Upgrade{}, stopped
		}
		outcome, err := active.policy(ctx, lock, name)
		if err != nil {
			return "", Upgrade{}, err
		}
		s, err := lockedSnapshot(ctx, lock)
		if err != nil {
			return "", Upgrade{}, err
		}
		state, err := readInstallation(ctx, s)
		return outcome, state, err
	})
}

func (u Upgrade) run(ctx context.Context, results []Result, change func(Upgrade, string) (string, Upgrade, error)) error {
	before := u.installed()
	for i, c := range u.Services {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Name == "agent" && c.Target != before.Server.Version {
			return stopped
		}
		if c.current() {
			results[i] = c.result("current")
			continue
		}
		if c.Name == "portainer" && (u.Backup.Digest == "" || !time.Now().Before(u.Backup.Expires)) {
			return expiredBackup
		}
		progress.Step(ctx, "Replacing and checking "+c.label()+" on "+u.Host)
		// Recheck each completed service by its verified running identity,
		// including a newly migrated Server before replacing its local Agent.
		active := u
		active.Server = before.Server
		active.Logo, active.LogoDigest = before.Logo, before.LogoDigest
		active.Services = slices.Clone(u.Services)
		copy(active.Services[:i], before.Services[:i])
		outcome, after, err := change(active, c.Name)
		// The helper can stop during its final probes or journal write.
		// Keep the step skipped only after independently confirming the host.
		if err == nil && c.Name == "portainer" && outcome == "backup-expired" && plan.Digest(after) == plan.Digest(before) {
			return expiredBackup
		}
		if err != nil || !verified(before, after, i, c, outcome) {
			// An earlier service may have restarted during this step. Keep
			// its verified image result without promising continued uptime.
			for j := range i {
				if results[j].Status == "current" {
					results[j].Restart = before.Services[j].restartSinceCheck(after, j)
				}
			}
			results[i] = c.result("unconfirmed")
			message := "Could not confirm " + c.label() + ". Later steps stopped. Preserve the maintenance journal and previous images."
			if c.Definition != nil {
				message += " Keep the current project and compare the previous file in " + composeHistory + " before recovery."
			}
			if u.Impact.BackupRequired {
				message += " Keep the Portainer backup. Never downgrade a migrated database."
			}
			return progress.Failure(message)
		}
		results[i] = c.result(outcome)
		if outcome == "restored" {
			results[i].Restart = c.restartSinceCheck(after, i)
			return progress.Failure(c.label() + " returned to the original image. Later steps stopped. Review the earlier changes and service health")
		}
		before = after
	}
	return nil
}
