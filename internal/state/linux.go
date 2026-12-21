//go:build linux

package state

import (
	"fmt"
	"os"
	"syscall"
)

func owned(fi os.FileInfo) bool { return fi.Sys().(*syscall.Stat_t).Uid == 0 }
func syncDir(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func Lock() (func(), error) {
	if err := PrivateDir(Home); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(Home+"/lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another Stacksmith operation is in progress: %w", err)
	}
	return func() { f.Close() }, nil
}
