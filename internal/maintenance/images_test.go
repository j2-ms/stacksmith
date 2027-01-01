package maintenance

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func shaID(letter string) string { return "sha256:" + strings.Repeat(letter, 64) }

func manifestFixture(kind, arch, manifest, config string) string {
	return fmt.Sprintf(`{"Ref":"docker.io/library/traefik:latest","Descriptor":{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":%q,"size":3000,"platform":{"architecture":%q,"os":"linux"}},"%s":{"schemaVersion":2,"config":{"digest":%q,"size":2000},"layers":[{"digest":"unused"}]}}`, manifest, arch, kind, config)
}

func hubFixture(arch, tag, digest string) string {
	return fmt.Sprintf(`{"name":%q,"tag_status":"active","images":[{"architecture":"unknown","os":"unknown","digest":"unused"},{"architecture":%q,"os":"linux","variant":null,"digest":%q}]}`, tag, arch, digest)
}

func TestManifestSelectionAndNumericTags(t *testing.T) {
	amd := manifestFixture("SchemaV2Manifest", "amd64", shaID("1"), shaID("a"))
	arm := manifestFixture("OCIManifest", "arm64", shaID("2"), shaID("b"))
	unknown := manifestFixture("OCIManifest", "unknown", shaID("2"), shaID("b"))
	index := "[" + amd + "," + arm + "," + unknown + "]"
	for _, tc := range []struct {
		arch, raw string
		want      candidate
	}{
		{"amd64", amd, candidate{shaID("1"), shaID("a")}},
		{"amd64", index, candidate{shaID("1"), shaID("a")}},
		{"arm64", index, candidate{shaID("2"), shaID("b")}},
		{"arm64", strings.Replace(arm, `"os":"linux"`, `"os":"linux","variant":"v8"`, 1), candidate{shaID("2"), shaID("b")}},
	} {
		got, err := selectManifest([]byte(tc.raw), tc.arch)
		if err != nil || got != tc.want {
			t.Fatal(tc.arch, got, err)
		}
		page := `{"count":25,"next":"https://unused.invalid","results":[` +
			hubFixture(tc.arch, "latest", got.Manifest) + "," + hubFixture(tc.arch, "2.3.4-rc1", got.Manifest) + "," +
			hubFixture("unknown", "4.4.4", got.Manifest) + "," + hubFixture(tc.arch, "v2.3.4", got.Manifest) + "," + hubFixture(tc.arch, "2.3.4", got.Manifest) + "]}"
		v, err := releaseTag([]byte(page), tc.arch, got.Manifest)
		if err != nil || v != "2.3.4" {
			t.Fatal(v, err)
		}
	}
	for _, bad := range []string{
		"null", "{}", arm, "[" + amd + "," + amd + "]",
		strings.Replace(amd, shaID("a"), "untrusted", 1),
		strings.Replace(amd, shaID("1"), "sha256:abc", 1),
		strings.Replace(amd, "linux", "windows", 1),
		strings.Replace(amd, `"schemaVersion":2`, `"schemaVersion":1`, 1),
		strings.Replace(amd, `"SchemaV2Manifest"`, `"OCIManifest":{},"SchemaV2Manifest"`, 1),
	} {
		if _, err := selectManifest([]byte(bad), "amd64"); err == nil {
			t.Error("accepted invalid manifest")
		}
	}
	for _, bad := range []string{
		hubFixture("amd64", "v2.3.4", shaID("b")),
		hubFixture("arm64", "2.3.4", shaID("1")),
		hubFixture("amd64", "2.3.4-rc1", shaID("1")),
		hubFixture("amd64", "2.3.4", shaID("1")) + "," + hubFixture("amd64", "2.3.5", shaID("1")),
		hubFixture("amd64", "2.3.4@other", shaID("1")),
	} {
		if _, err := releaseTag([]byte(`{"results":[`+bad+"]}"), "amd64", shaID("1")); err == nil {
			t.Error("accepted ambiguous, mismatched or untrusted tag")
		}
	}
}

func TestProductionImageBindings(t *testing.T) {
	wanted := candidate{shaID("c"), shaID("a")}
	for _, tc := range []struct {
		name, ref, current, target string
		agent                      bool
	}{
		{"portainer", "portainer/portainer-ce:latest", "2.9.1", "2.10.1", false},
		{"traefik", "traefik:latest", "3.9.1", "3.10.1", false},
		{"agent", "portainer/agent:2.9.1", "2.9.1", "2.10.1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _, _ := strings.Cut(tc.ref, ":")
			for _, mode := range []string{"upgrade", "classic current", "containerd current", "published digest drift", "downgrade"} {
				t.Run(mode, func(t *testing.T) {
					target := tc.target
					c := upgradeService{Name: tc.name, Reference: tc.ref, ImageID: shaID("b"), Current: tc.current}
					switch mode {
					case "downgrade":
						target = "1.0.0"
					case "classic current":
						target = c.Current
						c.ImageID = wanted.Config
					case "containerd current":
						target = c.Current
						c.Manifest = wanted.Manifest
					case "published digest drift":
						if tc.agent {
							target = c.Current
						}
					}
					calls := 0
					stable := repo + ":" + target
					r := registry{
						manifest: func(_ context.Context, ref, arch string) (candidate, error) {
							calls++
							if arch != "arm64" || ref != stable && (ref != tc.ref || tc.agent) {
								t.Fatal("wrong destination", ref)
							}
							if mode == "published digest drift" && calls == 2 {
								return candidate{shaID("d"), shaID("a")}, nil
							}
							return wanted, nil
						},
						tags: func(_ context.Context, repository string) ([]byte, error) {
							if tc.agent || repository != repo {
								t.Fatal("wrong tags lookup")
							}
							return []byte(`{"results":[` + hubFixture("arm64", target, wanted.Manifest) + "]}"), nil
						},
					}
					err := r.resolve(t.Context(), "arm64", &c, target)
					if mode == "downgrade" || mode == "published digest drift" {
						if err == nil {
							t.Fatal("allowed downgrade or drift")
						}
						return
					}
					if err != nil || c.Target != target || c.pinned() != repo+"@"+wanted.Manifest || c.current() != (mode != "upgrade") {
						t.Fatal(c, err)
					}
					if calls != 1 && (mode != "upgrade" || tc.agent) || calls != 2 && mode == "upgrade" && !tc.agent {
						t.Fatal("wrong number of registry calls", calls)
					}
				})
			}
		})
	}
}

