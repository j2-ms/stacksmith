package catalog

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const readFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func validateBase(base string) error {
	// No existing ancestor may be replaceable by a different account.
	// A sticky temporary parent may contain an already-owned private subtree.
	dir := "/"
	for _, part := range strings.Split(strings.TrimPrefix(base, "/"), "/") {
		parent := dir
		dir = filepath.Join(parent, part)
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			ancestor, err := os.Lstat(parent)
			if err != nil {
				return err
			}
			if ancestor.Mode().Perm()&0022 != 0 {
				return fmt.Errorf("use a private parent for %s", dir)
			}
			return nil
		}
		if err != nil {
			return err
		}
		uid := int(info.Sys().(*syscall.Stat_t).Uid)
		if !info.IsDir() || uid != 0 && uid != os.Geteuid() ||
			info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0 ||
			dir == base && (info.Mode().Perm() != 0700 || uid != os.Geteuid()) {
			return fmt.Errorf("unsafe ownership, permissions or link in %s", dir)
		}
	}
	return nil
}

func checkDirectory(path string, uid, gid int) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || int(stat.Uid) != uid || (gid >= 0 && int(stat.Gid) != gid) {
		return fmt.Errorf("unexpected directory type, owner or permissions for %s", path)
	}
	return nil
}

func verifyFiles(p Preparation, m descriptor) error {
	if err := checkDirectory(filepath.Dir(p.Handoff), os.Geteuid(), -1); err != nil {
		return err
	}
	for i, d := range m.Directories {
		if err := checkDirectory(p.Directories[i], d.UID, d.GID); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(p.Handoff, os.O_RDONLY|readFlags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("private handoff missing. Preserve existing credentials and volumes")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || stat.Nlink != 1 || int(stat.Uid) != os.Geteuid() {
		return errors.New("unsafe handoff type, mode, links or owner")
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 || !validHandoff(data, p, m) {
		return errors.New("private handoff does not match the manifest")
	}
	return nil
}

func createFiles(p Preparation, m descriptor) error {
	for _, d := range m.Directories {
		if os.Geteuid() != 0 && (d.UID != os.Geteuid() || d.GID != os.Getegid()) {
			return errors.New("assigned directory ownership requires root or the declared UID and GID")
		}
	}
	if err := validateBase(p.Base); err != nil {
		return err
	}
	if err := os.MkdirAll(p.Base, 0700); err != nil {
		return err
	}
	if err := validateBase(p.Base); err != nil {
		return err
	}
	// A new service directory is an exclusive reservation. Never auto-remove
	// or retry a partially prepared directory. The operator must review it.
	dir := filepath.Dir(p.Handoff)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for i, d := range m.Directories {
		path := p.Directories[i]
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
		if err := os.Chown(path, d.UID, d.GID); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(p.Handoff, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(handoff(p, m))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	for _, path := range []string{dir, p.Base} {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		err = file.Sync()
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
