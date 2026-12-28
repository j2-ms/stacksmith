package catalog

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"path"
	"slices"
	"strings"
)

// ReadRemote checks the app and source selected by the operator against a
// successful Linux CLI response. It never opens a path supplied by the host.
func ReadRemote(data []byte, id string, roots []string, verify bool) (Preparation, bool) {
	var p Preparation
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || !slug.MatchString(id) || p.Entry.ID != id || !title.MatchString(p.Entry.Name) ||
		!path.IsAbs(p.Entry.Root) || path.Clean(p.Entry.Root) != p.Entry.Root || strings.ContainsAny(p.Entry.Root, "\r\n\x1b") ||
		len(roots) > 0 && !slices.Contains(roots, p.Entry.Root) || p.Entry.ComposePath != id+"/docker-compose.yml" ||
		!validAccess(p.Entry.Access) || !slug.MatchString(p.Entry.Backup) || !digestString(p.Entry.Digest) ||
		!validCounts(len(p.Directories), len(p.Secrets), len(p.Entry.Requires), len(p.Inputs)) ||
		p.Directories == nil || p.Secrets == nil || p.Changes == nil || len(p.Changes) != 0 ||
		(verify || p.Digest != "") && !digestString(p.Digest) ||
		!path.IsAbs(p.Base) || !dataPath.MatchString(p.Base) || path.Clean(p.Base) != p.Base {
		return p, false
	}
	for _, r := range p.Entry.Requires {
		if !slug.MatchString(r) {
			return p, false
		}
	}
	for _, name := range p.Inputs {
		if !variable.MatchString(name) {
			return p, false
		}
	}
	for _, name := range p.Secrets {
		if !variable.MatchString(name) || !validSecret.MatchString(name) {
			return p, false
		}
	}
	// v0.2.0 reported the handoff and paths, but omitted directory variable
	// names and the check scope. Only infer what that command actually checked.
	legacy := p.FileStatus == "" && p.DirectoryVariables == nil && p.Unchecked == nil
	if !legacy && len(p.Directories) != len(p.DirectoryVariables) {
		return p, false
	}
	dir := path.Join(p.Base, id)
	for i, target := range p.Directories {
		if path.Dir(target) != dir || target != path.Clean(target) || !slug.MatchString(path.Base(target)) {
			return p, false
		}
		if !legacy {
			v := p.DirectoryVariables[i]
			if !variable.MatchString(v.Variable) || !strings.HasSuffix(v.Variable, "_DIR") || v.Path != target || !validOwner(v.UID, v.GID) {
				return p, false
			}
		}
	}
	want := FilesNone
	if len(p.Secrets)+len(p.Directories) > 0 {
		if p.Handoff != path.Join(dir, "secrets.env") {
			return p, false
		}
		want = FilesProposed
		if verify {
			want = FilesVerified
		}
	} else if p.Handoff != "" {
		return p, false
	}
	if legacy {
		p.FileStatus = want
		p.Unchecked = p.unchecked()
	}
	return p, p.FileStatus == want && slices.Equal(p.Unchecked, p.unchecked())
}

func digestString(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
