// Package maintenance integrates with the original host-local updater. Existing
// jobs are observed in place. Timer changes and workload updates require
// independent approvals.
package maintenance

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

const (
	configPath = "/etc/stacksmith-maintenance.json"
	statusPath = "/etc/stacksmith/status-url"
	scriptPath = "/usr/local/libexec/stacksmith-maintenance.py"
	unitPath   = "/etc/systemd/system/stacksmith-maintenance."
	coreDir    = "/etc/stacksmith/core"
	journalDir = "/var/lib/stacksmith-maintenance"

	unconfirmedServer = "Cannot confirm the Portainer Server image and Compose project. Check the running service."
)

// ErrAgentOnlyServerUpdate distinguishes a known Agent host from a Server
// whose image could not be verified. Both keep the v1 diagnostic.
var ErrAgentOnlyServerUpdate = errors.New(unconfirmedServer)

var (
	//go:embed assets/maintain.py
	legacy []byte
	//go:embed assets/core.py
	extension []byte
	//go:embed assets/report.py
	reportPolicy []byte
	//go:embed assets/stacksmith-maintenance.timer
	timer []byte
	//go:embed assets/stacksmith-maintenance.service
	service []byte

	agentVersion = regexp.MustCompile("^portainer/agent:[0-9]+[.][0-9]+[.][0-9]+$")
	digest       = regexp.MustCompile("^sha256:[a-f0-9]{64}$")
)

// ValidTarget also recognizes the coordinator's version-specific Agent
// request so a workstation can reject incomplete previews before SSH.
func ValidTarget(target string) bool {
	switch target {
	case "install", "enable", "disable", "update", "update-server":
		return true
	}
	version, ok := strings.CutPrefix(target, "agent-v")
	return ok && agentVersion.MatchString("portainer/agent:"+version)
}

