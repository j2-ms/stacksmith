//go:build !linux

package base

import "os"

func trustedFile(os.FileInfo) bool   { return false }
func trustedSocket(os.FileInfo) bool { return false }
