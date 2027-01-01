package maintenance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"go.yaml.in/yaml/v3"
)

const composeHistory = state.Home + "/compose"

// Only embedded, public files enter the replacement policy. The original
// files may contain local comments. Keep them on this host, mode 0600.
type definitionChange struct {
	From, Summary, Hash, ConfigHash string
	Body, Logo                      []byte
}

func (c upgradeService) file() string {
	switch c.Name {
	case "portainer":
		return coreDir + "/docker-compose.yml"
	case "traefik":
		return coreDir + "/traefik.yml"
	}
	return ""
}

func (c upgradeService) archive() string {
	return composeHistory + "/" + c.FileHash + "/" + filepath.Base(c.file())
}

// Hash one YAML document as canonical JSON. Comments, key order and
// quoting are immaterial. Refuse aliases, custom tags, duplicate keys,
// multiple documents and values whose types are ambiguous across parsers.
func definitionID(data []byte) (string, map[string]any) {
	var document yaml.Node
	var value map[string]any
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if len(data) > 64<<10 || decoder.Decode(&document) != nil || decoder.Decode(new(yaml.Node)) != io.EOF ||
		!plainNode(&document, 0) || document.Decode(&value) != nil || len(value) == 0 {
		return "", nil
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", nil
	}
	return sum(canonical), value
}

func plainNode(n *yaml.Node, depth int) bool {
	if depth > 20 || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 || n.Kind == yaml.AliasNode {
		return false
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.MappingNode, yaml.SequenceNode:
		for i, child := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 && child.Tag != "!!str" || !plainNode(child, depth+1) {
				return false
			}
		}
		return true
	case yaml.ScalarNode:
		return slices.Contains([]string{"!!str", "!!bool", "!!null", "!!int"}, n.Tag)
	}
	return false
}

func hasLogo(body []byte) bool {
	_, project := definitionID(body)
	services, _ := project["services"].(map[string]any)
	server, _ := services["portainer"].(map[string]any)
	mounts, _ := server["volumes"].([]any)
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		if mount["source"] == "./stacksmith.svg" {
			return true
		}
	}
	return false
}

// Semantic IDs of the files shipped by v0.1.0 through v0.6.0. Pin by
// service, role and access variant. A running config hash alone would
// accept a locally edited project after somebody recreated its container.
func releasedDefinition(id, name, role string, loopback, legacy bool) string {
	combined := role == "combined"
	switch {
	case name == "traefik":
		if loopback && id == "0fb701fc92cd41979d66432728378a44e502cbe39a4c4567a6823b0302a741ed" {
			return "v0.4 to v0.6"
		}
		if !loopback && id == "6d430999b7501f3330053d90af6d6f76103d43cf3b04241dea79363e71333a3c" {
			return "v0.1 to v0.6"
		}
	case name == "portainer" && legacy && !loopback:
		if !combined && id == "a99c2aa64f403880ed2b8e390cbd6d4640775b0e72952f6ebc5d46c06e2b4dce" ||
			combined && id == "5153c8551b4eb5290fb8d7da1776cd05ef963716fd06a0670e071f6cc30061cd" {
			return "v0.1 to v0.2"
		}
		if !combined && id == "45f3f11af91b29924e53b102cb0a548d0e2701103d298bf7385d163c6a0ab0e0" ||
			combined && id == "7497d2703bb2eb900bc47eb256d310efe7240918537d1fcfbce2435c710468b8" {
			return "v0.3"
		}
	case name == "portainer" && !legacy:
		if !combined && id == "82c4a1505541e136ba7c44b10014f0ed7ff6fed9b5b67f5ae725a9965edde358" ||
			combined && id == "2437b0adc7b0fb3c44f7c93bb607ea8acb15da7948e1249aef1f71e369d66555" {
			return "v0.4 to v0.6"
		}
	}
	return ""
}

func compareDefinition(installed, candidate []byte, service upgradeService, role string, loopback, legacy bool) (*definitionChange, error) {
	oldID, before := definitionID(installed)
	newID, after := definitionID(candidate)
	cannotCompare := errors.New("Cannot compare the managed " + service.label() + " definition. Check the protected Compose file before upgrading.")
	if oldID == "" || newID == "" {
		return nil, cannotCompare
	}
	if oldID == newID {
		return nil, nil
	}
	from := releasedDefinition(oldID, service.Name, role, loopback, legacy)
	if from == "" {
		return nil, errors.New(service.label() + " has local changes or an unrecognized Compose definition. Keep the original files and compare them privately with the installed release. Nothing will be replaced.")
	}
	change := &definitionChange{From: from, Hash: sum(candidate), Body: candidate}
	// Only name known changes. Never quote arbitrary labels, expanded
	// variables, paths, command arguments or credentials in the review.
	unsafeChange := errors.New("Cannot safely carry the live mounts, routes and access rules into the new " + service.label() + " definition. Preserve the project for manual review.")
	if service.Name == "portainer" && from == "v0.1 to v0.2" {
		// Only this exact, reviewed transition adds a mount. The two
		// releases differ solely by the read-only logo and its argument.
		if releasedDefinition(newID, service.Name, role, loopback, legacy) != "v0.3" {
			return nil, unsafeChange
		}
		change.Logo = stacksmith.PortainerLogo()
		change.Summary = "add the read-only sign-in logo and use it in Portainer"
		return change, nil
	}
	settings := func(root map[string]any) map[string]any {
		services, _ := root["services"].(map[string]any)
		values, _ := services[service.Name].(map[string]any)
		return values
	}
	previous, next := settings(before), settings(after)
	var details []string
	for _, field := range []struct{ key, label string }{
		{"restart", "change the restart policy"},
		{"stop_grace_period", "change how long shutdown can take"},
		{"healthcheck", "change the service health check"},
	} {
		if !reflect.DeepEqual(previous[field.key], next[field.key]) {
			details = append(details, field.label)
		}
		delete(previous, field.key)
		delete(next, field.key)
	}
	if !reflect.DeepEqual(before, after) || len(details) == 0 {
		return nil, unsafeChange
	}
	change.Summary = strings.Join(details, ", ")
	return change, nil
}

