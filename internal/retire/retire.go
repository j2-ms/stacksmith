// Package retire removes the exact services a Stacksmith installation
// created. The controller supplies proof from the original host journal.
// Discovery alone, including an adoption baseline, cannot grant ownership.
package retire

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

type Evidence struct {
	Host, Machine, SetupID, Role, Server string
	Filter, Forward, Scheduler           bool
	FailedFilterID, ReusedFilterID       string // Diagnostic references only.
	Retired                              *Record
	Apps, Previous, Plans                []string
	Recovery                             map[string]plan.Request
}

// Record survives the loss of the terminal and the removal of the
// containers. Keeping the volume identities in the consumed marker and
// journal lets a later purge reject a replacement with the same name.
type Record struct {
	Host     string     `json:"host"`
	Machine  string     `json:"machine"`
	SetupID  string     `json:"setupId,omitempty"`
	Role     string     `json:"role,omitempty"`
	Volumes  []resource `json:"volumes,omitempty"`
	Settings string     `json:"settings,omitempty"`
	Observer bool       `json:"observer,omitempty"`
	Reviewed []string   `json:"reviewed,omitempty"`
}

func (r Record) proof() string { return "Retirement inventory " + plan.Digest(r) }

func (r Record) Matches(p plan.Plan) bool {
	return p.Request.Action == "uninstall" && ValidTarget(p.Request.Target) &&
		r.Host == p.Host && r.Host != "" && plan.ValidID.MatchString(r.Machine) &&
		slices.Contains(p.Impact.Verification, r.proof())
}

type resource struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Digest string `json:"digest"`
}

type unit struct {
	Name    string
	Enabled bool
	Active  bool
	Files   []file
}

// File identity stays in the local planner. The plan binds its digest
// without exposing contents or hashes of individual credentials.
type file struct {
	Path, Class, Digest string
	Device, Inode       uint64
	Changed             int64
	Directory           bool
}

type services struct {
	Docker     bool
	Containers []resource
	Network    resource
	Volumes    []resource
	Schedules  []unit
	Filter     *unit
	Forward    bool
	Settings   string
}

type Change struct {
	Target       string
	Installation cliupdate.Installation
	Record       Record
	Services     services
	Files        []file
	Coordinator  []file
	Retained     []string
	Maintenance  []file
	evidence     Evidence
}

// Paths lists only names in the erasure set. Keep file identities and
// individual hashes of credentials private to the running checks.
func (c Change) Paths() []string {
	var paths []string
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	for _, f := range c.Maintenance {
		paths = append(paths, f.Path)
	}
	addUnit := func(u unit) {
		if u.Enabled {
			paths = append(paths, bootLink(u.Name))
		}
		for _, f := range u.Files {
			paths = append(paths, f.Path)
		}
	}
	for _, u := range c.Services.Schedules {
		addUnit(u)
	}
	if u := c.Services.Filter; u != nil {
		addUnit(*u)
		paths = append(paths, "/run/stacksmith/docker.sock")
	}
	return paths
}

func ValidTarget(target string) bool {
	return target == "services" || target == "all" || target == "purge"
}

