package cliupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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

// Check the installed helper before suggesting an export and again before
// every use. An older client may have installed only the CLI.
func recoveryStatus() (missing bool, err error) {
	unsafe := errors.New("Cannot confirm offline recovery. Have the administrator check /usr/local/bin/stacksmith-recover before updating.")
	if state.CheckPath(filepath.Dir(binary), false) != nil {
		return false, unsafe
	}
	fi, err := os.Lstat(recoveryTool)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || !trustedExecutable(fi) || fi.Size() != int64(len(scripts.Recovery)) {
		return false, unsafe
	}
	digest, err := fileDigest(recoveryTool)
	if err != nil || digest != fmt.Sprintf("%x", sha256.Sum256(scripts.Recovery)) {
		return false, unsafe
	}
	return false, nil
}

// PrepareRecovery runs after approval and revalidation, under the exclusive
// host lock. Earlier installations may still lack the standalone tool. Use
// only this CLI's embedded bytes and refuse to replace an existing file.
func (c *Change) PrepareRecovery(ctx context.Context, id string) error {
	progress.Report(ctx, "Preparing offline recovery before replacement")
	missing, err := recoveryStatus()
	if err != nil || missing != c.needsRecoveryTool {
		return errors.New("The offline recovery tool changed. Check its installation before reviewing another update.")
	}
	if missing {
		if err := installRecovery(ctx); err != nil {
			return errors.New("Cannot install offline recovery. Check Python 3.10 and free space in /usr/local/bin. The CLI is unchanged.")
		}
	}
	c.reviewID = id
	if !c.checkRecovery(ctx, "--arm") {
		return errors.New("Cannot confirm offline recovery. The CLI is unchanged. Have the administrator check stacksmith-recover and the private review on this host.")
	}
	return nil
}

func installRecovery(ctx context.Context) error {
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
	return policy(ctx, work, `exec /bin/bash -p ./stacksmith-recover --install`).Run()
}

// Prove that the exact standalone copy can read the independent record.
// Discard its output here. The operator can run it after a disconnect.
func (c Change) checkRecovery(ctx context.Context, mode string) bool {
	if missing, err := recoveryStatus(); err != nil || missing || !plan.ValidID.MatchString(c.reviewID) {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := policy(check, "/", `exec /usr/local/bin/stacksmith-recover "$1"`, mode)
	cmd.Stdin = strings.NewReader(c.reviewID)
	return cmd.Run() == nil
}
