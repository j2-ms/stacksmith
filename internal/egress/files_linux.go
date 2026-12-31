//go:build linux

package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/j2-ms/stacksmith/internal/state"
)

var fileNames = []string{"ca.crt", "ca.key", "proxy.yaml", "probes.json"}

// Never fill in missing files. A partial installation or a missing trust
// anchor requires operator recovery, not an automatic new CA.
func readFiles(gid int) (map[string][]byte, error) {
	if err := state.CheckPath(root, false); err != nil {
		return nil, err
	}
	f, err := os.Stat(root)
	if err != nil || int(f.Sys().(*syscall.Stat_t).Gid) != gid || f.Mode().Perm() != directoryMode {
		return nil, fmt.Errorf("expected root:%s mode %04o on %s; preserve existing deployments", account, directoryMode, root)
	}
	files := map[string][]byte{}
	for _, name := range fileNames {
		path := filepath.Join(root, name)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != fileMode {
			return nil, fmt.Errorf("expected a private %04o regular file at %s; restore missing files from backup", fileMode, path)
		}
		stat := fi.Sys().(*syscall.Stat_t)
		if stat.Uid != 0 || int(stat.Gid) != gid || stat.Nlink != 1 {
			return nil, errors.New("invalid Iron file ownership or link count")
		}
		file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
		file.Close()
		if err != nil || len(b) == 0 || len(b) > 1<<20 {
			return nil, errors.New("empty, unreadable or oversized Iron configuration")
		}
		files[name] = b
	}
	return files, nil
}

func install(ctx context.Context, gid int) error {
	if err := state.CheckPath(filepath.Dir(root), false); err != nil {
		return err
	}
	cert, key, err := newCA(time.Now())
	if err != nil {
		return err
	}
	files := map[string][]byte{"ca.key": key, "ca.crt": cert, "proxy.yaml": initialPolicy,
		"probes.json": []byte(defaultProbes + "\n")}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Mkdir is exclusive, including against replacement by an existing symlink.
	// Keep the directory closed to the proxy until all files are durable.
	if err = os.Mkdir(root, 0700); err != nil {
		return err
	}
	for _, name := range fileNames {
		path := filepath.Join(root, name)
		if err = state.WriteNew(path, files[name]); err != nil {
			return err
		}
		if err = os.Chown(path, 0, gid); err != nil {
			return err
		}
		if err = os.Chmod(path, fileMode); err != nil {
			return err
		}
	}
	if err = os.Chown(root, 0, gid); err != nil {
		return err
	}
	return os.Chmod(root, directoryMode)
}
