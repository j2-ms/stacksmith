// Package catalog reads service descriptors. A checkout is data, never a plugin.
// Search and Plan do not run Compose, consult .env or change the host.
package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Entry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Root        string   `json:"root"`
	Access      string   `json:"access"`
	ComposePath string   `json:"composePath"`
	Digest      string   `json:"digest"`
	Requires    []string `json:"requires"`
	Backup      string   `json:"backup"`
}

type DirectoryVariable struct {
	Variable string `json:"variable"`
	Path     string `json:"path"`
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
}

const (
	FilesNone     = "none"
	FilesProposed = "proposed"
	FilesMissing  = "missing"
	FilesVerified = "verified"
)

// Preparation contains names and paths only, never supplied or generated values.
// Keep directories as paths for existing clients. DirectoryVariables also
// identifies each assignment and the Linux owner to review before deployment.
type Preparation struct {
	Entry              Entry               `json:"entry"`
	Base               string              `json:"base"`
	Directories        []string            `json:"directories"`
	DirectoryVariables []DirectoryVariable `json:"directoryVariables"`
	Secrets            []string            `json:"secrets"`
	Inputs             []string            `json:"inputs"`
	Handoff            string              `json:"handoff,omitempty"`
	FileStatus         string              `json:"fileStatus"`
	Unchecked          []string            `json:"unchecked"`
	Changes            []string            `json:"changes"`
	Digest             string              `json:"digest"`
}

type descriptor struct {
	Version     int `yaml:"schemaVersion"`
	Name        string
	Access      string
	Requires    []string
	Backup      string
	Inputs      []string
	Directories []directory
	Secrets     []secret
}

type directory struct {
	Name     string
	Variable string
	UID      int
	GID      int
}

type secret struct {
	Variable string
	Bytes    int
	Prefix   string
}

var (
	slug         = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	title        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 .+()_-]{0,79}$`)
	variable     = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]{1,95}$`)
	validSecret  = regexp.MustCompile(`_(KEY|PASSWORD|TOKEN|SECRET|SALT|KEY_BASE|password)$`)
	templateVars = regexp.MustCompile(`(?m)^([A-Z][A-Za-z0-9_]+)=`)
)

func digest(value any) string {
	// Called only on plain acyclic structs and byte slices.
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Search accepts independent local checkouts. Duplicate IDs are listed with
// their roots, but preparing one requires selecting a single unambiguous source.
func Search(roots []string, query string) ([]Entry, error) {
	if len(roots) == 0 {
		return nil, errors.New("select a local catalogue checkout")
	}
	result := []Entry{}
	for _, root := range roots {
		if err := CheckCheckout(root); err != nil {
			return nil, err
		}
		items, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			id := item.Name()
			if !item.IsDir() || !slug.MatchString(id) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(root, id, "stacksmith.yml")); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			e, _, err := load(root, id)
			if err != nil {
				return nil, fmt.Errorf("catalogue %s: %w", id, err)
			}
			result = append(result, e)
		}
	}
	slices.SortFunc(result, func(a, b Entry) int {
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Root, b.Root)
	})
	return Filter(result, query), nil
}

