package state

import (
	"crypto/sha256"
	"errors"
	"io"
	"os"
)

// RunningDigest checks for a replaced executable. A running task may outlast an update. On Linux os.Executable can
// still name the live path after its original inode has been unlinked.
func RunningDigest() ([]byte, error) {
	name, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	running, err := f.Stat()
	if err != nil {
		return nil, err
	}
	current, err := os.Stat(name)
	if err != nil || !os.SameFile(current, running) {
		return nil, errors.New("the running CLI was moved or replaced. Check the active version and restart before continuing")
	}
	digest := sha256.New()
	if _, err = io.Copy(digest, f); err != nil {
		return nil, err
	}
	return digest.Sum(nil), nil
}
