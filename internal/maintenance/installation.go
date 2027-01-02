package maintenance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

var ErrNoManagedRole = errors.New("Check Docker and identify the Stacksmith Server or Agent on this host.")
var ErrStatusFile = errors.New("Check the protected " + statusPath + " left by host setup.")

// Selection is based on both protected files and the running installation.
// A discovered image or a managed label alone never grants authority.
func managedServices(s discovery.Snapshot, routing bool) ([]upgradeService, error) {
	if s.OS != "linux" || !s.Docker || s.Role != "server" && s.Role != "agent" && s.Role != "combined" {
		return nil, ErrNoManagedRole
	}
	m := s.Maintenance
	switch {
	case len(m.Pending) > 0 || slices.ContainsFunc(s.Containers, func(c discovery.Container) bool { return c.Name == "portainer_agent__stacksmith_previous" }):
		return nil, errors.New("Resolve the interrupted maintenance operation first. Preserve the journals, images and rollback containers.")
	case m.ServiceRunning():
		return nil, errors.New("Maintenance is running. Wait for it to finish and check the result.")
	case !m.TimerKnown || m.ServiceState == "" || m.TimerState == "" ||
		slices.ContainsFunc(s.Issues, func(id string) bool { return strings.HasPrefix(id, "maintenance.") }) ||
		!m.Installed && (m.TimerState != "absent" || m.ServiceState != "absent"):
		return nil, errors.New("Cannot confirm the maintenance lock, recovery history or scheduler. Check local status and the private journals first.")
	}
	ownership := errors.New("Cannot confirm Stacksmith ownership of the running services. Check the protected project, Agent network and live containers. No replacement is planned.")
	if s.Role != "agent" && !routing {
		return nil, ownership
	}
	byName := map[string]discovery.Container{}
	for _, x := range s.Containers {
		switch x.Kind {
		case "traefik":
			if x.Project != "stacksmith" && x.Name != "stacksmith_traefik" && x.Owner != "stacksmith" {
				continue // Another router is not part of this project.
			}
		case "agent", "portainer":
		default:
			if x.Project == "stacksmith" || x.Name == "portainer_agent" || x.Name == "stacksmith_traefik" || x.Name == "stacksmith_portainer" {
				return nil, ownership
			}
			continue
		}
		if _, exists := byName[x.Kind]; exists || x.Owner != "stacksmith" || x.State != "running" || x.Health != "" && x.Health != "healthy" ||
			!digest.MatchString(x.ImageID) || !plan.ValidID.MatchString(x.ID) || x.Privileged || x.WritableHostRoot || len(x.Capabilities) != 0 {
			return nil, ownership
		}
		if x.Kind == "agent" {
			if x.Project != "" || x.Service != "" || !agentVersion.MatchString(x.Image) || len(x.Volumes) != 0 || x.HostNetwork {
				return nil, errors.New("Check the standalone Portainer Agent. It must use a numeric version, its private network and only the managed bind mounts.")
			}
		} else {
			if x.Image != "traefik:latest" && x.Kind == "traefik" || x.Image != "portainer/portainer-ce:latest" && x.Kind == "portainer" {
				return nil, errors.New("This project uses a pinned or unrecognized image. Keep its existing policy and review image changes with the project owner.")
			}
			if x.Project != "stacksmith" || x.Service != x.Kind || !plan.ValidID.MatchString(x.ConfigHash) {
				return nil, ownership
			}
			volume := "stacksmith_portainer-data"
			if x.Kind == "traefik" {
				volume = "stacksmith_traefik-certificates"
			}
			if !slices.Equal(x.Volumes, []string{volume}) {
				return nil, errors.New("Check the managed volume " + volume + " and preserve the existing data. A missing, extra or unrecognized volume needs review.")
			}
		}
		byName[x.Kind] = x
	}
	if s.Role != "server" && (!base.CheckAgentState(s, s.Role == "combined") || !s.Tailscale.ServeKnown || s.Tailscale.AgentFunnel) {
		return nil, ownership
	}
	role := s.Role
	if role == "agent" {
		role = "join"
	}
	if routing && !base.CheckCoreState(s, role) {
		return nil, ownership
	}
	var list []upgradeService
	for _, name := range []string{"portainer", "agent", "traefik"} {
		x, found := byName[name]
		expected := name == "portainer" && s.Role != "agent" || name == "agent" && s.Role != "server" || name == "traefik" && routing
		if found != expected {
			return nil, ownership
		}
		if found {
			list = append(list, upgradeService{Name: name, Reference: x.Image, ContainerID: x.ID, ImageID: x.ImageID, ConfigHash: x.ConfigHash})
		}
	}
	return list, nil
}

