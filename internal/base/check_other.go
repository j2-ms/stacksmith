//go:build !linux

package base

import (
	"net/netip"
	"os"
)

func probeTCP(netip.Addr, int) error { return os.ErrInvalid }
func trustedFile(os.FileInfo) bool   { return false }
func trustedSocket(os.FileInfo) bool { return false }
