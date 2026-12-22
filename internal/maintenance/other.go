//go:build !linux

package maintenance

import (
	"os"
	"os/exec"
)

var termSignal = os.Kill

func isolateUpdater(*exec.Cmd) {}

func rootOwned(os.FileInfo) bool { return false }
