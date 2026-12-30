// Package state owns only Stacksmith's private metadata. Callers cannot
// redirect privileged writes to user-provided state roots via the CLI.
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const Home = "/var/lib/stacksmith"
const lockPath = Home + "/lock"

var ErrUnsafeLock = errors.New("cannot confirm the private lock. Check that " + lockPath + " is a regular file owned by root with mode 0600")

func CheckPath(path string, file bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("expected a canonical absolute path")
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		fi, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		ok := fi.IsDir() && fi.Mode().Perm()&0022 == 0
		if dir == path && file {
			ok = fi.Mode().IsRegular() && fi.Mode().Perm()&0077 == 0
		}
		if !ok || !owned(fi) {
			return fmt.Errorf("unsafe ownership or permissions on %s", dir)
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// NewPrivateDir requires a vacant path. Set the exact private mode on a
// newly created directory even with a restrictive umask. Never change the
// permissions of a directory that already existed.
func NewPrivateDir(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("invalid directory")
	}
	if err := CheckPath(filepath.Dir(path), false); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0700); err != nil {
		return err
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Chmod(0700); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func PrivateDir(path string) error {
	if err := NewPrivateDir(path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return CheckPrivateDir(path)
}

// CheckPrivateDir checks the same directory contract as PrivateDir without
// creating it on first use.
func CheckPrivateDir(path string) error {
	if err := CheckPath(path, false); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("expected private directory %s", path)
	}
	return nil
}

// OpenPrivate also supports append-only journals, whose total size is
// unbounded. Callers streaming records must bound each record instead.
func OpenPrivate(path string) (*os.File, error) {
	if err := CheckPath(path, true); err != nil {
		return nil, err
	}
	return os.Open(path)
}

func Read(path string) ([]byte, error) {
	f, err := OpenPrivate(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 8<<20+1))
	if len(b) > 8<<20 {
		return nil, errors.New("state file too large")
	}
	return b, err
}

// WriteNew publishes a fully synced file without replacing an existing path.
func WriteNew(path string, data []byte) error {
	return publish(path, data, nil)
}

// ReplaceReviewed is for an explicitly approved correction under the host
// lock. Both the parent and the original file must still be private.
func ReplaceReviewed(path string, before, after []byte) error {
	if len(before) == 0 || len(after) == 0 {
		return errors.New("missing reviewed file contents")
	}
	return publish(path, after, before)
}

func publish(path string, data, before []byte) error {
	dir := filepath.Dir(path)
	if err := CheckPath(dir, false); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if before != nil {
		if err := CheckPrivateDir(dir); err != nil {
			return err
		}
		old, err := Read(path)
		if err != nil || !bytes.Equal(old, before) {
			return errors.New("private file changed since review")
		}
		if err := os.Rename(f.Name(), path); err != nil {
			return err
		}
	} else if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteNew(path, append(b, 10))
}
func Exact(path string, data []byte) error {
	old, err := Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return WriteNew(path, data)
	}
	if err != nil {
		return err
	}
	if string(old) != string(data) {
		return errors.New("existing file differs, refusing to replace " + path)
	}
	return nil
}
func Audit(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := Home + "/operations.jsonl"
	if err := CheckPath(path, true); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.WriteString(strings.TrimSpace(string(b)) + "\n"); err != nil {
		return err
	}
	return f.Sync()
}
