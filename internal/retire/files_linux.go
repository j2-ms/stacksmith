package retire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

var errFiles = errors.New("Cannot verify the owner, complete inventory or private permissions. Stop and check Stacksmith files, recovery copies and any unfinished writes with their owners.")

// Bind each file to its protected parent, inode, change time and contents.
// Directories are only removed when empty. Their timestamps change while
// removing their reviewed children, but their device and inode must not.
func identify(ctx context.Context, name, class string, directory bool) (file, error) {
	var result file
	if !filepath.IsAbs(name) || name != filepath.Clean(name) || state.CheckPath(filepath.Dir(name), false) != nil {
		return result, errFiles
	}
	fi, err := os.Lstat(name)
	if err != nil || fi.Mode().Perm()&0022 != 0 || fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return result, errFiles
	}
	stat := fi.Sys().(*syscall.Stat_t)
	if stat.Uid != 0 || fi.IsDir() != directory {
		return result, errFiles
	}
	result = file{Path: name, Class: class, Device: uint64(stat.Dev), Inode: stat.Ino, Directory: directory}
	if directory {
		return result, nil
	}
	if !fi.Mode().IsRegular() || stat.Nlink != 1 ||
		class != executable && class != "unit" && class != "observer" && fi.Mode().Perm()&0077 != 0 {
		return file{}, errFiles
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return file{}, errFiles
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, fi) {
		return file{}, errFiles
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return file{}, err
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return file{}, errFiles
		}
	}
	after, err := os.Lstat(name)
	if err != nil || !os.SameFile(fi, after) || stat.Ctim != after.Sys().(*syscall.Stat_t).Ctim {
		return file{}, errDrift
	}
	result.Changed = stat.Ctim.Nano()
	result.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return result, nil
}

