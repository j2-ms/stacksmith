package recovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

// ErrBackupRequired allows the local interactive upgrade to offer a separate
// backup only when evidence is missing or an intact receipt has expired.
var ErrBackupRequired = errors.New("A new Portainer backup is required")

var errReceipt = errors.New("Could not verify the Portainer backup receipts. Preserve the private records and compare latest.json with the saved snapshot receipt before continuing.")

// A missing latest.json next to an earlier receipt or an interrupted write
// is unresolved evidence. Do not offer to replace it as a first backup.
func latest() (receipt, error) {
	const dir = private + "/portainer"
	for _, path := range []string{private, dir} {
		if err := state.CheckPrivateDir(path); errors.Is(err, os.ErrNotExist) {
			return receipt{}, nil
		} else if err != nil {
			return receipt{}, errReceipt
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return receipt{}, errReceipt
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	r, err := pendingReceipt(server)
	return confirmReceipt(r, err, names, func(name string) (receipt, error) {
		var saved receipt
		err := readJSON(dir+"/"+name, &saved)
		return saved, err
	})
}

func confirmReceipt(r receipt, readErr error, files []string, read func(string) (receipt, error)) (receipt, error) {
	for _, name := range files {
		if strings.HasPrefix(name, ".") || readErr != nil && strings.HasSuffix(name, ".json") {
			return receipt{}, errReceipt
		}
	}
	if errors.Is(readErr, os.ErrNotExist) {
		return receipt{}, nil
	}
	if readErr != nil {
		return receipt{}, errReceipt
	}
	saved, err := read(r.Snapshot + ".json")
	if err != nil || saved != r {
		return receipt{}, errReceipt
	}
	return r, nil
}

func previousReceipt() (string, error) {
	r, err := latest()
	if err != nil || r.Snapshot == "" {
		return "", err
	}
	return plan.Digest(r), nil
}

// VerifiedBackup binds the readback, route and deadline to the upgrade.
// The snapshot ID is public only to the operator reviewing this plan.
type VerifiedBackup struct {
	Digest, Snapshot, Origin, Listener string
	Expires                            time.Time
}

// The same encrypted archive must be checked independently at every gate.
// Tell a returning operator why we're reading it again.
type BackupCheck int

const (
	ForReview BackupCheck = iota
	AfterApproval
	AfterDownloads
	BeforeRestart
	BeforeUpdater
)

func (check BackupCheck) message() string {
	switch check {
	case AfterApproval:
		return "Rechecking the Portainer backup against the approved Server change"
	case AfterDownloads:
		return "Checking the Portainer backup again after image downloads, before restarting the Server"
	case BeforeRestart:
		return "Checking the Portainer backup again before restarting the Server with the new settings"
	case BeforeUpdater:
		return "Final backup check before starting the Portainer Server updater"
	default:
		return "Reading the encrypted Portainer backup to check it matches the running Server for this review"
	}
}

// VerifyServerBackup keeps the narrow update-server action on its original
// service-only path. It uses the same gate as a one-time local upgrade.
func (check BackupCheck) VerifyServerBackup(ctx context.Context, imageID string) (VerifiedBackup, error) {
	s, err := discovery.Collect(ctx)
	if err != nil {
		return VerifiedBackup{}, err
	}
	endpoint, err := ObserveServer(ctx, s)
	if err != nil {
		return VerifiedBackup{}, err
	}
	return check.VerifyForUpgrade(ctx, s, endpoint, imageID)
}

// VerifyForUpgrade never writes the repository, replaces a receipt or sends
// an API key. Confirm the administration route even for a reusable backup.
func (check BackupCheck) VerifyForUpgrade(ctx context.Context, s discovery.Snapshot, endpoint Server, imageID string) (VerifiedBackup, error) {
	if err := ctx.Err(); err != nil {
		return VerifiedBackup{}, err
	}
	progress.Report(ctx, "Checking the Portainer administration route and backup settings")
	cfg, err := readSettings(server)
	if err != nil {
		return VerifiedBackup{}, errors.New("Check /etc/stacksmith/recovery/portainer.json, the mounted restic repository and its private password before upgrading Portainer.")
	}
	origin, err := cfg.source(server)
	if err != nil {
		return VerifiedBackup{}, err
	}
	admin, err := localAdministration(ctx, s, endpoint, origin)
	if err != nil {
		return VerifiedBackup{}, err
	}
	r, err := latest()
	if err != nil {
		return VerifiedBackup{}, err
	}
	proof, err := checkBackup(r, s, admin, imageID, time.Now, func() (string, error) {
		progress.Report(ctx, check.message())
		defer progress.Wait(ctx, check.message())()
		return (repository{root: cfg.Repository, target: server}).verify(ctx, r.Snapshot, io.Discard)
	})
	if ctx.Err() != nil {
		return VerifiedBackup{}, ctx.Err()
	}
	if current, err := latest(); err != nil || current != r {
		return VerifiedBackup{}, errReceipt
	}
	if err != nil {
		return VerifiedBackup{}, err
	}
	proof.Digest = plan.Digest([]any{r, cfg, admin})
	return proof, nil
}

func checkBackup(r receipt, s discovery.Snapshot, a administration, imageID string, now func() time.Time, readback func() (string, error)) (VerifiedBackup, error) {
	if r.Snapshot == "" {
		return VerifiedBackup{}, fmt.Errorf("No Portainer backup receipt was found. %w before replacing the Server.", ErrBackupRequired)
	}
	// The same container may host a restored or reinitialized database.
	// A pre-v0.5 receipt can still identify a snapshot for recovery, but
	// cannot prove which Server it came from.
	if r.InstanceID == "" {
		return VerifiedBackup{}, errors.New("The backup receipt has no Portainer Server instance ID. Keep the receipt and snapshot. Confirm the running Server and review a separate Portainer backup before upgrading.")
	}
	// A stale but otherwise trustworthy receipt can be refreshed. A foreign,
	// future-dated or damaged one needs separate investigation first.
	if r.Created.IsZero() || r.Created.After(now()) || !matching(r, s, imageID, a.Origin, r.Created) ||
		r.Version != a.Server.Version || r.InstanceID != a.Server.InstanceID {
		return VerifiedBackup{}, errors.New("The Portainer backup does not match this host, running Server or clock. Preserve the evidence. Confirm the Server identity, container, image and time before planning a separate backup.")
	}
	checksum, err := readback()
	if err != nil || checksum != r.Checksum {
		return VerifiedBackup{}, errors.New("Portainer backup verification failed. Preserve the receipt and snapshot. Check restic access, the archive contents and the recorded checksum.")
	}
	checked := now()
	if checked.Before(r.Created) {
		return VerifiedBackup{}, errors.New("The Server clock changed. Check the backup time before proceeding.")
	}
	if !recent(r.Created, checked) {
		return VerifiedBackup{}, fmt.Errorf("The matching Portainer backup is at least 24 hours old. %w before replacing the Server.", ErrBackupRequired)
	}
	return VerifiedBackup{Snapshot: r.Snapshot, Origin: a.Origin, Listener: a.Listener, Expires: r.Created.Add(24 * time.Hour)}, nil
}
