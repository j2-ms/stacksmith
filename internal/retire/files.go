package retire

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	settings       = "/etc/stacksmith"
	maintenanceDir = "/var/lib/stacksmith-maintenance"
	reviews        = "saved CLI reviews and rollback evidence"
	history        = "operation records used to inspect earlier changes"
	private        = "setup settings and credentials needed to reuse this installation"
	project        = "the protected Compose project and local credentials"
	archive        = "private backup receipts and staged plaintext"
	backup         = "recovery settings, API keys and passwords needed to read independent backups"
	scheduler      = "retained scheduler settings and maintenance history"
	handoff        = "prepared app handoffs including generated secrets"
	executable     = "saved executables and offline recovery tools"
)

var (
	appName    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	restoreDir = regexp.MustCompile(`^restore-[a-f0-9]{12}-[0-9]+$`)
)

// Keep the evidence and recovery tools through the CLI removal. These
// entries are checked again and erased only by Finish.
func (f file) eraseBeforeCLI() bool {
	return f.Class != history && f.Class != reviews && f.Class != executable
}

// Classify only the next entry in an already checked directory. An empty
// class rejects unknown state. Never descend from a common service parent
// into an application's data directory, even if it looks empty.
func (e Evidence) classify(root, relative string, dir bool) string {
	parts := strings.Split(relative, "/")
	base := path.Base(relative)
	if relative == "" || relative != path.Clean(relative) || strings.HasPrefix(relative, "/") ||
		slices.Contains(parts, "..") || strings.Contains(relative, "\\") {
		return ""
	}
	if root == maintenanceDir {
		if !dir && slices.Contains([]string{"agent.json", "portainer.json", "traefik.json", "one-time", "scheduler"}, relative) {
			return scheduler
		}
		return ""
	}
	if root == settings {
		switch {
		case len(parts) == 1 && !dir && slices.Contains([]string{"bootstrap.yml", "agent-secret", "cloudflare-token", "status-url"}, base):
			return private
		case parts[0] == "core" && e.SetupID != "":
			if dir && (len(parts) == 1 || len(parts) == 2 && (base == "certs" || base == "dynamic")) ||
				!dir && len(parts) == 2 && slices.Contains([]string{"docker-compose.yml", "traefik.yml", ".env", "admin-password", "stacksmith.svg"}, base) {
				return project
			}
		case parts[0] == "recovery":
			app, ext, _ := strings.Cut(base, ".")
			if dir && len(parts) == 1 || !dir && len(parts) == 2 && appName.MatchString(app) &&
				(ext == "json" || ext == "password" || base == "portainer.api-key") {
				return backup
			}
		}
		return ""
	}
	if root != state.Home {
		return ""
	}
	switch parts[0] {
	case "services":
		if dir && (len(parts) == 1 || len(parts) == 2 && appName.MatchString(base) && slices.Contains(e.Apps, base)) ||
			!dir && len(parts) == 3 && base == "secrets.env" && slices.Contains(e.Apps, parts[1]) {
			return handoff
		}
	case "baseline":
		if dir && len(parts) == 1 || !dir && len(parts) == 2 && slices.Contains([]string{"applications.json", "portainer.json", "agent.json", "traefik.json", "maintenance.json"}, base) {
			return history
		}
	case "rollout.json":
		if !dir && len(parts) == 1 {
			return history
		}
	case "cli-recovery":
		id, ext, _ := strings.Cut(base, ".")
		if dir && len(parts) == 1 || !dir && len(parts) == 2 && (base == "current" || slices.Contains(e.Plans, id) &&
			slices.Contains([]string{"json", "v2", "history", "restoring", "restored"}, ext)) {
			return reviews
		}
	case "plans":
		id, ext, _ := strings.Cut(base, ".")
		if !dir && len(parts) == 2 && slices.Contains(e.Plans, id) && (ext == "json" || ext == "used" || ext == "discarded") {
			return history
		}
	case "compose":
		if dir && (len(parts) == 1 || len(parts) == 2 && plan.ValidID.MatchString(base)) ||
			!dir && len(parts) == 3 && plan.ValidID.MatchString(parts[1]) && (base == "docker-compose.yml" || base == "traefik.yml") {
			return project
		}
	case "retired-maintenance.json":
		if !dir && len(parts) == 1 {
			return scheduler
		}
	case "recovery":
		if dir && len(parts) == 1 {
			return archive
		}
		if len(parts) < 2 || !appName.MatchString(parts[1]) {
			return ""
		}
		if dir && len(parts) == 2 {
			return archive
		}
		if len(parts) == 3 && (dir && (restoreDir.MatchString(base) || base == "attempts") || !dir &&
			(base == "latest.json" || strings.HasSuffix(base, ".json") && plan.ValidID.MatchString(strings.TrimSuffix(base, ".json")))) {
			return archive
		}
		if !dir && len(parts) == 4 && restoreDir.MatchString(parts[2]) && (base == parts[1]+".tar.gz" || base == "VERIFIED.json") {
			return archive
		}
		if id, ok := strings.CutSuffix(base, ".json"); !dir && len(parts) == 4 && parts[2] == "attempts" && ok && plan.ValidID.MatchString(id) && e.Recovery[id].Target == parts[1] {
			return archive
		}
	}
	return ""
}
