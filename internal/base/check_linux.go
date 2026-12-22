//go:build linux

package base

import (
	"os"
	"syscall"
)

func trustedFile(fi os.FileInfo) bool {
	return fi.Mode().IsRegular() && fi.Mode().Perm()&0022 == 0 && fi.Sys().(*syscall.Stat_t).Uid == 0
}
func trustedSocket(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSocket != 0 && fi.Mode().Perm() == 0600 && fi.Sys().(*syscall.Stat_t).Uid == 0
}