type templates func(string, string, bool, bool) ([]byte, error)
type hashService func(context.Context, *coreConfig, upgradeService, []byte) (string, error)

// CheckManagedDefinitions returns whether the verified installed Server
// mounts a logo. Check the running definition, not a proposed upgrade.
// Retirement never needs to contact the registry or the Portainer API.
func CheckManagedDefinitions(ctx context.Context, s discovery.Snapshot) (logo bool, err error) {
	p, err := readProject(ctx, s)
	if err != nil {
		return false, err
	}
	if err := p.compareDefinitions(ctx, base.ManagedDefinition, composeHash); err != nil {
		return false, err
	}
	return p.Logo, nil
}

func (p *localProject) compareDefinitions(ctx context.Context, source templates, hash hashService) error {
	if p.Config.Core == nil {
		return nil
	}
	loopback, legacy, err := p.accessMode()
	if err != nil {
		return err
	}
	// Identify both files before letting Compose interpret either one.
	for i := range p.Services {
		c := &p.Services[i]
		if c.Name == "agent" {
			continue
		}
		body, err := source(c.Name, p.Role, loopback, legacy)
		if err != nil {
			return err
		}
		c.Definition, err = compareDefinition(p.definitions[c.Name], body, *c, p.Role, loopback, legacy)
		if err != nil {
			return err
		}
	}
	for i := range p.Services {
		c := &p.Services[i]
		if c.Name == "agent" {
			continue
		}
		current, err := hash(ctx, p.Config.Core, *c, nil)
		if err != nil {
			return err
		}
		if current != c.ConfigHash {
			return errors.New("The " + c.label() + " Compose file or its settings differ from the running service. Preserve local changes and review them with its owner.")
		}
		if change := c.Definition; change != nil {
			change.ConfigHash, err = hash(ctx, p.Config.Core, *c, change.Body)
			if err != nil {
				return err
			}
			if change.ConfigHash == current {
				// No change to effective settings. Keep the installed text.
				c.Definition = nil
			}
		}
	}
	return ctx.Err()
}

func composeHash(ctx context.Context, project *coreConfig, c upgradeService, replacement []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"compose", "--project-directory", project.Directory, "--env-file", project.Directory + "/.env", "-p", project.Project}
	unavailable := errors.New("Cannot compare the effective " + c.label() + " definition. Check Docker Compose and the protected project settings.")
	selected := false
	for _, file := range project.Files {
		if replacement != nil && file == filepath.Join(project.Directory, filepath.Base(c.file())) {
			if selected {
				return "", unavailable
			}
			selected = true
			file = "-"
		}
		args = append(args, "-f", file)
	}
	if replacement != nil && !selected {
		return "", unavailable
	}
	out, err := command(ctx, replacement, "docker", append(args, "config", "--hash", c.Name)...)
	fields := strings.Fields(out)
	if err != nil || len(fields) != 2 || fields[0] != c.Name || !plan.ValidID.MatchString(fields[1]) {
		return "", unavailable
	}
	return fields[1], nil
}

func (c upgradeService) retain() error {
	if c.Definition == nil {
		return nil
	}
	failure := progress.Failure("Could not preserve the reviewed Compose file. Check the private project and previous definitions before upgrading")
	if !plan.ValidID.MatchString(c.FileHash) || c.file() == "" {
		return failure
	}
	original, err := state.Read(c.file())
	if err != nil || sum(original) != c.FileHash || state.PrivateDir(composeHistory) != nil ||
		state.PrivateDir(filepath.Dir(c.archive())) != nil || state.Exact(c.archive(), original) != nil {
		return failure
	}
	saved, err := state.Read(c.archive())
	if err != nil || !bytes.Equal(saved, original) {
		return failure
	}
	if c.Definition.Logo != nil {
		if _, err := os.Lstat(coreDir + "/stacksmith.svg"); !errors.Is(err, os.ErrNotExist) {
			return failure
		}
	}
	return nil
}