// The local command never installs, enables, disables or invokes a timer.
// Verify the owner and scope of a coexisting scheduler before sharing its lock.
func scheduler(ctx context.Context, s discovery.Snapshot, cfg config) (string, error) {
	m := s.Maintenance
	if !m.Installed {
		return "", nil
	}
	data, configErr := readProtected(configPath, 65536)
	implementation, scriptErr := readProtected(scriptPath, discovery.MaxProbeBytes)
	owner := upgradeOwner(s, cfg, data, implementation)
	if configErr != nil || scriptErr != nil || owner == absent ||
		owner == coreJob && (state.CheckPath(scriptPath, true) != nil || state.CheckPath(configPath, true) != nil) {
		return "", errors.New("The installed scheduler and project do not match. Review ownership and update policy with the scheduler owner.")
	}
	if err := verifyUnits(ctx, owner, nil); err != nil {
		return "", err
	}
	return sum(data), nil
}

func upgradeOwner(s discovery.Snapshot, cfg config, data, implementation []byte) installation {
	owner := timerOwner(s.Maintenance, data, implementation)
	current, valid := parseConfig(data)
	// Core leaves an Agent's optional router outside scheduled work. The
	// one-time review includes it without changing the scheduler's scope.
	if !valid || current.StatusURL != cfg.StatusURL ||
		owner == coreJob && !bytes.Equal(implementation, script(s.Role != "server", "", "")) ||
		(current.Core != nil) != (s.Role != "agent") ||
		current.Core != nil && (cfg.Core == nil || current.Core.Directory != cfg.Core.Directory || current.Core.Project != cfg.Core.Project || !slices.Equal(current.Core.Files, cfg.Core.Files)) {
		return absent
	}
	return owner
}

func inspectRunning(ctx context.Context, c *upgradeService, arch string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := command(ctx, nil, "docker", "container", "inspect", "--format", "{{json .}}", c.ContainerID)
	if err != nil {
		return errors.New("The local container is unavailable. Check status and review the upgrade again.")
	}
	meta, err := command(ctx, nil, "docker", "image", "inspect", "--format", "{{json .}}", c.ImageID)
	if err != nil {
		return errors.New("The running image is unavailable. Check Docker and keep the original images for recovery.")
	}
	return c.runningImage(raw, meta, arch)
}

func (c *upgradeService) runningImage(raw, meta, arch string) error {
	// Keep all Docker output private. Older classic stores omit the
	// ImageManifestDescriptor and report the config ID directly.
	var record struct {
		ID, Image               string
		ImageManifestDescriptor *imageDescriptor
		State                   struct {
			Running   bool
			StartedAt string
		}
	}
	if len(raw) > discovery.MaxProbeBytes || json.Unmarshal([]byte(raw), &record) != nil || record.ID != c.ContainerID || record.Image != c.ImageID {
		return errors.New("The local container changed or is unavailable. Check status and review the upgrade again.")
	}
	// A Docker restart can leave both the container and image IDs intact.
	// Keep the exact start time for the locked comparison and worker check.
	// Inert registry fixtures can identify an image without running it.
	c.StartedAt = ""
	if record.State.Running {
		started, err := time.Parse(time.RFC3339Nano, record.State.StartedAt)
		if err != nil || started.IsZero() {
			return errors.New("Cannot confirm when " + c.label() + " started. Check the running container before upgrading.")
		}
		c.StartedAt = record.State.StartedAt
	}
	var image localImage
	if len(meta) > discovery.MaxProbeBytes || json.Unmarshal([]byte(meta), &image) != nil ||
		image.ID != c.ImageID || image.Config == nil || !image.matches(arch) || !image.fromRepository(c.Reference) {
		return errors.New("Check the running image's repository digest and Linux architecture. Preserve unrecognized images for review.")
	}
	if d := record.ImageManifestDescriptor; d != nil {
		// A direct digest pull can omit descriptor.platform. In that case
		// require the exact manifest ID and the platform from image inspect.
		direct := d.Platform == (platform{}) && d.Digest == image.ID
		if !digest.MatchString(d.Digest) || !direct && !d.Platform.matches(arch) {
			return errors.New("Cannot verify the running image for this platform. Check Docker and the selected architecture.")
		}
		c.Manifest = d.Digest
	}
	if c.Name == "traefik" {
		c.Current = strings.TrimPrefix(image.Config.Labels["org.opencontainers.image.version"], "v")
		if !numericVersion.MatchString(c.Current) {
			return errors.New("Cannot establish the running Traefik version. Check the image and version label before replacing it.")
		}
	}
	return nil
}

