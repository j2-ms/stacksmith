package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// The local and registry image stores can use different IDs. Exercise both
// real Docker data formats on the disposable runner, including a digest pull.
// Create only inert containers to inspect metadata. Never start a service.
func TestPublishedUpgradeTargets(t *testing.T) {
	if os.Getenv("STACKSMITH_TEST_UPGRADE_IMAGES") == "" {
		t.Skip("run via tests/live-filter.sh")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" ||
		os.Getenv("DOCKER_HOST") != "unix:///var/run/docker.sock" || os.Getenv("STACKSMITH_TEST_UPGRADE_IMAGES") !=
		"ss-filter-"+os.Getenv("GITHUB_RUN_ID")+"-"+os.Getenv("GITHUB_RUN_ATTEMPT") {
		t.Fatal("requires a disposable GitHub-hosted runner")
	}
	t.Run("Compose definitions", testManagedComposeHashes)
	source := registry{manifest: inspectManifest, tags: publicTags}
	server := ""
	for _, c := range []upgradeService{
		{Name: "traefik", Reference: "traefik:latest"},
		{Name: "portainer", Reference: "portainer/portainer-ce:latest"},
		{Name: "agent"},
	} {
		t.Run(c.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c.Current = "0.0.0" // force the upgrade path from a synthetic prior version
			if c.Name == "agent" {
				if server == "" {
					t.Fatal("cannot select the Agent without a verified Server version")
				}
				c.Reference = "portainer/agent:" + server
			}
			if err := source.resolve(ctx, runtime.GOARCH, &c, server); err != nil {
				t.Fatal(err)
			}
			if c.Name == "portainer" {
				server = c.Target
			}
			if err := c.fetch(ctx, runtime.GOARCH); err != nil {
				t.Fatal(err)
			}
			// Check the moving tag pulled by the route suite as well as the
			// platform manifest pulled above. The Agent is pulled by digest only.
			refs := []string{c.pinned()}
			if c.Name != "agent" {
				refs = append(refs, c.Reference)
			}
			for _, ref := range refs {
				id, err := command(ctx, nil, "docker", "create", "--pull=never", "--network", "none", ref)
				if err != nil || !plan.ValidID.MatchString(id) {
					t.Fatal("could not create the isolated image fixture")
				}
				t.Cleanup(func() {
					clean, stop := context.WithTimeout(context.Background(), 10*time.Second)
					defer stop()
					if _, err := command(clean, nil, "docker", "rm", "-v", id); err != nil {
						t.Error("could not remove the isolated image fixture")
					}
				})
				check := c
				check.ContainerID = id
				check.ImageID, err = command(ctx, nil, "docker", "container", "inspect", "--format", "{{.Image}}", id)
				if err != nil {
					t.Fatal("cannot read container image ID")
				}
				if err := inspectRunning(ctx, &check, runtime.GOARCH); err != nil {
					t.Fatal(err)
				}
				if !check.current() || c.Name == "traefik" && check.Current != c.Target {
					t.Fatal("Docker's image selection differs from the reviewed release")
				}
			}
			t.Logf("verified %s %s for Linux %s", c.label(), c.Target, runtime.GOARCH)
		})
	}
}

// Prove that a preview via stdin resolves relative binds and the project
// exactly as the file Compose will use. No containers are created here.
func testManagedComposeHashes(t *testing.T) {
	for _, tc := range []struct{ role, route string }{
		{"server", "v0.1"}, {"combined", "v0.1"}, {"server", "loopback"}, {"agent", "router"},
	} {
		t.Run(tc.role+"/"+tc.route, func(t *testing.T) {
			_, p := projectFixture(t, tc.role, tc.route)
			project := p.Config.Core
			project.Directory = t.TempDir()
			write := func(name string, data []byte) string {
				path := filepath.Join(project.Directory, filepath.Base(name))
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			write(".env", p.env)
			project.Files = nil
			for _, c := range p.Services {
				if c.Name != "agent" {
					project.Files = append(project.Files, write(c.file(), p.definitions[c.Name]))
				}
			}
			for i := range p.Services {
				c := &p.Services[i]
				if c.Name == "agent" {
					continue
				}
				var err error
				c.ConfigHash, err = composeHash(t.Context(), project, *c, nil)
				if err != nil {
					t.Fatal(err)
				}
				same, err := composeHash(t.Context(), project, *c, p.definitions[c.Name])
				if err != nil || same != c.ConfigHash {
					t.Fatal("stdin changed the effective configuration", err)
				}
			}
			if err := p.compareDefinitions(t.Context(), base.ManagedDefinition, composeHash); err != nil {
				t.Fatal(err)
			}
			for _, c := range p.Services {
				if c.Name != "portainer" || tc.route != "v0.1" {
					if c.Definition != nil {
						t.Fatal("unnecessary replacement", c.Name)
					}
					continue
				}
				if c.Definition == nil {
					t.Fatal("missing released change")
				}
				write(c.file(), c.Definition.Body)
				got, err := composeHash(t.Context(), project, c, nil)
				if err != nil || got != c.Definition.ConfigHash || got == c.ConfigHash {
					t.Fatal("preview and replacement differ", err)
				}
			}
		})
	}
}
