//go:build !linux

package maintenance

import "os"

var termSignal = os.Kill

func rootOwned(os.FileInfo) bool { return false }
