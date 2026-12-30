//go:build linux

package state

import (
	"errors"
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

// Both readers and writers require the same root-owned regular file.
// Check before opening (especially FIFOs), then confirm the locked inode.
func safeLock(fi os.FileInfo) bool { return fi.Mode() == 0600 && owned(fi) }

func currentLock(f *os.File) bool {
	fi, err := os.Lstat(lockPath)
	if f == nil {
		return errors.Is(err, os.ErrNotExist)
	}
	locked, statErr := f.Stat()
	return err == nil && statErr == nil && safeLock(fi) && os.SameFile(fi, locked)
}

// Call only after checking the private state directory. A first-time
// reader gets no descriptor and must check again after its snapshot.
func openLock(exclusive bool) (*os.File, error) {
	flags, mode := os.O_RDONLY, syscall.LOCK_SH
	if exclusive {
		flags, mode = os.O_RDWR, syscall.LOCK_EX
	}
	fi, err := os.Lstat(lockPath)
	if errors.Is(err, os.ErrNotExist) {
		if !exclusive {
			return nil, nil
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil || !safeLock(fi) {
		return nil, ErrUnsafeLock
	}
	f, err := os.OpenFile(lockPath, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, ErrUnsafeLock
	}
	if flags&os.O_CREATE != 0 && f.Chmod(0600) != nil {
		f.Close()
		return nil, ErrUnsafeLock
	}
	if err = syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil || !currentLock(f) {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another Stacksmith operation is in progress")
		}
		return nil, ErrUnsafeLock
	}
	return f, nil
}

func Lock() (func(), error) {
	if err := PrivateDir(Home); err != nil {
		return nil, err
	}
	f, err := openLock(true)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

// ReadLocked takes a shared lock without creating state, including on a
// host where nobody has staged work yet. Discard a first read if a writer
// created the lock in the meantime.
func ReadLocked(read func()) error {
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
	f, err := openLock(false)
	if err != nil {
		return err
	}
	if f != nil {
		defer f.Close()
	}
	read()
	after, err := os.Lstat(Home)
	sameHome := home == nil && errors.Is(err, os.ErrNotExist) ||
		home != nil && err == nil && os.SameFile(home, after) && CheckPrivateDir(Home) == nil
	if !sameHome || !currentLock(f) {
		return errors.New("private state changed during inspection")
	}
	return nil
}
