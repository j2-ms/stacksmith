package cliupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"github.com/j2-ms/stacksmith/scripts"
)

const recoveryTool = binary + "-recover"

// InspectRecoveryTool returns the exact trusted digest. Only an absent
// helper yields an empty digest without an error.
func InspectRecoveryTool() (string, error) {
	unsafe := errors.New("Cannot confirm offline recovery. Have the administrator check /usr/local/bin/stacksmith-recover before updating.")
	if state.CheckPath(filepath.Dir(binary), false) != nil {
		return "", unsafe
	}
	fi, err := os.Lstat(recoveryTool)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !trustedExecutable(fi) || fi.Size() > 65536 {
		return "", unsafe
	}
	digest, err := fileDigest(recoveryTool)
	if err != nil || !KnownRecoveryTool(digest) {
		return "", unsafe
	}
	now, err := os.Lstat(recoveryTool)
	if err != nil || !os.SameFile(fi, now) || !trustedExecutable(now) {
		return "", unsafe
	}
	return digest, nil
}

// PrepareRecovery runs after approval and revalidation, under the exclusive
// host lock. Never execute a proposed release's helper. Use the exact copy
// embedded in this updater to install or migrate a reviewed predecessor.
func (c *Change) PrepareRecovery(ctx context.Context, id string) error {
	progress.Report(ctx, "Preparing offline recovery before replacement")
	got, err := InspectRecoveryTool()
	want := embeddedTool()
	if c.needsRecoveryTool {
		want = c.previousTool
	}
	if err != nil || got != want {
		return errors.New("The offline recovery tool changed. Check its installation before reviewing another update.")
	}
	if c.needsRecoveryTool {
		if err := installRecovery(ctx, got); err != nil {
			return errors.New("Cannot confirm offline recovery. The CLI is unchanged. Check the recovery tool, retained copies, Python 3.10 and free space in /usr/local/bin.")
		}
	}
	c.reviewID = id
	if !c.checkRecovery(ctx, "--arm") {
		return errors.New("Cannot confirm offline recovery. The CLI is unchanged. Have the administrator check stacksmith-recover and the private review on this host.")
	}
	return nil
}

func installRecovery(ctx context.Context, before string) error {
	work, err := os.MkdirTemp(state.Home, ".release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	path := filepath.Join(work, "stacksmith-recover")
	if err := state.WriteNew(path, scripts.Recovery); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return policy(ctx, work, `exec /bin/bash -p ./stacksmith-recover --install-reviewed "$1"`, before).Run()
}

// Prove that the exact standalone copy can read the independent record.
// Discard its output here. The operator can run it after a disconnect.
func (c Change) checkRecovery(ctx context.Context, mode string) bool {
	if digest, err := InspectRecoveryTool(); err != nil || digest != embeddedTool() || !plan.ValidID.MatchString(c.reviewID) {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := policy(check, "/", `exec /usr/local/bin/stacksmith-recover "$1"`, mode)
	cmd.Stdin = strings.NewReader(c.reviewID)
	return cmd.Run() == nil
}