// Both an upgrade and a returning operator must recognize the installed
// project before trusting its status route. The local check never performs
// a DNS lookup, contacts Portainer or starts a service.
type localProject struct {
	Upgrade
	target      recovery.StatusTarget
	loginURL    string
	env         []byte
	definitions map[string][]byte
}

func readProject(ctx context.Context, s discovery.Snapshot) (localProject, error) {
	var u localProject
	if err := ctx.Err(); err != nil {
		return u, err
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return u, errors.New("Checking installed services needs administrator access on the local Linux host.")
	}
	if host, err := discovery.LocalHostname(); err != nil || s.Host != host || s.Arch != runtime.GOARCH {
		return u, errors.New("The host or architecture changed. Check this host before continuing.")
	}
	u.Host, u.Arch, u.Role = s.Host, s.Arch, s.Role
	u.Scheduled = s.Maintenance.Installed
	if _, err := os.Lstat("/etc/stacksmith/docker"); !errors.Is(err, os.ErrNotExist) {
		return u, errors.New("Check the reserved Docker configuration path before continuing.")
	}
	_, err := os.Lstat(coreDir)
	routing := !errors.Is(err, os.ErrNotExist)
	u.Services, err = managedServices(s, routing)
	if err != nil {
		return u, err
	}
	progress.Report(ctx, "Checking protected service settings and the Portainer status route")
	status, err := state.Read(statusPath)
	if err != nil {
		return u, ErrStatusFile
	}
	u.target, err = recovery.ReadStatusTarget(s)
	if err != nil {
		return u, err
	}
	u.Server.Host = u.target.Host()
	if strings.TrimSpace(string(status)) != u.Server.StatusURL() {
		return u, errors.New("The installed Server changed. Check host settings before continuing.")
	}
	u.Config.StatusURL = u.Server.StatusURL()
	files := []string{sum(status)}
	if routing {
		u.definitions = make(map[string][]byte)
		if err := base.VerifyFilter(ctx); err != nil {
			return u, err
		}
		project := &coreConfig{Directory: coreDir, Project: "stacksmith"}
		if s.Role != "agent" {
			project.Files = append(project.Files, coreDir+"/docker-compose.yml")
		}
		project.Files = append(project.Files, coreDir+"/traefik.yml")
		u.Config.Core = project
		if state.CheckPrivateDir(coreDir) != nil {
			return u, errors.New("Check the owner and permissions of /etc/stacksmith/core.")
		}
		for _, dir := range []string{coreDir + "/dynamic", coreDir + "/certs"} {
			if state.CheckPrivateDir(dir) != nil {
				return u, errors.New("Check the protected Traefik certificate and dynamic configuration directories.")
			}
		}
		settings := append(slices.Clone(project.Files), coreDir+"/.env")
		if s.Role != "agent" {
			settings = append(settings, coreDir+"/admin-password")
		}
		for _, path := range settings {
			data, err := state.Read(path)
			if err != nil || len(data) == 0 || len(data) > 1<<20 {
				return u, errors.New("The private Compose project is missing, unsafe or incomplete. Preserve the current files for review.")
			}
			switch path {
			case coreDir + "/docker-compose.yml", coreDir + "/traefik.yml":
				for i := range u.Services {
					c := &u.Services[i]
					if c.file() == path {
						c.FileHash = sum(data)
						u.definitions[c.Name] = data
					}
				}
			case coreDir + "/admin-password":
				u.PasswordDigest = sum(data)
			}
			if path == coreDir+"/docker-compose.yml" && hasLogo(data) {
				u.Logo = true
				logo, err := state.Read(coreDir + "/stacksmith.svg")
				if err != nil || len(logo) == 0 {
					return u, errors.New("Check the Portainer logo file mounted by the protected project.")
				}
				u.LogoDigest = sum(logo)
			}
			if path == coreDir+"/.env" {
				u.env, u.EnvDigest = data, sum(data)
				u.loginURL = u.target.LoginURL(data)
				for line := range strings.SplitSeq(string(data), "\n") {
					if ip, ok := strings.CutPrefix(line, "TRAEFIK_TAILSCALE_IP="); ok {
						addr, parseErr := netip.ParseAddr(ip)
						if u.RouterAddress != "" || parseErr != nil || !addr.Is4() || !slices.Contains(s.Tailscale.IPs, ip) {
							return u, errors.New("Check the router's configured address against this host's Tailscale IPv4 address.")
						}
						u.RouterAddress = ip
					}
					if key, ok := strings.CutPrefix(line, "AGENT_SECRET="); ok && s.Role != "agent" {
						if u.SecretDigest != "" || len(key) < 32 {
							return u, errors.New("Check the private management secret in the installed settings.")
						}
						u.SecretDigest = sum([]byte(key))
					}
				}
			}
		}
		if u.RouterAddress == "" {
			return u, errors.New("Cannot verify the local Traefik listener. Review the protected project settings.")
		}
	}
	if s.Role == "agent" {
		secret, err := state.Read("/etc/stacksmith/agent-secret")
		if err != nil || len(strings.TrimSpace(string(secret))) < 32 {
			return u, errors.New("Check the private Agent secret left by host setup.")
		}
		files = append(files, sum(secret))
		u.SecretDigest = sum([]byte(strings.TrimSpace(string(secret))))
	}
	if u.SecretDigest == "" {
		return u, errors.New("Check the installed management credentials before continuing.")
	}
	owner, err := scheduler(ctx, s, u.Config)
	if err != nil {
		return u, err
	}
	u.Settings = plan.Digest(append(files, owner, s.Maintenance.ScriptSHA256))
	return u, ctx.Err()
}