func (c Change) Impact() plan.Impact {
	i := plan.Impact{
		Changes: []string{}, Restarts: []string{},
		Preserves: []string{"Other applications, adopted resources, Docker images, separate restic repositories and independent backups"},
		Downtime:  "Management, routing and scheduled jobs listed above will stay off.",
		Recovery:  "Reinstall a compatible signed CLI if needed. Keep the private records and check the retained files and volumes with their owner before restarting anything.",
		Verification: []string{
			"Hand off external jobs, shared routes, fleet callers and observer readers before continuing.",
			"Check the reviewed units and containers, network and forwarding on this host. Check Portainer registration and DNS separately.",
			c.Record.proof(),
		},
	}
	if c.Target == "purge" {
		i.Changes = append(i.Changes, "Permanent loss. Before erasure, secure independent backups, the removal record, journal and recovery receipts off-host. Keep passwords separately.")
	}
	for _, u := range c.Services.Schedules {
		i.Changes = append(i.Changes, "Retire "+u.Name+" and its service. New scheduled runs will stop.")
		if u.Name == timer {
			if c.Target == "purge" {
				i.Changes = append(i.Changes, "Remove the updater and erase its settings at /etc/stacksmith-maintenance.json.")
			} else {
				i.Preserves = append(i.Preserves, "Scheduler settings saved privately at /var/lib/stacksmith/retired-maintenance.json")
			}
		}
	}
	if c.Services.Forward {
		i.Changes = append(i.Changes, "Turn off the managed Tailscale TCP 9001 forward to this Agent.")
	}
	for _, r := range c.Services.Containers {
		i.Changes = append(i.Changes, "Stop and remove "+r.Name)
	}
	if c.Record.Role == "agent" || c.Record.Role == "combined" {
		i.Verification = append(i.Verification, "Have the Server owner remove this Agent registration and check which hosts still use the shared secret.")
	}
	if c.Services.Network.Name != "" {
		i.Changes = append(i.Changes, "Remove the private network "+c.Services.Network.Name)
	}
	if c.Services.Filter != nil {
		i.Changes = append(i.Changes, "Retire the Traefik discovery filter service and socket.")
	}
	if c.Target == "purge" {
		for _, v := range c.Record.Volumes {
			why := "Portainer accounts, settings and database"
			if v.Name == certVolume {
				why = "Traefik certificates and private keys"
			}
			i.Changes = append(i.Changes, "Erase "+v.Name+" including "+why+".")
		}
		var last string
		reviewCount := 0
		for _, f := range c.Files {
			if f.Directory {
				continue
			}
			if f.Class == history && strings.HasPrefix(f.Path, "/var/lib/stacksmith/plans/") {
				reviewCount++
				continue
			}
			if f.Class != last {
				i.Changes = append(i.Changes, "Erase "+f.Class)
				last = f.Class
			}
			i.Changes = append(i.Changes, f.Path)
		}
		if reviewCount > 0 {
			i.Changes = append(i.Changes, fmt.Sprintf("Erase %d files under /var/lib/stacksmith/plans, including earlier reviews and their markers.", reviewCount))
		}
		i.Changes = append(i.Changes, "Erase this decision and /var/lib/stacksmith/operations.jsonl last. Local history and recovery evidence will be lost.")
		i.Preserves = append(i.Preserves, "The private removal record under /root, empty host lock, unrelated application files, external registrations, DNS, remote copies and system logs")
		if len(c.Coordinator) > 0 {
			i.Preserves = append(i.Preserves, "Hand these files to the fleet owner. Confirm a replacement coordinator and revoke unused Portainer tokens separately.")
			for _, f := range c.Coordinator {
				i.Preserves = append(i.Preserves, f.Path)
			}
		}
		i.Recovery = "No undo. An independent backup requires its own password. Save both separately before approval. Review DNS and revoke unused tokens with their providers."
	} else {
		i.Preserves = append(i.Preserves, "Private settings, credentials, certificates, staged restores, backups, previous CLIs and journals", "/etc/stacksmith", "/var/lib/stacksmith")
		for _, v := range c.Record.Volumes {
			i.Preserves = append(i.Preserves, "Docker volume "+v.Name)
		}
	}
	i.Preserves = append(i.Preserves, c.Retained...)
	if c.Target != "services" {
		i.Changes = append(i.Changes, "Remove the CLI after services. Local and SSH callers will lose this command.", cliupdate.InstalledPath)
		i.Verification = append(i.Verification, "Installed CLI SHA-256", c.Installation.Digest)
		i.Verification = append(i.Verification, "Check the installed path separately from any other copies found by the shell.")
	} else {
		i.Preserves = append(i.Preserves, "The installed Stacksmith CLI")
		if len(i.Changes) == 0 {
			i.Downtime = "None."
			return i.WithResult("No managed services need removal. The CLI and retained data stay here.")
		}
	}
	return i.WithReview(c.summary()...)
}

