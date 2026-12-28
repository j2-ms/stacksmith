//go:build linux

package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// ReadLocked takes a shared lock without creating state, including on a
// host where nobody has staged work yet. Discard a first read if a writer
// created the lock in the meantime.
func ReadLocked(read func()) error {
	const path = Home + "/lock"
	if err := CheckPath(filepath.Dir(Home), false); err != nil {
		return err
	}
	if err := CheckPrivateDir(Home); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	home, err := os.Lstat(Home)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	changed := errors.New("private state changed during inspection")
	checkHome := func() error {
		after, err := os.Lstat(Home)
		if home == nil && errors.Is(err, os.ErrNotExist) || home != nil && err == nil && os.SameFile(home, after) {
			return nil
		}
		return changed
	}
	if err := CheckPath(path, true); errors.Is(err, os.ErrNotExist) {
		read()
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return changed
		}
		return checkHome()
	} else if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return err
	}
	read()
	locked, err := f.Stat()
	if err != nil {
		return err
	}
	if after, err := os.Lstat(path); err != nil || !os.SameFile(locked, after) {
		return changed
	}
	return checkHome()
}