// Normalize Windows working trees to the LF format used by Linux installs.
func lf(b []byte) []byte  { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func script(agent bool, backedUpImage, backedUpContainer string) []byte {
	return scriptWithPolicy(agent, backedUpImage, backedUpContainer, "")
}

func scriptWithPolicy(agent bool, backedUpImage, backedUpContainer, policy string) []byte {
	source := lf(legacy)
	prefix, main, ok := bytes.Cut(source, []byte(`if __name__ == "__main__":`))
	if !ok {
		panic("embedded updater missing entry point")
	}
	var buf bytes.Buffer
	buf.Write(prefix)
	withAgent := "False"
	if agent {
		withAgent = "True"
	}
	fmt.Fprintf(&buf, "WITH_AGENT = %s\nBACKED_UP_IMAGE = %q\nBACKED_UP_CONTAINER = %q\n", withAgent, backedUpImage, backedUpContainer)
	buf.Write(lf(extension))
	buf.WriteString(policy)
	buf.WriteString("\n\nif __name__ == \"__main__\":")
	buf.Write(main)
	return buf.Bytes()
}

type coreConfig struct {
	Directory           string   `json:"directory"`
	Project             string   `json:"project"`
	Files               []string `json:"files"`
	PortainerAutoUpdate bool     `json:"portainer_without_backup"`
}
type config struct {
	StatusURL string      `json:"status_url"`
	Core      *coreConfig `json:"core,omitempty"`
}

type Change struct {
	Target       string               `json:"target"`
	Impact       plan.Impact          `json:"impact"`
	ConfigDigest string               `json:"configDigest"`
	ScriptDigest string               `json:"scriptDigest"`
	WithAgent    bool                 `json:"withAgent"`
	ServerImage  string               `json:"serverImage,omitempty"`
	ServerID     string               `json:"serverId,omitempty"`
	Receipt      string               `json:"receipt,omitempty"`
	History      string               `json:"oneTimeHistory,omitempty"`
	Services     map[string][2]string `json:"services,omitempty"`
	config       []byte
	// Rebuilt from the verified receipt at apply. Its creation time is
	// already bound by Receipt. Keep the serialized change format intact.
	backupExpires time.Time
}

func newConfig(s discovery.Snapshot, urlData []byte) ([]byte, error) {
	value := strings.TrimSpace(string(urlData))
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/" && u.Path != "/api/status") {
		return nil, errors.New("Set status-url to the trusted Portainer HTTPS address without credentials.")
	}
	cfg := config{StatusURL: "https://" + u.Host + "/api/status"}
	if s.Role == "server" || s.Role == "combined" {
		cfg.Core = &coreConfig{Directory: coreDir, Project: "stacksmith", Files: []string{coreDir + "/docker-compose.yml", coreDir + "/traefik.yml"}}
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func parseConfig(data []byte) (config, bool) {
	var cfg config
	var core json.RawMessage
	if !json.Valid(data) || !configFields(data, map[string]any{
		"status_url": &cfg.StatusURL, "core": &core,
	}) || cfg.StatusURL == "" {
		return config{}, false
	}
	if core != nil {
		c := &coreConfig{}
		if !configFields(core, map[string]any{
			"directory": &c.Directory, "project": &c.Project, "files": &c.Files,
			"portainer_without_backup": &c.PortainerAutoUpdate,
		}) || c.Directory == "" || c.Project == "" || len(c.Files) == 0 {
			return config{}, false
		}
		cfg.Core = c
	}
	return cfg, true
}

// The Python updater checks exact key names. Decoding straight into a Go
// struct would silently accept case variants, duplicates and null values.
func configFields(data []byte, fields map[string]any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for d.More() {
		key, _ := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if !ok || fields[name] == nil || d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) ||
			json.Unmarshal(value, fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	return true
}

func prepare(s discovery.Snapshot, target string, cfgBytes []byte, verify func(string) (recovery.VerifiedBackup, error)) (Change, error) {
	fail := func(message string) (Change, error) { return Change{}, errors.New(message) }
	if s.OS != "linux" || !s.Docker || s.Role == "unknown" || s.Role == "" {
		return fail("Check Docker access and identify the Portainer Server or Agent on this Linux host.")
	}
	m := s.Maintenance
	if len(m.Pending) > 0 {
		return fail("Maintenance was interrupted. Keep the original journal and rollback containers. Resolve recovery with the owner first.")
	}
	if m.ServiceRunning() {
		return fail("Maintenance is running. Wait for it to finish and check the result.")
	}
	for _, issue := range s.Issues {
		if strings.HasPrefix(issue, "maintenance.") {
			return fail("Maintenance checks are incomplete. Review status and the private updater files before making changes.")
		}
	}
	if target == "install" && m.Installed {
		return fail("Maintenance files already exist. Check this host with stacksmith status before changing the installation.")
	}
	if target != "install" && (!m.Installed || !m.ConfigKnown) {
		return fail("Cannot read the installed updater settings. Check maintenance on this host.")
	}
	cfg, valid := parseConfig(cfgBytes)
	if !valid {
		return fail("Check the format of the installed updater settings.")
	}
	if target != "install" && cfg.StatusURL != m.StatusURL {
		return fail("The updater settings changed during inspection. Review them again.")
	}
	c := Change{Target: target, ConfigDigest: sum(cfgBytes), config: cfgBytes}
	var server, proxy, agent *discovery.Container
	for i := range s.Containers {
		x := &s.Containers[i]
		if x.Name == "portainer_agent__stacksmith_previous" {
			return fail("A previous Agent remains. Preserve it and check the recovery journal.")
		}
		switch x.Kind {
		case "portainer":
			if server != nil {
				return fail("Multiple Portainer Servers found. Check which one belongs to this installation.")
			}
			server = x
		case "traefik":
			if proxy != nil {
				return fail("Multiple Traefik routers found. Check which one belongs to this installation.")
			}
			proxy = x
		case "agent":
			if agent != nil {
				return fail("Multiple Portainer Agents found. Check which one belongs to this installation.")
			}
			agent = x
		}
	}
	c.WithAgent = agent != nil
	if agent != nil {
		if agent.Name != "portainer_agent" || !agentVersion.MatchString(agent.Image) || agent.State != "running" || agent.Project != "" || len(agent.Volumes) > 0 {
			return fail("Check that portainer_agent runs as a standalone container with a numeric version and only bind mounts.")
		}
		loopback := false
		for _, p := range agent.Ports {
			if p.ContainerPort == 9001 && p.Protocol == "tcp" && p.HostPort == 9001 && p.HostIP == "127.0.0.1" {
				loopback = true
			}
		}
		if !loopback {
			return fail("The updater needs the Agent health check at 127.0.0.1:9001. Check the private port mapping.")
		}
	}
	if cfg.Core != nil {
		for _, entry := range []struct {
			x              *discovery.Container
			service, image string
		}{{server, "portainer", "portainer/portainer-ce:latest"}, {proxy, "traefik", "traefik:latest"}} {
			x := entry.x
			if x == nil || x.State != "running" || x.Project != cfg.Core.Project || x.Project == "" || x.Name != "stacksmith_"+entry.service || x.Service != entry.service || x.Image != entry.image || x.ConfigHash == "" {
				return fail("Cannot identify the managed " + entry.service + " container. Check the running image and Compose project.")
			}
		}
	} else if !c.WithAgent {
		return fail("No managed Compose project or standalone Agent found.")
	}
	c.ScriptDigest = sum(script(c.WithAgent, "", ""))
	isLegacy := m.ScriptSHA256 == sum(lf(legacy))
	if target != "install" && m.ScriptSHA256 != c.ScriptDigest && !isLegacy {
		return fail("Unrecognized updater script. Preserve it and review the installation with the owner.")
	}
	c.Impact = plan.Impact{
		Changes: []string{}, Preserves: []string{"application stacks and data", "existing Tailscale Serve configuration"},
		Restarts: []string{}, Downtime: "none", Recovery: "Preserve the legacy lock, maintenance journal and all existing images.",
		Verification: []string{"validate Compose ownership and HTTPS status or agent health"},
	}
	if version, ok := strings.CutPrefix(target, "agent-v"); ok {
		if !ValidTarget(target) || cfg.Core != nil || s.Role != "agent" ||
			!m.Disabled() || !c.WithAgent {
			return fail("An Agent rollout needs a numeric version, an Agent-only host and a timer that is inactive and disabled at boot.")
		}
		c.Impact.Changes = []string{"Require Portainer Server " + version + " before changing this agent"}
		target = "update"
	}
	// The installed Agent runs outside Compose. Keep the original verification
	// record in saved plans, but describe only this updater's checks locally.
	checks := []string{"Read the Server version over HTTPS."}
	if cfg.Core != nil {
		checks = append(checks, "Check Traefik's Compose project and files.")
	}
	if c.WithAgent {
		checks = append(checks, "Check the local Agent's health and version.")
	}
	switch target {
	case "install":
		c.Impact.Changes = []string{"install root-owned maintenance configuration, compatible updater and disabled systemd units", "run updater preflight without image pulls"}
		c.Impact.Preserves = append(c.Impact.Preserves, "timer remains disabled", "Portainer Server updates remain manual")
		c.Impact = c.Impact.WithReviewChecks([]string{
			"Install the updater, protected settings, systemd service and timer.",
			"Check the installation without downloading images or restarting services.",
			"Scheduling stays off until you enable it. Portainer Server updates stay manual.",
			"If interrupted, inspect installed files before retrying.",
		}, checks)
	case "enable":
		if m.ServiceState == "failed" || m.ServiceResult != "" && m.ServiceResult != "success" {
			return fail("The last maintenance run failed. Check the service journal and resolve recovery before enabling the timer.")
		}
		if m.Enabled && m.Active {
			return fail("Scheduled maintenance is already enabled. See stacksmith status for the next run.")
		}
		if isLegacy || !m.Disabled() || cfg.Core != nil && cfg.Core.PortainerAutoUpdate {
			return fail("Only a paused Stacksmith timer with automatic Server updates off can resume here.")
		}
		c.Impact.Changes = []string{"enable persistent daily systemd maintenance at 04:00 UTC plus up to 15 minutes; a missed run may start immediately"}
		c.Impact.Verification = append(c.Impact.Verification, "check timer activation")
		checks = append(checks, "Check timer activity and the boot setting.")
		fallthrough
	case "update":
		if cfg.Core != nil {
			c.Impact.Changes = append(c.Impact.Changes, "pull Traefik latest and replace only when the image changes")
			c.Impact.Restarts = append(c.Impact.Restarts, "stacksmith_traefik")
		}
		if c.WithAgent {
			c.Impact.Changes = append(c.Impact.Changes, "match the running Portainer Server version, refusing an agent downgrade")
			c.Impact.Restarts = append(c.Impact.Restarts, "portainer_agent")
		}
		c.Impact.Preserves = append(c.Impact.Preserves, "Portainer Server and existing update policy")
		c.Impact.Downtime = "brief routing or management interruption if an image changes"
		c.Impact.Recovery = "The updater attempts scoped rollback on failure. Preserve pending journals and review recovery before retrying."
		const agentImpact = "No downgrades. Replacing the Agent briefly interrupts management."
		if version, pinned := strings.CutPrefix(c.Target, "agent-v"); pinned {
			c.Impact = c.Impact.WithReviewChecks([]string{
				"Match the Agent to Portainer Server " + version + ".",
				"Stop if the Server version differs.",
				agentImpact,
				"Apps and data stay in place. The timer stays off.",
				"The updater attempts rollback on failure. Check recovery before retrying.",
			}, append(checks, "After the update, confirm the Agent connection in Portainer."))
		} else {
			lines := []string{"Run maintenance once using saved settings. Scheduling stays unchanged."}
			if target == "enable" {
				lines = []string{"Start the timer now and enable it at boot.",
					"Run daily at 04:00 UTC with up to 15 minutes of random delay.",
					"A missed run may start immediately.", "Check for another scheduler first."}
			}
			if cfg.Core != nil {
				lines = append(lines, "Restart Traefik only if its latest image changes. Routing pauses briefly during a restart.")
			}
			if c.WithAgent {
				lines = append(lines, "Match the Agent to the Server version.", agentImpact)
			}
			lines = append(lines, "This run leaves Portainer Server, apps and CLI intact.")
			if isLegacy && cfg.Core != nil && cfg.Core.PortainerAutoUpdate {
				lines = append(lines, "The separate legacy updater can still update the Server without a backup.")
			}
			c.Impact = c.Impact.WithReviewChecks(append(lines, "The updater attempts rollback if a replacement fails."), checks)
		}
	case "update-server":
		if cfg.Core == nil && s.Role == "agent" && server == nil {
			return Change{}, ErrAgentOnlyServerUpdate
		}
		if cfg.Core == nil || !digest.MatchString(server.ImageID) || !plan.ValidID.MatchString(server.ID) {
			return fail(unconfirmedServer)
		}
		c.ServerImage = server.ImageID
		c.ServerID = server.ID
		proof, err := verify(c.ServerImage)
		if err != nil {
			return Change{}, err
		}
		if !plan.ValidID.MatchString(proof.Digest) || !time.Now().Before(proof.Expires) {
			return fail("Check for a verified backup under 24 hours old for this running Portainer Server image.")
		}
		c.Receipt, c.backupExpires = proof.Digest, proof.Expires
		c.Impact.Changes = []string{"pull Portainer CE latest and replace the server if the image changes"}
		c.Impact.Restarts = []string{"stacksmith_portainer"}
		c.Impact.BackupRequired = true
		c.Impact.Downtime = "Portainer management unavailable during replacement or migration"
		c.Impact.Recovery = "No automatic database downgrade. Preserve the transaction journal and restore a compatible backup after manual review."
		c.Impact.Verification = []string{"confirm the running server image matches the backup before replacement", "verify Portainer HTTPS response after startup"}
		c.Impact = c.Impact.WithReviewChecks([]string{
			"Matching backup verified until " + proof.Expires.UTC().Format("2 Jan at 15:04:05 UTC") + ".",
			"Download the latest Portainer CE image. Restart the Server only if the image changes.",
			"Administration pauses during replacement and any database migration.",
			"No automatic database downgrade. Recovery may require restoring a compatible backup.",
			"Apps, the CLI and scheduling stay in place.",
		}, []string{
			"Recheck that the running Server image matches the backup before replacement.",
			"Confirm the Server responds over HTTPS after startup.",
		})
	default:
		return fail("Choose maintenance install, enable, disable or update.")
	}
	if target == "update" || target == "update-server" {
		c.Services = make(map[string][2]string)
		for _, x := range []*discovery.Container{server, proxy, agent} {
			if x == nil || (x.Kind == "portainer") != (target == "update-server") || x.Kind == "traefik" && cfg.Core == nil {
				continue
			}
			if !plan.ValidID.MatchString(x.ID) || !digest.MatchString(x.ImageID) {
				return fail("Cannot confirm the running container and image. Check Docker on this host before updating.")
			}
			c.Services[x.Kind] = [2]string{x.ID, x.ImageID}
		}
	}
	return c, nil
}

// Only the manually invoked policy can report this exit code. Never copy
// Python or Compose diagnostics into operator output.
const backupExpiredExit = 79

// Keep the installed updater unmodified. Both checks run under its lock.
// Once Compose starts, allow recovery and journal writes to finish even
// when the backup expires during startup or migration.
func invocation(c Change) []byte {
	var policy string
	if c.Target == "update-server" {
		policy = fmt.Sprintf(`
class ServerUpdater(Updater):
    replacing = False

    def require_backup(self):
        if time.time_ns() >= %d:
            raise SystemExit(%d)

    def save(self, component, state):
        if component == "portainer" and "pending" in state and not self.replacing:
            self.require_backup()
        return super().save(component, state)

    def compose(self, *args):
        if args[0] == "up":
            self.require_backup()
            self.replacing = True
        return super().compose(*args)

Updater = ServerUpdater
`, c.backupExpires.UnixNano(), backupExpiredExit)
	} else if version, pinned := strings.CutPrefix(c.Target, "agent-v"); pinned {
		policy = fmt.Sprintf(`
class RolloutUpdater(Updater):
    def server_version(self):
        current = super().server_version()
        if current != %q:
            raise Error("approved Portainer Server version changed")
        return current

Updater = RolloutUpdater
`, version)
	}
	if len(c.Services) > 0 {
		identities, _ := json.Marshal(c.Services)
		policy += fmt.Sprintf("\nEXPECTED_SERVICES = json.loads(%q)\nSETTINGS_DIGEST = %q\n", identities, c.ConfigDigest)
		policy += string(lf(reportPolicy))
	}
	return scriptWithPolicy(c.WithAgent, c.ServerImage, c.ServerID, policy)
}
