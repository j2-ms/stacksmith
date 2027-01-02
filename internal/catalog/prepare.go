package catalog

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/state"
)

// ServiceBase is the Linux CLI's fixed root for managed application files.
const ServiceBase = state.Home + "/services"

// A handoff is also valid as a Compose --env-file. Reject interpolation,
// quoting and line-break characters in the paths that will be written to it.
var dataPath = regexp.MustCompile(`^[a-zA-Z0-9/._-]+$`)

func Plan(roots []string, id, base string) (Preparation, error) {
	return resolve(roots, id, base, true)
}

// Describe reads catalogue metadata alone. Always show the target's Linux
// paths, even when the operator's workstation runs another OS.
func Describe(roots []string, id, base string) (Preparation, error) {
	return resolve(roots, id, base, false)
}

func resolve(roots []string, id, base string, local bool) (Preparation, error) {
	var empty Preparation
	if !slug.MatchString(id) {
		return empty, ErrInvalidID
	}
	if local && (!filepath.IsAbs(base) || base != filepath.Clean(base) || base == filepath.Dir(base) ||
		!dataPath.MatchString(filepath.ToSlash(strings.TrimPrefix(base, filepath.VolumeName(base))))) {
		return empty, errors.New("use a clean absolute service base with simple path components")
	}
	sources, err := Sources(roots, id)
	if err != nil {
		return empty, err
	}
	if len(sources) > 1 {
		return empty, ErrAmbiguous
	}
	p, _, err := describe(sources[0], id, base, local)
	return p, err
}

var (
	ErrAmbiguous    = errors.New("ambiguous service ID; select one catalogue")
	ErrInvalidID    = errors.New("invalid service ID")
	ErrNotFound     = errors.New("service not found in the selected catalogues")
	ErrHostRequired = errors.New("verify managed files on the Linux host. Use --host NAME with that host's --catalog path")
	ErrMissingFiles = errors.New("managed files missing")
)

