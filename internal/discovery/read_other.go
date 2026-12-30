//go:build !linux

package discovery

import "os"

func rootOwned(os.FileInfo) bool            { return false }
func openReadOnly(string) (*os.File, error) { return nil, errProbe }
func maintenanceLockIdle() bool             { return false }