func TestDownloadedImageIdentityAndDeclaredVolumes(t *testing.T) {
	want := candidate{shaID("c"), shaID("a")}
	for _, tc := range []struct {
		name, permitted, label string
	}{
		{"portainer", "/data", "{}"},
		{"agent", "/var/lib/docker/volumes", "{}"},
		{"traefik", "/letsencrypt", `{"org.opencontainers.image.version":"v3.6.1"}`},
	} {
		c := upgradeService{Name: tc.name, Proposed: want, Target: "3.6.1"}
		raw := fmt.Sprintf(`{"Id":%q,"Os":"linux","Architecture":"arm64","Variant":"v8","Config":{"Labels":%s,"Volumes":{%q:{}}}}`, want.Config, tc.label, tc.permitted)
		for _, valid := range []string{raw, strings.Replace(raw, want.Config, want.Manifest, 1)} {
			if !c.matchesDownload(valid, "arm64") {
				t.Fatal("rejected verified image", tc.name)
			}
		}
		for _, invalid := range []string{
			"{}", strings.Replace(raw, "arm64", "amd64", 1),
			strings.Replace(raw, want.Config, shaID("b"), 1),
			strings.Replace(raw, "linux", "windows", 1),
			strings.Replace(raw, tc.permitted, "/new-volume", 1),
		} {
			if c.matchesDownload(invalid, "arm64") {
				t.Fatal("accepted a different image or anonymous volume", tc.name)
			}
		}
		if tc.name == "traefik" && c.matchesDownload(strings.Replace(raw, tc.label, "{}", 1), "arm64") {
			t.Fatal("missing Traefik release label")
		}
	}
}

func TestRunningDockerImageEvidence(t *testing.T) {
	containerID := strings.Repeat("8", 64)
	configID, manifestID, indexID := shaID("1"), shaID("2"), shaID("3")
	for _, tc := range []struct{ name, repo, tag, full string }{
		{"portainer", "portainer/portainer-ce", "latest", "docker.io/portainer/portainer-ce"},
		{"agent", "portainer/agent", "2.33.1", "docker.io/portainer/agent"},
		{"traefik", "traefik", "latest", "docker.io/library/traefik"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, store := range []struct{ name, id, descriptor, expected string }{
				{"classic", configID, "null", ""},
				{"index", indexID, `{"digest":"` + manifestID + `","platform":{"os":"linux","architecture":"amd64"}}`, manifestID},
				{"direct", manifestID, `{"digest":"` + manifestID + `"}`, manifestID},
			} {
				t.Run(store.name, func(t *testing.T) {
					const started = "2026-01-02T12:34:56.123456789Z"
					raw := fmt.Sprintf(`{"Id":%q,"Image":%q,"ImageManifestDescriptor":%s,"State":{"Running":true,"StartedAt":%q}}`, containerID, store.id, store.descriptor, started)
					local := fmt.Sprintf(`{"Id":%q,"RepoDigests":[%q],"Os":"linux","Architecture":"amd64","Config":{"Labels":{"org.opencontainers.image.version":"v3.5.0"}}}`, store.id, tc.repo+"@"+indexID)
					c := upgradeService{Name: tc.name, Reference: tc.repo + ":" + tc.tag, ContainerID: containerID, ImageID: store.id}
					for _, data := range []string{local, strings.Replace(local, tc.repo+"@", tc.full+"@", 1)} {
						if err := c.runningImage(raw, data, "amd64"); err != nil || c.Manifest != store.expected || c.StartedAt != started ||
							tc.name == "traefik" && c.Current != "3.5.0" {
							t.Fatal("could not identify running managed image", err)
						}
					}
					for _, pair := range [][2]string{
						{strings.Replace(raw, containerID, "different", 1), local},
						{strings.Replace(raw, store.id, shaID("5"), 1), local},
						{strings.Replace(raw, started, "", 1), local},
						{strings.Replace(raw, started, "0001-01-01T00:00:00Z", 1), local},
						{strings.Replace(raw, started, "unknown", 1), local},
						{raw, strings.Replace(local, store.id, shaID("9"), 1)},
						{raw, strings.Replace(local, tc.repo+"@", "other/image@", 1)},
						{raw, strings.Replace(local, "amd64", "arm64", 1)},
					} {
						if c.runningImage(pair[0], pair[1], "amd64") == nil {
							t.Fatal("accepted ambiguous or mismatched running image")
						}
					}
					if store.name == "index" && c.runningImage(strings.Replace(raw, "amd64", "arm64", 1), local, "amd64") == nil {
						t.Fatal("accepted foreign platform manifest")
					}
					if tc.name == "traefik" && c.runningImage(raw, strings.Replace(local, "v3.5.0", "unknown", 1), "amd64") == nil {
						t.Fatal("accepted missing Traefik version")
					}
				})
			}
		})
	}
}