// Retained identifies a reviewed local project across a pause at the
// terminal. The binding covers credentials without keeping their contents.
type Retained struct {
	Target   recovery.StatusTarget
	LoginURL string
	binding  string
}

func Recognize(ctx context.Context, s discovery.Snapshot) (Retained, error) {
	u, err := readProject(ctx, s)
	if err != nil {
		return Retained{}, err
	}
	if s.Role != "agent" && u.loginURL == "" {
		return Retained{}, errors.New("Check the installed Portainer hostname and sign-in route in the protected project.")
	}
	return Retained{Target: u.target, LoginURL: u.loginURL, binding: plan.Digest(u.Upgrade)}, nil
}

func readInstallation(ctx context.Context, s discovery.Snapshot) (Upgrade, error) {
	project, err := readProject(ctx, s)
	if err == nil {
		err = project.compareDefinitions(ctx, base.ManagedDefinition, composeHash)
	}
	u := project.Upgrade
	if err != nil {
		return u, err
	}
	u.Server, err = project.target.Observe(ctx)
	if err != nil {
		return u, err
	}
	for i := range u.Services {
		c := &u.Services[i]
		switch c.Name {
		case "portainer":
			c.Current = u.Server.Version
		case "agent":
			c.Current = strings.TrimPrefix(c.Reference, "portainer/agent:")
		}
		if err := inspectRunning(ctx, c, s.Arch); err != nil {
			return u, err
		}
		if c.StartedAt == "" {
			return u, errors.New("Cannot confirm " + c.label() + " is running. Check its status before upgrading.")
		}
		if !numericVersion.MatchString(c.Current) {
			return u, errors.New("Check the running service versions. A stable numeric version is required.")
		}
	}
	return u, nil
}