// Sources locates the same candidates for interactive selection and for
// unambiguous direct commands. No descriptor hooks or secrets are read.
func Sources(roots []string, id string) ([]string, error) {
	if !slug.MatchString(id) {
		return nil, ErrInvalidID
	}
	var matches []string
	for _, root := range roots {
		if err := CheckCheckout(root); err != nil {
			return nil, err
		}
		dir, err := os.Lstat(filepath.Join(root, id))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !dir.IsDir() {
			return nil, errors.New("invalid service directory")
		}
		_, err = os.Lstat(filepath.Join(root, id, "stacksmith.yml"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		matches = append(matches, root)
	}
	if len(matches) == 0 {
		return nil, ErrNotFound
	}
	return matches, nil
}

func inspect(root, id, base string) (Preparation, descriptor, error) {
	return describe(root, id, base, true)
}

func describe(root, id, base string, local bool) (Preparation, descriptor, error) {
	e, m, err := load(root, id)
	if err != nil {
		return Preparation{}, m, err
	}
	p := Preparation{
		Entry: e, Base: base, Inputs: m.Inputs, Secrets: []string{}, Directories: []string{},
		DirectoryVariables: []DirectoryVariable{}, Changes: []string{},
	}
	p.setFileStatus(FilesNone)
	if len(m.Secrets)+len(m.Directories) == 0 {
		p.Digest = digest(p)
		return p, m, nil
	}
	join := filepath.Join
	if !local {
		join = path.Join
	}
	dir := join(base, id)
	for _, s := range m.Secrets {
		p.Secrets = append(p.Secrets, s.Variable)
	}
	for _, d := range m.Directories {
		target := join(dir, d.Name)
		p.Directories = append(p.Directories, target)
		p.DirectoryVariables = append(p.DirectoryVariables, DirectoryVariable{d.Variable, target, d.UID, d.GID})
	}
	p.Handoff = join(dir, "secrets.env")
	if !local {
		p.setFileStatus(FilesProposed)
		return p, m, nil
	}
	if err := validateBase(base); err != nil {
		return p, m, err
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		p.setFileStatus(FilesMissing)
		p.Changes, _ = p.fileChanges(dir)
	} else if err != nil {
		return p, m, err
	} else if err := verifyFiles(p, m); err != nil {
		return p, m, fmt.Errorf("existing service resources need review: %w", err)
	} else {
		p.setFileStatus(FilesVerified)
	}
	p.Digest = digest(p)
	return p, m, nil
}

// Keep the existing plan text and the interactive review together. In
// the short form, put each path after its label, owner and permissions.
func (p Preparation) fileChanges(dir string) (full, short []string) {
	full = append(full, "Create private service directory "+dir)
	short = append(short, "Create private directory (0700) "+dir)
	for _, d := range p.DirectoryVariables {
		full = append(full, fmt.Sprintf("Create %s for %s with owner %d:%d (0700)", d.Path, d.Variable, d.UID, d.GID))
		short = append(short, fmt.Sprintf("%s owner %d:%d (0700) %s", d.Variable, d.UID, d.GID, d.Path))
	}
	for _, name := range p.Secrets {
		change := "Generate " + name + " once"
		full, short = append(full, change), append(short, change)
	}
	full = append(full, "Save private Portainer handoff "+p.Handoff+" (0600)")
	short = append(short, "Save and check private settings (0600) "+p.Handoff)
	return full, short
}

// FileReview cannot hide a change outside the declared file layout.
func (p Preparation) FileReview() []string {
	dir, _ := filepath.Split(p.Handoff)
	if p.FileStatus != FilesMissing || dir == "" {
		return nil
	}
	full, short := p.fileChanges(strings.TrimRight(dir, "/\\"))
	if !slices.Equal(p.Changes, full) {
		return nil
	}
	return short
}

func (p *Preparation) setFileStatus(status string) {
	p.FileStatus = status
	p.Unchecked = p.unchecked()
}

func (p Preparation) unchecked() []string {
	gaps := []string{"deployment", "runtimeHealth"}
	if len(p.Inputs) > 0 {
		gaps = append(gaps, "operatorInputs")
	}
	if p.FileStatus == FilesProposed || p.FileStatus == FilesMissing {
		gaps = append(gaps, "managedFiles")
	}
	return gaps
}

// Apply derives every path, mode and variable again from the selected source.
// The caller is responsible for authorizing the source and proposed digest.
func Apply(p Preparation) error {
	fresh, err := Plan([]string{p.Entry.Root}, p.Entry.ID, p.Base)
	if err != nil {
		return err
	}
	if fresh.Digest != p.Digest || digest(fresh) != digest(p) {
		return errors.New("preparation changed; review a fresh plan")
	}
	if len(fresh.Changes) == 0 {
		return nil
	}
	e, m, err := load(fresh.Entry.Root, fresh.Entry.ID)
	if err != nil {
		return err
	}
	if e.Digest != fresh.Entry.Digest {
		return errors.New("catalogue changed during preparation")
	}
	if err := createFiles(fresh, m); err != nil {
		return err
	}
	return Verify(fresh)
}

// Check returns the exact observation used to verify the managed files.
// Inputs-only applications have nothing to check on the host.
func Check(roots []string, id, base string) (Preparation, error) {
	p, err := resolve(roots, id, base, runtime.GOOS == "linux")
	if err != nil {
		return Preparation{}, err
	}
	switch p.FileStatus {
	case FilesProposed:
		return Preparation{}, ErrHostRequired
	case FilesMissing:
		return Preparation{}, fmt.Errorf("%w for %s. Check the host and existing deployment before preparing anything", ErrMissingFiles, p.Entry.ID)
	}
	return p, nil
}

// Verify covers local preparation only. Runtime checks are separate.
func Verify(p Preparation) error {
	fresh, err := Check([]string{p.Entry.Root}, p.Entry.ID, p.Base)
	if err != nil {
		return err
	}
	if fresh.Entry.Digest != p.Entry.Digest {
		return errors.New("catalogue changed since plan")
	}
	return nil
}

func handoff(p Preparation, m descriptor) []byte {
	var data bytes.Buffer
	for _, s := range m.Secrets {
		random := make([]byte, s.Bytes)
		rand.Read(random)
		fmt.Fprintf(&data, "%s=%s%x\n", s.Variable, s.Prefix, random)
	}
	for i, d := range m.Directories {
		fmt.Fprintf(&data, "%s=%s\n", d.Variable, p.Directories[i])
	}
	return data.Bytes()
}

func validHandoff(data []byte, p Preparation, m descriptor) bool {
	rows := strings.Split(string(data), "\n")
	if len(rows) != len(m.Directories)+len(m.Secrets)+1 || rows[len(rows)-1] != "" {
		return false
	}
	seen := map[string]bool{}
	for i, s := range m.Secrets {
		raw, ok := strings.CutPrefix(rows[i], s.Variable+"="+s.Prefix)
		if !ok || len(raw) != s.Bytes*2 || seen[raw] || strings.Trim(raw, "0") == "" {
			return false
		}
		if _, err := hex.DecodeString(raw); err != nil {
			return false
		}
		seen[raw] = true
	}
	for i, d := range m.Directories {
		if rows[i+len(m.Secrets)] != d.Variable+"="+p.Directories[i] {
			return false
		}
	}
	return true
}
