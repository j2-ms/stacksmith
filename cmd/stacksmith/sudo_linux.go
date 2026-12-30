package main

import (
	"os"
	"syscall"

	"github.com/j2-ms/stacksmith/internal/state"
)

// Use only the system program in a protected directory. The system's sudo
// policy decides whether the caller may start this task and how to sign in.
func systemSudo() bool {
	if state.CheckPath("/usr/bin", false) != nil {
		return false
	}
	info, err := os.Lstat("/usr/bin/sudo")
	return err == nil && info.Mode().IsRegular() && info.Mode()&0022 == 0 &&
		info.Mode()&0111 != 0 && info.Sys().(*syscall.Stat_t).Uid == 0
}
