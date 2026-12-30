//go:build linux

package maintenance

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/state"
)

var termSignal = os.Signal(syscall.SIGTERM)

func isolateUpdater(cmd *exec.Cmd) {
	// Only Go receives terminal Ctrl-C. Cancel sends one SIGTERM, which
	// the updater converts to an exception inside the transaction.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Allow Compose (up to six minutes per command) and health checks.
	cmd.WaitDelay = 15 * time.Minute
}

func rootOwned(fi os.FileInfo) bool { return fi.Sys().(*syscall.Stat_t).Uid == 0 }

func openMaintenanceLock(create bool) (*os.File, error) {
	flags := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	info, err := os.Lstat(lockPath)
	if create && errors.Is(err, os.ErrNotExist) {
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil || info.Mode() != 0600 || state.CheckPath(lockPath, true) != nil {
		return nil, errBusy
	}
	f, err := os.OpenFile(lockPath, flags, 0600)
	if err != nil {
		return nil, errBusy
	}
	if flags&os.O_CREATE != 0 && f.Chmod(0600) != nil || syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || !held(f) {
		f.Close()
		return nil, errBusy
	}
	return f, nil
}
