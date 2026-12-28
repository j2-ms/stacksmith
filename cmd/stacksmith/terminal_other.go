//go:build !linux && !darwin && !windows

package main

import "os"

func terminalSize(*os.File) (int, bool, bool) { return 0, false, false }
