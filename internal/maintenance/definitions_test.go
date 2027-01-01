package maintenance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

// Setup writes these literal assignments. Keep the fake credentials outside
// the templates so a review that accidentally includes them fails the test.
func projectFixture(t *testing.T, role, route string) (discovery.Snapshot, localProject) {
	t.Helper()
	s, u := upgradeFixture(t, role, route != "", false)
	u.Server.Version = "2.99.1"
	p := localProject{Upgrade: u, definitions: map[string][]byte{}}
	p.Config.StatusURL = u.Server.StatusURL()
	if route == "" {
		return s, p
	}
	p.Config.Core = &coreConfig{Directory: coreDir, Project: "stacksmith"}
	env := []string{
		"TRAEFIK_TAILSCALE_IP=100.64.0.9", "TRAEFIK_SECONDARY_IP=127.0.0.2",
		"ACME_EMAIL=admin@mydomain.test", "CLOUDFLARE_DNS_API_TOKEN=synthetic-dns-secret",
		"TRAEFIK_DYNAMIC_CONFIG_DIR=" + coreDir + "/dynamic", "TRAEFIK_CERTS_DIR=" + coreDir + "/certs",
	}
	legacy, loopback := route == "v0.1" || route == "v0.3", route == "loopback"
	if role != "agent" {
		admins := "100.64.0.9,100.64.0.3"
		status := "100.64.0.9,100.64.0.6"
		host, endpoint := u.Server.Host, "websecure-tailscale"
		if loopback {
			host, endpoint, admins = host+":9443", "portainer-local", "127.0.0.1"
		} else if !legacy {
			status += ",100.64.0.3"
		}
		p.loginURL = "https://" + host
		if !legacy {
			env = append(env, "PORTAINER_ADMIN_ENTRYPOINT="+endpoint, "PORTAINER_ADMIN_AUTHORITY="+host)
		}
		env = append(env, "PORTAINER_HOSTNAME="+u.Server.Host, "PORTAINER_ADMIN_RANGES="+admins, "PORTAINER_STATUS_RANGES="+status, "AGENT_SECRET=synthetic-agent-secret-for-tests-only")
	}
	p.env = []byte(strings.Join(env, "\n") + "\n")
	p.EnvDigest = sum(p.env)
	for i := range p.Services {
		service := &p.Services[i]
		if service.Name == "agent" {
			continue
		}
		data, err := base.ManagedDefinition(service.Name, role, loopback, legacy)
		if route == "v0.1" && service.Name == "portainer" {
			data, err = os.ReadFile("testdata/v0.1-compose.yml")
			data = lf(data)
			if role == "combined" {
				data = bytes.Replace(data, []byte("      - /var/run/docker.sock:/var/run/docker.sock\n"), nil, 1)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		p.Config.Core.Files = append(p.Config.Core.Files, service.file())
		p.definitions[service.Name] = data
		service.FileHash = sum(data)
		if service.Name == "portainer" && hasLogo(data) {
			p.Logo, p.LogoDigest = true, sum([]byte("retained logo"))
		}
	}
	return s, p
}

func fixtureHash(_ context.Context, _ *coreConfig, c upgradeService, replacement []byte) (string, error) {
	if replacement != nil {
		return strings.Repeat("e", 64), nil
	}
	return c.ConfigHash, nil
}

func TestRoutedAgentChangeAndEffectiveNoOp(t *testing.T) {
	// Model a future bundled shutdown policy without changing the actual
	// schedule or adding an artificial change to today's templates.
	source := func(name, role string, loopback, legacy bool) ([]byte, error) {
		body, err := base.ManagedDefinition(name, role, loopback, legacy)
		if name != "traefik" || role != "agent" || loopback || legacy || err != nil {
			t.Fatal("wrong role or service selected")
		}
		return bytes.Replace(body, []byte("    restart:"), []byte("    stop_grace_period: 30s\n    restart:"), 1), nil
	}
	for _, same := range []bool{false, true} {
		s, p := projectFixture(t, "agent", "router")
		hash := fixtureHash
		if same {
			hash = func(_ context.Context, _ *coreConfig, c upgradeService, _ []byte) (string, error) {
				return c.ConfigHash, nil
			}
		}
		if err := p.compareDefinitions(t.Context(), source, hash); err != nil {
			t.Fatal(err)
		}
		if err := p.review(t.Context(), s, fixtureRegistry(t, p.Upgrade, true), nil); err != nil {
			t.Fatal(err)
		}
		if same {
			if len(p.Impact.Restarts) > 0 {
				t.Fatal("unnecessary restart")
			}
			continue
		}
		if !slices.Equal(p.Impact.Restarts, []string{"Traefik"}) || p.Impact.BackupRequired || !strings.Contains(strings.Join(p.Impact.Review(), " "), "shutdown") {
			t.Fatal("unexpected Agent scope")
		}
		checkDefinitionResult(t, p.Upgrade)
		rows := make([]Result, len(p.Services))
		err := p.run(t.Context(), rows, func(Upgrade, string) (string, Upgrade, error) {
			return "", Upgrade{}, errors.New("interrupted")
		})
		if err == nil || strings.Contains(err.Error(), "database") || !strings.Contains(err.Error(), composeHistory) ||
			rows[0].Status != "current" || rows[1].Status != "unconfirmed" || rows[1].Restart != "unknown" {
			t.Fatal("missing recovery evidence", err, rows)
		}
	}
}

func TestRefuseAmbiguousProjectsBeforeCompose(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		mutate     func(*localProject)
	}{
		{"duplicate key", "Cannot compare", func(p *localProject) { p.definitions["traefik"] = []byte("services: {}\nservices: {}\n") }},
		{"alias", "Cannot compare", func(p *localProject) { p.definitions["traefik"] = []byte("services: &all {}\nother: *all\n") }},
		{"tag", "Cannot compare", func(p *localProject) { p.definitions["traefik"] = []byte("services: !private {}\n") }},
		{"multiple documents", "Cannot compare", func(p *localProject) { p.definitions["traefik"] = []byte("services: {}\n---\nservices: {}\n") }},
		{"malformed", "Cannot compare", func(p *localProject) { p.definitions["traefik"] = []byte("services: [private") }},
		{"custom router", "local changes", func(p *localProject) {
			p.definitions["traefik"] = append(p.definitions["traefik"], []byte("\ninclude: private-overlay.yml\n")...)
		}},
		{"custom restart", "local changes", func(p *localProject) {
			p.definitions["portainer"] = bytes.Replace(p.definitions["portainer"], []byte("unless-stopped"), []byte("always"), 1)
		}},
		{"role conflict", "local changes", func(p *localProject) { p.Role = "combined" }},
		{"hidden overlay", "route", func(p *localProject) { p.env = append(p.env, []byte("COMPOSE_FILE=private-overlay.yml\n")...) }},
		{"duplicate access", "route", func(p *localProject) { p.env = append(p.env, []byte("PORTAINER_ADMIN_RANGES=100.64.0.4\n")...) }},
		{"ambiguous route", "route", func(p *localProject) { p.loginURL = "" }},
		{"broad grant", "route", func(p *localProject) { p.env = bytes.ReplaceAll(p.env, []byte("100.64.0.6"), []byte("0.0.0.0/0")) }},
		{"expanded secret", "route", func(p *localProject) {
			p.env = bytes.ReplaceAll(p.env, []byte("synthetic-dns-secret"), []byte("$UNKNOWN"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, p := projectFixture(t, "server", "v0.1")
			tc.mutate(&p)
			err := p.compareDefinitions(t.Context(), base.ManagedDefinition, func(context.Context, *coreConfig, upgradeService, []byte) (string, error) {
				t.Fatal("Compose called on untrusted project")
				return "", nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-overlay") {
				t.Fatal(err)
			}
		})
	}
}

func TestUpgradePreservesLiveDeviceRevocation(t *testing.T) {
	_, p := projectFixture(t, "server", "v0.1")
	if err := p.compareDefinitions(t.Context(), base.ManagedDefinition, fixtureHash); err != nil {
		t.Fatal(err)
	}
	before := p.AccessDigest
	p.env = bytes.ReplaceAll(p.env, []byte(",100.64.0.3"), nil)
	if err := p.compareDefinitions(t.Context(), base.ManagedDefinition, fixtureHash); err != nil {
		t.Fatal(err)
	}
	if p.AccessDigest == before || p.AccessDigest != sum([]byte("websecure-tailscale\x00100.64.0.9\x00100.64.0.9,100.64.0.9,100.64.0.6")) ||
		bytes.Contains(p.Services[0].Definition.Body, []byte("100.64.0.3")) {
		t.Fatal("revoked grant reappeared")
	}
	err := p.compareDefinitions(t.Context(), base.ManagedDefinition, func(context.Context, *coreConfig, upgradeService, []byte) (string, error) {
		return strings.Repeat("e", 64), nil
	})
	if err == nil || !strings.Contains(err.Error(), "differ from the running service") {
		t.Fatal("accepted stale live grants", err)
	}
	for _, name := range []string{"traefik", "portainer"} {
		body, err := base.ManagedDefinition(name, "server", false, false)
		if err != nil {
			t.Fatal(err)
		}
		unsafe := bytes.Replace(body, []byte("traefik.enable=true"), []byte("traefik.enable=false"), 1)
		if _, err := compareDefinition(body, unsafe, upgradeService{Name: name}, "server", false, false); err == nil {
			t.Fatal("unreviewed route transition")
		}
	}
}

func TestCurrentDefinitionsKeepInstalledText(t *testing.T) {
	for _, tc := range []struct{ role, route string }{
		{"server", "v0.3"}, {"combined", "v0.3"}, {"server", "devices"},
		{"combined", "devices"}, {"server", "loopback"}, {"combined", "loopback"},
		{"agent", "router"}, {"agent", ""},
	} {
		t.Run(tc.role+"/"+tc.route, func(t *testing.T) {
			s, p := projectFixture(t, tc.role, tc.route)
			for name, data := range p.definitions {
				id, _ := definitionID(data)
				if releasedDefinition(id, name, tc.role, tc.route == "loopback", tc.route == "v0.3") == "" {
					t.Fatal("unexpected release template", name)
				}
				// Quoting, line endings and private comments have no effect.
				data = bytes.Replace(data, []byte("restart: unless-stopped"), []byte("restart: 'unless-stopped'"), 1)
				p.definitions[name] = append([]byte("# private-local-comment\r\n"), bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))...)
			}
			checked := 0
			err := p.compareDefinitions(t.Context(), base.ManagedDefinition, func(_ context.Context, _ *coreConfig, c upgradeService, b []byte) (string, error) {
				if b != nil {
					t.Fatal("formatting proposed as a settings change")
				}
				checked++
				return c.ConfigHash, nil
			})
			if err != nil || checked != len(p.definitions) {
				t.Fatalf("checked %d files, %v", checked, err)
			}
			if err := p.review(t.Context(), s, fixtureRegistry(t, p.Upgrade, true), nil); err != nil {
				t.Fatal(err)
			}
			brief := strings.Join(p.Impact.Review(), " ")
			if len(p.Impact.Restarts) != 0 || p.Impact.BackupRequired || strings.Contains(brief, "private-local") ||
				strings.Contains(brief, "Compose settings are current") != (tc.route != "") {
				t.Fatal("incorrect review", brief)
			}
		})
	}
}

func TestBackupProblemExplainsRestartsWithoutAnUpgradePlan(t *testing.T) {
	for _, tc := range []struct {
		name         string
		settingsOnly bool
		cause        error
	}{
		{"missing receipt", true, recovery.ErrBackupRequired},
		{"missing settings", false, errors.New("Check backup settings.")},
		{"invalid proof", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := projectFixture(t, "combined", "v0.1")
			if err := p.compareDefinitions(t.Context(), base.ManagedDefinition, fixtureHash); err != nil {
				t.Fatal(err)
			}
			err := p.review(t.Context(), s, fixtureRegistry(t, p.Upgrade, tc.settingsOnly), func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error) {
				return recovery.VerifiedBackup{}, tc.cause
			})
			if err == nil || tc.cause != nil && !errors.Is(err, tc.cause) ||
				errors.Is(err, recovery.ErrBackupRequired) != (tc.cause == recovery.ErrBackupRequired) ||
				p.Backup != (recovery.VerifiedBackup{}) || len(p.Impact.Changes)+len(p.Impact.Restarts) != 0 {
				t.Fatal("backup gate or decision changed", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, "read-only sign-in logo") || !strings.Contains(msg, "Services and scheduling are unchanged") ||
				strings.Contains(msg, "current image") != tc.settingsOnly || strings.Contains(msg, "new image at 2.99.2") == tc.settingsOnly {
				t.Fatal(msg)
			}
			for _, c := range p.Services {
				if strings.Contains(msg, c.label()+" "+c.Current+" would restart") == c.current() {
					t.Fatal("wrong affected services", msg)
				}
			}
			for _, private := range []string{"Backup verified", "sha256:", "synthetic-", "100.64.0.", p.Services[0].FileHash, coreDir} {
				if strings.Contains(msg, private) {
					t.Fatal("unverified or private evidence in backup error")
				}
			}
		})
	}
}

func TestReleasedComposeUpgrade(t *testing.T) {
	for _, role := range []string{"server", "combined"} {
		for _, kind := range []string{"settings", "settings and images"} {
			t.Run(role+"/"+kind, func(t *testing.T) {
				s, p := projectFixture(t, role, "v0.1")
				original := append([]byte("# private-local-comment ./stacksmith.svg\n"), p.definitions["portainer"]...)
				p.definitions["portainer"] = original
				p.Services[0].FileHash = sum(original)
				if hasLogo(original) {
					t.Fatal("comment mistaken for a mount")
				}
				saved := plan.Digest(s)
				if err := p.compareDefinitions(t.Context(), base.ManagedDefinition, fixtureHash); err != nil {
					t.Fatal(err)
				}
				settingsOnly := kind == "settings"
				checks := 0
				err := p.review(t.Context(), s, fixtureRegistry(t, p.Upgrade, settingsOnly), func(_ context.Context, snapshot discovery.Snapshot, server recovery.Server, imageID string) (recovery.VerifiedBackup, error) {
					checks++
					if plan.Digest(snapshot) != saved || server != p.Server || imageID != p.Services[0].ImageID {
						t.Fatal("backup belongs to a different Server")
					}
					return proofFixture(), nil
				})
				if err != nil || plan.Digest(s) != saved || checks != 1 || !p.Impact.BackupRequired {
					t.Fatal("review changed discovery or skipped the backup", err)
				}
				c := p.Services[0]
				if c.Definition == nil || c.Definition.From != "v0.1 to v0.2" || !hasLogo(c.Definition.Body) || len(c.Definition.Logo) == 0 ||
					c.imageCurrent() != settingsOnly || c.current() || c.Definition.ConfigHash == c.ConfigHash || c.Definition.Hash != sum(c.Definition.Body) {
					t.Fatal("missing change or incorrect identity")
				}
				if !slices.Contains(p.Impact.Changes, composeHistory+"/"+sum(original)+"/docker-compose.yml") ||
					!bytes.Equal(original, p.definitions["portainer"]) || p.Logo {
					t.Fatal("preview did not preserve the original project")
				}
				brief := strings.Join(p.Impact.Review(), " ")
				for _, want := range []string{"read-only sign-in logo", "Restart Portainer Server", "Backup verified", "administration pauses", "Never downgrade", "access rules", "No automatic settings rollback"} {
					if !strings.Contains(brief, want) {
						t.Fatalf("missing %s in %s", want, brief)
					}
				}
				script, err := p.upgradeScript("prepared")
				if err != nil {
					t.Fatal(err)
				}
				// The generated JSON string is quoted for Python.
				if bytes.Contains(script, []byte("\\\"Downloads\\\":[]")) != settingsOnly || strings.Contains(brief, "Download images") == settingsOnly {
					t.Fatal("unexpected image pulls", brief)
				}
				policy, err := json.Marshal(p.Upgrade)
				if err != nil {
					t.Fatal(err)
				}
				for _, private := range []string{"private-local-comment", "synthetic-dns-secret", "synthetic-agent-secret", "100.64.0.3", "100.64.0.6"} {
					if bytes.Contains(policy, []byte(private)) || bytes.Contains(script, []byte(private)) {
						t.Fatal("local data in review or policy")
					}
				}
				if settingsOnly && !slices.Equal(p.Impact.Restarts, []string{"Portainer Server"}) || !settingsOnly && len(p.Impact.Restarts) != len(p.Services) {
					t.Fatal(p.Impact.Restarts)
				}
				checkDefinitionResult(t, p.Upgrade)
			})
		}
	}
}

func checkDefinitionResult(t *testing.T, u Upgrade) {
	t.Helper()
	rows := make([]Result, len(u.Services))
	err := u.run(t.Context(), rows, func(active Upgrade, name string) (string, Upgrade, error) {
		after := active.installed()
		index := slices.IndexFunc(active.Services, func(c upgradeService) bool { return c.Name == name })
		c := active.Services[index]
		got := &after.Services[index]
		got.ContainerID, got.Current = strings.Repeat("9", 64), c.Target
		if !c.imageCurrent() {
			got.ImageID, got.Manifest = c.Proposed.Config, c.Proposed.Manifest
		}
		if name == "agent" {
			got.Reference = "portainer/agent:" + c.Target
		}
		if name == "portainer" {
			after.Server.Version = c.Target
		}
		if d := c.Definition; d != nil {
			got.ConfigHash, got.FileHash, got.Definition = d.ConfigHash, d.Hash, nil
			if d.Logo != nil {
				after.Logo, after.LogoDigest = true, sum(d.Logo)
			}
			for _, mutate := range []func(*Upgrade){
				func(u *Upgrade) { u.Services[index].FileHash = c.FileHash },
				func(u *Upgrade) { u.Services[index].ConfigHash = c.ConfigHash },
				func(u *Upgrade) { u.Services[index].ContainerID = c.ContainerID },
				func(u *Upgrade) { u.Services[index].ImageID = shaID("f") },
				func(u *Upgrade) { u.AccessDigest = "stale-grant" },
				func(u *Upgrade) { u.EnvDigest = "new-secret" },
				func(u *Upgrade) { u.LogoDigest = "different" },
				func(u *Upgrade) { u.PasswordDigest = "different" },
				func(u *Upgrade) { u.Settings = "different" },
			} {
				changed := after.installed()
				mutate(&changed)
				if verified(active, changed, index, c, "changed") {
					t.Fatal("accepted a changed or incomplete installation")
				}
			}
		}
		return "changed", after, nil
	})
	if err != nil || !ValidResults(rows) {
		t.Fatal(err, rows)
	}
	for i, r := range rows {
		c := u.Services[i]
		if r.ImageChanged == c.imageCurrent() || r.DefinitionChanged != (c.Definition != nil) ||
			r.Restart == "yes" && c.current() || r.Version != c.Target || r.PreviousVersion != c.Current {
			t.Fatal("wrong observed outcome", r)
		}
	}
}
