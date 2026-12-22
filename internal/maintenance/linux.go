//go:build linux

package maintenance

import (
	"os"
	"os/exec"
	"time"
	"syscall"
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