// Describe consequences from the same checked resources that drive removal.
// The full review retains individual paths, ownership proof and digests.
func (c Change) summary() []string {
	var removed, lost, kept, handoffTasks []string
	for _, u := range c.Services.Schedules {
		if u.Name == timer {
			removed = append(removed, "scheduled maintenance")
		} else {
			removed = append(removed, "health reports")
			handoffTasks = append(handoffTasks, "health report readers")
		}
	}
	for _, r := range c.Services.Containers {
		switch r.Name {
		case server:
			removed = append(removed, "Portainer Server")
		case agent:
			removed = append(removed, "Portainer Agent")
		case router:
			removed = append(removed, "Traefik routing")
			handoffTasks = append(handoffTasks, "shared routes")
		default:
			removed = append(removed, r.Name)
		}
	}
	if c.Services.Forward {
		removed = append(removed, "Tailscale forwarding on TCP 9001")
	}
	if c.Services.Network.Name != "" {
		removed = append(removed, "private network")
	}
	if c.Services.Filter != nil {
		removed = append(removed, "Stacksmith Docker filter and its socket")
	}
	if c.Target != "services" {
		removed = append(removed, "Stacksmith CLI")
		handoffTasks = append(handoffTasks, "SSH and fleet callers, external jobs")
	} else {
		kept = append(kept, "Stacksmith CLI")
	}
	if c.Record.Role == "agent" || c.Record.Role == "combined" {
		handoffTasks = append(handoffTasks, "Agent registration and shared access with the Portainer administrator")
	}
	if c.Target == "purge" {
		for _, v := range c.Record.Volumes {
			switch v.Name {
			case certVolume:
				lost = append(lost, "TLS certificates and private keys")
			case dataVolume:
				lost = append(lost, "Portainer accounts, settings and database")
			default:
				lost = append(lost, v.Name)
			}
		}
		labels := map[string]string{
			private: "setup settings", project: "Compose files",
			handoff: "app secrets", scheduler: "updater settings and history",
			archive: "backup receipts and staged copies", backup: "backup credentials and settings",
			reviews: "rollback records", executable: "recovery tools and saved CLIs",
			"observer": "local health report",
		}
		if slices.ContainsFunc(c.Services.Schedules, func(u unit) bool { return u.Name == timer }) {
			lost = append(lost, labels[scheduler])
		}
		var setupFiles []string
		for _, f := range c.Files {
			if f.Directory || f.Class == history {
				continue
			}
			name := labels[f.Class]
			if f.Class == private || f.Class == project {
				if !slices.Contains(setupFiles, name) {
					setupFiles = append(setupFiles, name)
				}
				continue
			}
			if name == "" {
				name = f.Class
			}
			if !slices.Contains(lost, name) {
				lost = append(lost, name)
			}
		}
		if len(setupFiles) != 0 {
			lost = append(lost, strings.Join(setupFiles, ", ")+" and credentials")
		}
		lost = append(lost, "local work history")
		if len(c.Coordinator) > 0 {
			kept = append(kept, "fleet settings and token")
			handoffTasks = append(handoffTasks, "fleet coordination")
		}
	} else {
		kept = append(kept, "settings, credentials, volumes and history")
	}
	kept = append(kept, "other apps, Docker images, independent backups", "DNS and external registrations")
	var lines []string
	for _, group := range []struct {
		title string
		items []string
	}{
		{"Stops and removes", removed}, {"Permanent loss", lost}, {"Keeps", kept}, {"Hand off first", handoffTasks},
	} {
		if len(group.items) != 0 {
			lines = append(lines, group.title+": "+strings.Join(group.items, ", ")+".")
		}
	}
	lines = append(lines, c.Retained...)
	return lines
}

// Use only after the service and data steps have all been verified. A
// failure at this point must never imply that the deleted data survived.
func (c Change) afterDataErasure(reason string) error {
	var result []string
	if len(c.Record.Reviewed) != 0 {
		result = append(result, "Removed the reviewed services.")
	}
	var erased []string
	if len(c.Record.Volumes) != 0 {
		erased = append(erased, "volumes")
	}
	if slices.ContainsFunc(c.Files, func(f file) bool { return !f.Directory && f.eraseBeforeCLI() }) {
		erased = append(erased, "private files")
	}
	if len(erased) != 0 {
		result = append(result, "Erased the reviewed "+strings.Join(erased, " and ")+".")
	}
	result = append(result, strings.TrimSuffix(reason, ".")+".", "Stopped before clearing local history")
	return progress.Failure(strings.Join(result, " "))
}

// Each step runs once and verifies its effect. An interrupted process can
// leave earlier resources retired. Do not infer that a failed command was
// rolled back or that a lost response authorizes another attempt.
type step struct {
	label string
	run   func() error
}

func execute(ctx context.Context, steps []step) error {
	var last string
	for _, s := range steps {
		if err := ctx.Err(); err != nil {
			return progress.Failure(last + "Stopped before " + s.label)
		}
		if err := s.run(); err != nil {
			message := last + "Could not confirm " + s.label + "."
			if reason, ok := errors.AsType[progress.Failure](err); ok {
				message += " " + strings.TrimSpace(reason.Error())
			}
			return progress.Failure(message + " Do not replay.")
		}
		last = fmt.Sprintf("Confirmed %s. ", s.label)
	}
	return nil
}
