//go:build linux

package maintenance

import (
	"os"
	"syscall"
)

var termSignal = os.Signal(syscall.SIGTERM)

func rootOwned(fi os.FileInfo) bool { return fi.Sys().(*syscall.Stat_t).Uid == 0 }
