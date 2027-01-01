package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/progress"
)

// The classic Docker store uses the config digest as the image ID.
// Containerd may instead store the index ID on the container and expose
// the selected platform manifest separately. Never compare a mutable tag.
type candidate struct {
	Manifest, Config string
}

type platform struct{ OS, Architecture, Variant string }

func (p platform) matches(arch string) bool {
	return p.OS == "linux" && p.Architecture == arch &&
		(arch == "amd64" && (p.Variant == "" || p.Variant == "v1") ||
			arch == "arm64" && (p.Variant == "" || p.Variant == "v8"))
}

type imageDescriptor struct {
	Digest   string
	Platform platform
}

type localImage struct {
	platform
	ID          string
	RepoDigests []string
	Config      *struct {
		Labels  map[string]string
		Volumes map[string]json.RawMessage
	}
}

func (img localImage) fromRepository(ref string) bool {
	repo, _, _ := strings.Cut(ref, ":")
	full := "docker.io/" + repo
	if !strings.Contains(repo, "/") {
		full = "docker.io/library/" + repo
	}
	for _, item := range img.RepoDigests {
		name, id, found := strings.Cut(item, "@")
		if found && (name == repo || name == full) && digest.MatchString(id) {
			return true
		}
	}
	return false
}

type manifestBody struct {
	SchemaVersion int
	Config        struct{ Digest string }
}

type manifestRow struct {
	Descriptor                    imageDescriptor
	SchemaV2Manifest, OCIManifest *manifestBody
}

// docker manifest inspect --verbose returns an array for an image index
// and a single object for a platform manifest. Ignore attestations and
// other platforms, but never silently pick one of two eligible entries.
func selectManifest(raw []byte, arch string) (candidate, error) {
	var rows []manifestRow
	bad := errors.New("Cannot identify one Linux image for this architecture. Check the registry manifest.")
	if json.Unmarshal(raw, &rows) != nil {
		rows = make([]manifestRow, 1)
		if json.Unmarshal(raw, &rows[0]) != nil {
			return candidate{}, bad
		}
	}
	var result candidate
	for _, row := range rows {
		d := row.Descriptor
		if !d.Platform.matches(arch) {
			continue
		}
		if result.Manifest != "" || !digest.MatchString(d.Digest) || (row.OCIManifest == nil) == (row.SchemaV2Manifest == nil) {
			return candidate{}, bad
		}
		body := row.OCIManifest
		if body == nil {
			body = row.SchemaV2Manifest
		}
		if body.SchemaVersion != 2 || !digest.MatchString(body.Config.Digest) {
			return candidate{}, bad
		}
		result = candidate{Manifest: d.Digest, Config: body.Config.Digest}
	}
	if result.Manifest == "" {
		return candidate{}, bad
	}
	return result, nil
}

var numericVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func versionParts(tag string) []int {
	var out []int
	for part := range strings.SplitSeq(tag, ".") {
		n, _ := strconv.Atoi(part) // numericVersion limits each part.
		out = append(out, n)
	}
	return out
}

// The :latest Server image has no guaranteed version label. To establish
// direction and select the matching Agent before replacement, find its
// numeric release tag by exact Linux manifest digest. One bounded page of
// recent public tags is enough only when it provides an unambiguous match.
func releaseTag(raw []byte, arch, manifest string) (string, error) {
	var page struct {
		Results []struct {
			Name   string
			Images []struct {
				platform
				Digest string
			}
		}
	}
	bad := errors.New("Cannot match the proposed image to a stable version. Check the published Docker Hub tags before upgrading.")
	if json.Unmarshal(raw, &page) != nil || len(page.Results) > 100 || !digest.MatchString(manifest) {
		return "", bad
	}
	var selected string
	for _, tag := range page.Results {
		v := strings.TrimPrefix(tag.Name, "v")
		if !numericVersion.MatchString(v) {
			continue
		}
		for _, img := range tag.Images {
			if img.matches(arch) && img.Digest == manifest {
				if selected != "" && strings.TrimPrefix(selected, "v") != v {
					return "", bad
				}
				if selected == "" || tag.Name == v {
					selected = tag.Name
				}
			}
		}
	}
	if selected == "" {
		return "", bad
	}
	return selected, nil
}

func publicTags(ctx context.Context, repository string) ([]byte, error) {
	var path string
	switch repository {
	case "portainer/portainer-ce":
		path = "portainer/repositories/portainer-ce"
	case "traefik":
		path = "library/repositories/traefik"
	default:
		return nil, errors.New("Unsupported managed image.")
	}
	client := http.Client{
		Timeout:       20 * time.Second,
		Transport:     &http.Transport{DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	url := "https://hub.docker.com/v2/namespaces/" + path + "/tags?page_size=100"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	bad := errors.New("Cannot read the published tags. Check Docker Hub connectivity and rate limits.")
	if err != nil {
		return nil, bad
	}
	defer res.Body.Close()
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || res.StatusCode != http.StatusOK || len(raw) > limit {
		return nil, bad
	}
	return raw, nil
}

func inspectManifest(ctx context.Context, ref, arch string) (candidate, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	data, err := command(ctx, nil, "docker", "manifest", "inspect", "--verbose", ref)
	if err != nil {
		return candidate{}, errors.New("Could not inspect " + ref + ". Check Docker manifest support and registry access.")
	}
	return selectManifest([]byte(data), arch)
}

type registry struct {
	manifest func(context.Context, string, string) (candidate, error)
	tags     func(context.Context, string) ([]byte, error)
}

func (r registry) resolve(ctx context.Context, arch string, component *upgradeService, serverVersion string) error {
	repository, _, _ := strings.Cut(component.Reference, ":")
	ref := component.Reference
	if component.Name == "agent" {
		ref = "portainer/agent:" + serverVersion
	}
	progress.Report(ctx, "Checking the published image for "+component.label())
	image, err := r.manifest(ctx, ref, arch)
	if err != nil {
		return err
	}
	component.Proposed = image
	component.Target = component.Current
	if component.imageCurrent() {
		if component.Name == "agent" && component.Current != serverVersion {
			return errors.New("The proposed Agent image does not match the running version. Check the Server and registry.")
		}
		return nil
	}
	if component.Name == "agent" {
		component.Target = serverVersion
		if component.Current == serverVersion {
			return errors.New("The published image changed for the same Agent version. Verify its origin before replacing the Agent.")
		}
	} else {
		data, err := r.tags(ctx, repository)
		if err != nil {
			return err
		}
		tag, err := releaseTag(data, arch, image.Manifest)
		if err != nil {
			return err
		}
		stable, err := r.manifest(ctx, repository+":"+tag, arch)
		if err != nil || stable != image {
			return errors.New("The release tag and latest image disagree. Review the published images before continuing.")
		}
		component.Target = strings.TrimPrefix(tag, "v")
	}
	if !numericVersion.MatchString(component.Current) || !numericVersion.MatchString(component.Target) ||
		slices.Compare(versionParts(component.Target), versionParts(component.Current)) < 0 {
		return fmt.Errorf("Cannot upgrade %s from %s to %s. Check the versions. Stacksmith will not downgrade a running service.", component.label(), component.Current, component.Target)
	}
	return nil
}