func (f file) current(ctx context.Context) bool {
	now, err := identify(ctx, f.Path, f.Class, f.Directory)
	return err == nil && now == f
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func syncRemoval(path string) error {
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	if parent.Sync() != nil || !absent(path) {
		return errDrift
	}
	return nil
}

func (f file) remove(ctx context.Context) error {
	if !f.current(ctx) || ctx.Err() != nil {
		return errDrift
	}
	var err error
	if f.Directory {
		err = syscall.Rmdir(f.Path)
	} else {
		err = syscall.Unlink(f.Path)
	}
	if err != nil {
		return errFiles
	}
	return syncRemoval(f.Path)
}

func (c *Change) inventory(ctx context.Context, current string) error {
	if c.Target != "purge" {
		return nil
	}
	for _, root := range []string{settings, maintenanceDir, state.Home} {
		if absent(root) {
			continue
		}
		if state.CheckPath(root, false) != nil || root != settings && state.CheckPrivateDir(root) != nil {
			return errFiles
		}
		if root == maintenanceDir {
			dir, err := identify(ctx, root, scheduler, true)
			if err != nil {
				return err
			}
			c.Maintenance = append(c.Maintenance, dir)
		}
		if _, err := c.collect(ctx, root, "", current); err != nil {
			return err
		}
	}
	if err := c.executables(ctx); err != nil {
		return err
	}
	if !absent("/srv/iron-proxy") {
		c.Retained = append(c.Retained, "Iron Proxy files and trust anchors at /srv/iron-proxy. Review with the application owner before revoking trust.")
	}
	if !absent("/run/stacksmith-observer") {
		entries, err := os.ReadDir("/run/stacksmith-observer")
		if err != nil || len(entries) > 1 || len(entries) == 1 && entries[0].Name() != "health.json" {
			return errFiles
		}
		c.Retained = append(c.Retained, "The observer group and its private runtime directory. Revoke external readers separately.")
	}
	if !absent("/run/stacksmith-observer/health.json") {
		f, err := identify(ctx, "/run/stacksmith-observer/health.json", "observer", false)
		if err != nil || !c.Record.Observer {
			return errFiles
		}
		body, err := os.ReadFile(f.Path)
		var brief discovery.Brief
		if err != nil || json.Unmarshal(body, &brief) != nil {
			return errFiles
		}
		if _, ok := discovery.ReadBrief(body, brief.Role, 2); !ok {
			return errFiles
		}
		c.Files = append(c.Files, f)
	}
	slices.SortFunc(c.Files, func(a, b file) int {
		if a.Directory != b.Directory {
			if a.Directory {
				return 1
			}
			return -1
		}
		if a.Directory {
			return strings.Compare(b.Path, a.Path)
		}
		if a.Class != b.Class {
			return strings.Compare(a.Class, b.Class)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return ctx.Err()
}

func (c *Change) collect(ctx context.Context, root, rel, current string) (bool, error) {
	parent := filepath.Join(root, rel)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false, errFiles
	}
	keep := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		name := entry.Name()
		next := filepath.Join(rel, name)
		full := filepath.Join(root, next)
		// The operator supplies these files and can use them to manage
		// other hosts. Bind them to the review but never schedule deletion.
		if root == settings && rel == "" && slices.Contains([]string{"rollout.json", "rollout-key", "fleet.yml"}, name) {
			f, err := identify(ctx, full, "fleet coordinator", false)
			if err != nil {
				return false, err
			}
			c.Coordinator = append(c.Coordinator, f)
			keep = true
			continue
		}
		if root == state.Home {
			switch next {
			case "lock":
				if _, err := emptyLock(ctx, full); err != nil {
					return false, err
				}
				continue
			case "operations.jsonl":
				// The controller owns the lock and checks the exact journal
				// again before removing the remaining records last.
				if _, err := identify(ctx, full, history, false); err != nil {
					return false, err
				}
				continue
			case "plans":
				if state.CheckPrivateDir(full) != nil {
					return false, errFiles
				}
				if _, err := c.collect(ctx, root, next, current); err != nil {
					return false, err
				}
				continue
			}
			if rel == "plans" && current != "" && (name == current+".json" || name == current+".used") {
				continue
			}
			if rel == "services" && !slices.Contains(c.evidence.Apps, name) {
				if !keep {
					c.Retained = append(c.Retained, "Unmanaged files and directories under "+parent+". Review them with the application owners.")
				}
				keep = true
				continue
			}
			if strings.HasPrefix(rel, "services/") && name != "secrets.env" {
				if !keep {
					c.Retained = append(c.Retained, "Application files under "+parent+". Ask the app owner about separate retention.")
				}
				keep = true
				continue // never descend into live application data
			}
			if rel == "cli-recovery" && strings.HasSuffix(name, ".restoring") &&
				absent(strings.TrimSuffix(full, ".restoring")+".restored") {
				return false, errors.New("Offline restoration may be unfinished. Check the saved CLI copies and restore records before erasing evidence.")
			}
		}
		if root == maintenanceDir && next == "lock" {
			lock, err := emptyLock(ctx, full)
			if err != nil {
				return false, errFiles
			}
			c.Maintenance = append(c.Maintenance, lock)
			continue
		}
		class := c.evidence.classify(root, next, entry.IsDir())
		if class == "" {
			return false, fmt.Errorf("%w Check the contents of %s.", errFiles, parent)
		}
		f, err := identify(ctx, full, class, entry.IsDir())
		if err != nil {
			return false, err
		}
		if !f.Directory && !c.evidence.recognized(f, root, next) {
			return false, errFiles
		}
		if entry.IsDir() {
			childKept, err := c.collect(ctx, root, next, current)
			if err != nil {
				return false, err
			}
			if childKept {
				keep = true
				continue
			}
		}
		c.Files = append(c.Files, f)
	}
	return keep, nil
}

func emptyLock(ctx context.Context, name string) (file, error) {
	lock, err := identify(ctx, name, scheduler, false)
	if err != nil || lock.Digest != fmt.Sprintf("%x", sha256.Sum256(nil)) {
		return file{}, errFiles
	}
	return lock, nil
}

// Extra evidence for archives and handoffs. Do not treat a filename or
// the presence of other Stacksmith records as ownership of arbitrary data.
func (e Evidence) recognized(f file, root, rel string) bool {
	parts := strings.Split(rel, "/")
	if root == settings && parts[0] == "recovery" {
		app, _, _ := strings.Cut(parts[1], ".")
		data, err := state.Read(settings + "/recovery/" + app + ".json")
		var cfg struct{ Repository string }
		return err == nil && json.Unmarshal(data, &cfg) == nil && filepath.IsAbs(cfg.Repository) && filepath.Clean(cfg.Repository) == cfg.Repository && cfg.Repository != "/"
	}
	if root != state.Home {
		return true
	}
	switch parts[0] {
	case "compose":
		return f.Digest == parts[1]
	case "recovery":
		var evidence struct {
			Host, Operation, Action, Target, Snapshot, Stage, SHA256, Checksum, ReceiptDigest string
		}
		if len(parts) == 4 && parts[2] != "attempts" {
			data, err := state.Read(filepath.Join(filepath.Dir(f.Path), "VERIFIED.json"))
			return err == nil && json.Unmarshal(data, &evidence) == nil && evidence.Target == parts[1] && plan.ValidID.MatchString(evidence.Snapshot) &&
				strings.HasPrefix(parts[2], "restore-"+evidence.Snapshot[:12]+"-") && plan.ValidID.MatchString(evidence.SHA256) &&
				(parts[3] == "VERIFIED.json" || f.Digest == evidence.SHA256)
		}
		data, err := state.Read(f.Path)
		if err != nil || json.Unmarshal(data, &evidence) != nil || evidence.Host != e.Host || evidence.Target != parts[1] || !plan.ValidID.MatchString(evidence.Snapshot) {
			return false
		}
		if len(parts) == 4 {
			request, ok := e.Recovery[evidence.Operation]
			return ok && request.Action == evidence.Action && request.Target == evidence.Target && parts[3] == evidence.Operation+".json" &&
				(evidence.Action == "backup" && plan.ValidID.MatchString(evidence.ReceiptDigest) ||
					(evidence.Action == "restore" || evidence.Action == "recover") && restoreDir.MatchString(evidence.Stage) &&
						strings.HasPrefix(evidence.Stage, "restore-"+evidence.Snapshot[:12]+"-"))
		}
		return plan.ValidID.MatchString(evidence.Checksum) && (parts[2] == "latest.json" || parts[2] == evidence.Snapshot+".json")
	}
	return true
}

func (c *Change) executables(ctx context.Context) error {
	helper, err := cliupdate.InspectRecoveryTool()
	if err != nil {
		return err
	}
	dir := filepath.Dir(cliupdate.InstalledPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errFiles
	}
	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(dir, name)
		var digest string
		switch {
		case name == "stacksmith-recover":
			digest = helper
		case strings.HasPrefix(name, "stacksmith-recover.previous-"):
			digest = strings.TrimPrefix(name, "stacksmith-recover.previous-")
			if !cliupdate.KnownRecoveryTool(digest) {
				return errFiles
			}
		case strings.HasPrefix(name, "stacksmith.previous-"):
			digest = strings.TrimPrefix(name, "stacksmith.previous-")
			if !slices.Contains(c.evidence.Previous, full) {
				return errFiles
			}
		case strings.HasPrefix(name, ".stacksmith-update-") || strings.HasPrefix(name, ".recovery-"):
			return errors.New("A previous CLI update or recovery may be incomplete. Inspect the protected executables before erasing anything.")
		default:
			continue
		}
		f, err := identify(ctx, full, executable, false)
		if err != nil || !plan.ValidID.MatchString(digest) || f.Digest != digest {
			return errFiles
		}
		c.Files = append(c.Files, f)
	}
	return nil
}

func (c Change) removeFiles(ctx context.Context) error {
	for _, f := range c.Files {
		if f.Class == history || f.Class == reviews || f.Class == executable {
			continue
		}
		if err := f.remove(ctx); err != nil {
			return progress.Failure("Check remaining " + f.Class + " before any further change.")
		}
	}
	return nil
}

// A purge cannot append a local success receipt after erasing the journal.
// Keep the start record and current decision through the CLI unlink. An
// interruption can leave evidence, never a local claim of completion.
func (c Change) Finish(ctx context.Context, id string, prior, start []byte) error {
	if c.Target != "purge" || !plan.ValidID.MatchString(id) || !absent(cliupdate.InstalledPath) || len(start) == 0 {
		return errDrift
	}
	progress.Step(ctx, "Checking the remaining recovery records before erasing local history")
	const journal = state.Home + "/operations.jsonl"
	decision := state.Home + "/plans/" + id
	var saved plan.Plan
	data, err := state.Read(decision + ".json")
	if err != nil || json.Unmarshal(data, &saved) != nil || !saved.Matches(id) || saved.Request.Target != "purge" || !c.Record.Matches(saved) {
		return errDrift
	}
	marker, err := state.Read(decision + ".used")
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, marker) != nil || !bytes.Equal(compact.Bytes(), start) {
		return errDrift
	}
	var last []file
	for _, name := range []string{decision + ".used", decision + ".json", journal} {
		f, err := identify(ctx, name, history, false)
		if err != nil {
			return err
		}
		last = append(last, f)
	}
	if err := checkJournal(journal, prior, append(start, '\n')); err != nil {
		return err
	}
	remaining := Change{Target: c.Target, evidence: c.evidence, Record: c.Record}
	if err := remaining.inventory(ctx, id); err != nil {
		return err
	}
	expected := slices.DeleteFunc(slices.Clone(c.Files), func(f file) bool {
		return f.Class != history && f.Class != reviews && f.Class != executable
	})
	if !slices.Equal(remaining.Files, expected) || !slices.Equal(remaining.Coordinator, c.Coordinator) || len(remaining.Maintenance) != 0 {
		return errDrift
	}
	for _, f := range append(expected, last...) {
		if err := f.remove(ctx); err != nil {
			return err
		}
	}
	for _, f := range c.Files {
		if !absent(f.Path) {
			return errDrift
		}
	}
	return nil
}

func checkJournal(name string, prior, start []byte) error {
	f, err := state.OpenPrivate(name)
	if err != nil {
		return errFiles
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() < int64(len(start)) {
		return errDrift
	}
	h := sha256.New()
	if _, err := io.CopyN(h, f, fi.Size()-int64(len(start))); err != nil || !bytes.Equal(h.Sum(nil), prior) {
		return errDrift
	}
	tail, err := io.ReadAll(io.LimitReader(f, int64(len(start))+1))
	if err != nil || !bytes.Equal(tail, start) {
		return errDrift
	}
	return nil
}
