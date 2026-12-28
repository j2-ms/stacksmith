//go:build linux || darwin

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// The first two fields of winsize are rows and columns on Linux and Darwin.
func terminalSize(f *os.File) (width int, tty, ansi bool) {
	var size [4]uint16
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	return int(size[1]), errno == 0, errno == 0
}
