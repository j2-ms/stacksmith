package discovery

import (
	"errors"
	"os"
	"syscall"

	"github.com/j2-ms/stacksmith/internal/state"
)

func rootOwned(fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func openReadOnly(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// Only probe a retained lock when the implementation is absent. A manually
// started updater can outlive its unit and script. Never create the lock.
func maintenanceLockIdle() bool {
	path := stateDir + "lock"
	if err := state.CheckPath(path, true); err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	f, err := openReadOnly(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil
}
