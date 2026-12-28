//go:build !linux

package state

import "os"

func owned(os.FileInfo) bool  { return false }
func syncDir(string) error    { return os.ErrPermission }
func Lock() (func(), error)   { return nil, os.ErrPermission }
func ReadLocked(func()) error { return os.ErrPermission }