// Filter restricts already-read entries without consulting another source.
func Filter(entries []Entry, query string) []Entry {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return entries
	}
	filtered := []Entry{}
	for _, e := range entries {
		if strings.Contains(strings.ToLower(strings.Join([]string{e.ID, e.Name, e.Access, strings.Join(e.Requires, " ")}, " ")), query) {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

var ErrPath = errors.New("use a clean absolute catalogue path")

// CheckCheckout validates a catalogue root without loading unrelated apps.
func CheckCheckout(root string) error {
	if !filepath.IsAbs(root) || root != filepath.Clean(root) || strings.ContainsAny(root, "\r\n\x1b") {
		return ErrPath
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("catalogue root must be a directory, not a link")
	}
	return nil
}

func load(root, id string) (e Entry, m descriptor, err error) {
	if !slug.MatchString(id) {
		return e, m, ErrInvalidID
	}
	if err = CheckCheckout(root); err != nil {
		return
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer tree.Close()
	dir, err := tree.Lstat(id)
	if err != nil {
		return
	}
	if !dir.IsDir() {
		return e, m, errors.New("expected a service directory, not a link")
	}
	app, err := tree.OpenRoot(id)
	if err != nil {
		return
	}
	defer app.Close()
	read := func(name string, max int64) ([]byte, error) {
		info, err := app.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > max {
			return nil, fmt.Errorf("invalid catalogue file %s", name)
		}
		file, err := app.OpenFile(name, os.O_RDONLY|readFlags, 0)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		check, err := file.Stat()
		if err != nil || !check.Mode().IsRegular() || !os.SameFile(info, check) {
			return nil, errors.New("catalogue changed while opening")
		}
		data, err := io.ReadAll(io.LimitReader(file, max+1))
		if err != nil || int64(len(data)) > max {
			return nil, errors.New("catalogue read failed or file too large")
		}
		return data, nil
	}
	raw, err := read("stacksmith.yml", 32768)
	if err != nil {
		return
	}
	compose, err := read("docker-compose.yml", 1<<20)
	if err != nil {
		return
	}
	env, err := read(".env.example", 65536)
	if err != nil {
		return
	}
	m, err = parse(raw, env, compose)
	if err != nil {
		return
	}
	e = Entry{ID: id, Name: m.Name, Root: root, Access: m.Access, ComposePath: id + "/docker-compose.yml",
		Requires: m.Requires, Backup: m.Backup, Digest: digest([][]byte{raw, compose, env})}
	return
}

func validAccess(s string) bool {
	return slices.Contains([]string{"private", "personal", "management", "machine", "internal", "outbound", "public"}, s)
}

func validOwner(uid, gid int) bool {
	return uid >= 1000 && gid >= 1000 && uid <= 65533 && gid <= 65533
}

func validCounts(dirs, secrets, requires, inputs int) bool {
	return dirs <= 16 && secrets <= 32 && requires <= 16 && inputs <= 64
}

func parse(raw, env, compose []byte) (descriptor, error) {
	var m descriptor
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	invalid := errors.New("expected a single valid stacksmith.yml v1 descriptor")
	if dec.Decode(&doc) != nil || !safeYAML(&doc, 0) || dec.Decode(&yaml.Node{}) != io.EOF {
		return m, invalid
	}
	dec = yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if dec.Decode(&m) != nil || m.Version != 1 || !title.MatchString(m.Name) || !slug.MatchString(m.Backup) ||
		!validAccess(m.Access) || !validCounts(len(m.Directories), len(m.Secrets), len(m.Requires), len(m.Inputs)) {
		return m, invalid
	}
	names := map[string]bool{}
	for _, match := range templateVars.FindAllSubmatch(env, -1) {
		names[string(match[1])] = true
	}
	take := func(v string) bool {
		if !variable.MatchString(v) || !names[v] || !bytes.Contains(compose, []byte("${"+v+"}")) && !bytes.Contains(compose, []byte("${"+v+":")) {
			return false
		}
		delete(names, v)
		return true
	}
	seen := map[string]bool{}
	for _, r := range m.Requires {
		if !slug.MatchString(r) || seen[r] {
			return m, errors.New("invalid or repeated capability")
		}
		seen[r] = true
	}
	for _, v := range m.Inputs {
		if !take(v) {
			return m, errors.New("invalid, missing or repeated deployment input")
		}
	}
	paths := map[string]bool{}
	for _, d := range m.Directories {
		if !take(d.Variable) || !strings.HasSuffix(d.Variable, "_DIR") || !slug.MatchString(d.Name) || paths[d.Name] ||
			!validOwner(d.UID, d.GID) {
			return m, errors.New("invalid directory declaration")
		}
		paths[d.Name] = true
	}
	for _, s := range m.Secrets {
		if !take(s.Variable) || !validSecret.MatchString(s.Variable) || s.Bytes != 32 && s.Bytes != 64 || s.Prefix != "" && s.Prefix != "sk-" {
			return m, errors.New("invalid secret declaration")
		}
	}
	return m, nil
}

// Disallow aliases, merge keys, custom tags and YAML coercions before decoding.
func safeYAML(n *yaml.Node, depth int) bool {
	if depth > 5 || n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		return false
	}
	if n.Kind == yaml.ScalarNode && n.Tag != "!!str" && n.Tag != "!!int" {
		return false
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			key, val := n.Content[i], n.Content[i+1]
			if key.Tag != "!!str" {
				return false
			}
			switch key.Value {
			case "schemaVersion", "uid", "gid", "bytes":
				v, err := strconv.Atoi(val.Value)
				if val.Tag != "!!int" || err != nil || strconv.Itoa(v) != val.Value {
					return false
				}
			case "requires", "inputs", "secrets", "directories":
				if val.Kind != yaml.SequenceNode {
					return false
				}
				for _, child := range val.Content {
					if key.Value == "requires" || key.Value == "inputs" {
						if child.Tag != "!!str" {
							return false
						}
					} else if child.Kind != yaml.MappingNode {
						return false
					}
				}
			default:
				if val.Tag != "!!str" {
					return false
				}
			}
		}
	}
	for _, c := range n.Content {
		if !safeYAML(c, depth+1) {
			return false
		}
	}
	return true
}
