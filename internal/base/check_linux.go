//go:build linux

package base

import (
	"net/netip"
	"os"
	"syscall"
)

// Ask the kernel about this exact endpoint, including wildcard and dual-stack
// listeners. Match Go's TCP listener reuse option so TIME_WAIT alone does not
// look like an active service. Never listen, accept or connect to a process.
func probeTCP(ip netip.Addr, port int) error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, syscall.IPPROTO_TCP)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	return syscall.Bind(fd, &syscall.SockaddrInet4{Addr: ip.As4(), Port: port})
}

func trustedFile(fi os.FileInfo) bool {
	return fi.Mode().IsRegular() && fi.Mode().Perm()&0022 == 0 && fi.Sys().(*syscall.Stat_t).Uid == 0
}
func trustedSocket(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSocket != 0 && fi.Mode().Perm() == 0600 && fi.Sys().(*syscall.Stat_t).Uid == 0
}
