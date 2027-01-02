package maintenance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

type resultsKey struct{}

func WithResults(ctx context.Context, receive func([]Result)) context.Context {
	return context.WithValue(ctx, resultsKey{}, receive)
}

func ValidResults(results []Result) bool {
	var names []string
	var stopped, uncertain, lostUptime bool
	for _, r := range results {
		if !r.validDetails() {
			return false
		}
		switch r.Status {
		case "current", "changed":
			if stopped {
				return false
			}
			// A service that was already current can lose its uptime
			// evidence only if a later replacement could not be verified.
			if r.Status == "current" && r.Restart != "" && r.Restart != "no" {
				lostUptime = true
			}
		case "restored", "unconfirmed":
			if stopped || r.Status == "restored" && r.Component == "portainer" {
				return false
			}
			stopped = true
			uncertain = r.Status == "unconfirmed"
		case "skipped":
			stopped = true
		default:
			return false
		}
		names = append(names, r.Component)
	}
	if lostUptime && !uncertain {
		return false
	}
	return slices.Equal(names, []string{"portainer", "traefik"}) ||
		slices.Equal(names, []string{"portainer", "agent", "traefik"}) ||
		slices.Equal(names, []string{"agent", "traefik"}) || slices.Equal(names, []string{"agent"})
}

type upgradeService struct {
	Name, Reference, ContainerID, ImageID, Manifest, ConfigHash string
	Current, Target, StartedAt                                  string
	Proposed                                                    candidate
	FileHash                                                    string
	Definition                                                  *definitionChange `json:",omitempty"`
}

func (c upgradeService) label() string {
	switch c.Name {
	case "portainer":
		return "Portainer Server"
	case "agent":
		return "Portainer Agent"
	case "traefik":
		return "Traefik"
	}
	return "unknown component"
}

func (c upgradeService) current() bool {
	return c.Definition == nil && c.imageCurrent()
}

func (c upgradeService) imageCurrent() bool {
	if c.Manifest != "" {
		return c.Proposed.Manifest == c.Manifest
	}
	return c.Proposed.Manifest != "" && (c.Proposed.Manifest == c.ImageID || c.Proposed.Config == c.ImageID)
}

type Upgrade struct {
	Host, Arch, Role, Settings, RouterAddress, SecretDigest string
	EnvDigest, LogoDigest, RouterSecretDigest, AccessDigest string
	PasswordDigest                                          string
	Scheduled, Logo                                         bool
	Services                                                []upgradeService
	Server                                                  recovery.Server
	Config                                                  config
	Backup                                                  recovery.VerifiedBackup
	Impact                                                  plan.Impact
}

func backupPhase(ctx context.Context) recovery.BackupCheck {
	// The control layer installs the receipt listener only at apply.
	if ctx.Value(resultsKey{}) != nil {
		return recovery.AfterApproval
	}
	return recovery.ForReview
}

func PlanUpgrade(ctx context.Context, s discovery.Snapshot) (Upgrade, error) {
	u, err := readInstallation(ctx, s)
	if err != nil {
		return Upgrade{}, err
	}
	if err := checkJournal(s); err != nil {
		return Upgrade{}, err
	}
	if err := u.check(ctx); err != nil {
		return Upgrade{}, err
	}
	err = u.review(ctx, s, registry{manifest: inspectManifest, tags: publicTags}, backupPhase(ctx).VerifyForUpgrade)
	if err != nil {
		return Upgrade{}, err
	}
	return u, ctx.Err()
}

type verifyBackup func(context.Context, discovery.Snapshot, recovery.Server, string) (recovery.VerifiedBackup, error)

func (u *Upgrade) review(ctx context.Context, s discovery.Snapshot, r registry, verify verifyBackup) error {
	serverVersion := u.Server.Version
	for i := range u.Services {
		service := &u.Services[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.resolve(ctx, u.Arch, service, serverVersion); err != nil {
			return err
		}
		if service.Name == "portainer" {
			serverVersion = service.Target
		}
	}
	// Check every target before asking the operator to create a backup.
	for _, c := range u.Services {
		if c.Name == "portainer" && !c.current() {
			proof, err := verify(ctx, s, u.Server, c.ImageID)
			if err != nil {
				return u.backupProblem(err)
			}
			if !plan.ValidID.MatchString(proof.Digest) || !plan.ValidID.MatchString(proof.Snapshot) || !time.Now().Before(proof.Expires) {
				return u.backupProblem(errors.New("The backup evidence is missing or expired. Check the private receipts before upgrading."))
			}
			u.Backup = proof
		}
	}
	u.Impact = u.impact()
	return nil
}

// The operator can decide whether a backup is worthwhile before creating
// one. Show only resolved targets and reviewed descriptions. An incomplete
// backup check must never produce an approvable impact or a saved plan.
func (u Upgrade) backupProblem(cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	var lines []string
	for _, c := range u.Services {
		if c.current() {
			continue
		}
		if c.Definition != nil {
			lines = append(lines, c.definitionSummary())
		}
		image := "its current image"
		if !c.imageCurrent() {
			image = "a new image at " + c.Target
		}
		lines = append(lines, c.label()+" "+c.Current+" would restart with "+image+".")
	}
	return fmt.Errorf("%s Services and scheduling are unchanged. %w", strings.Join(lines, " "), cause)
}

func (c upgradeService) definitionSummary() string {
	return "In " + c.label() + " Compose settings from " + c.Definition.From + ", " + c.Definition.Summary + "."
}

func (u Upgrade) impact() plan.Impact {
	i := plan.Impact{
		Changes: []string{}, Restarts: []string{}, Downtime: "None. All managed services are current.",
		Preserves: []string{"The Stacksmith CLI, application stacks, data volumes and unrelated routers.", "Other hosts, fleet rollout decisions, Tailscale policy and maintenance schedules."},
		Recovery:  "Keep the original images and maintenance journals. Check each result before considering a new upgrade.",
	}
	if !u.Scheduled {
		i.Preserves = append(i.Preserves, "No scheduler will be installed or enabled.")
	}
	var outages, rollback, review, current []string
	var snapshot string
	var images, definitions bool
	for _, c := range u.Services {
		if c.current() {
			line := c.label() + " " + c.Current + " is current."
			if c.FileHash != "" {
				line = c.label() + " " + c.Current + " image and Compose settings are current."
			}
			i.Preserves = append(i.Preserves, line)
			review = append(review, line)
			current = append(current, line)
		} else {
			i.Restarts = append(i.Restarts, c.label())
			if c.Definition != nil {
				definitions = true
				line := c.definitionSummary()
				review = append(review, line)
				i.Changes = append(i.Changes, line, "Save the previous file privately at", c.archive())
				i.Verification = append(i.Verification, "Verify the new Compose definition, container, mounts, private settings and access rules for "+c.label()+".")
			}
			if c.imageCurrent() {
				line := "Restart " + c.label() + " " + c.Current + " with its current image."
				review = append(review, line)
				i.Changes = append(i.Changes, line)
			} else {
				images = true
				i.Changes = append(i.Changes, fmt.Sprintf("%s %s to %s. Replace image %s with platform manifest %s.", c.label(), c.Current, c.Target, c.ImageID, c.Proposed.Manifest))
				if c.Current == c.Target {
					review = append(review, c.label()+" "+c.Current+" restarts with a different image at the same version.")
				} else {
					review = append(review, "Restart "+c.label()+" "+c.Current+" with "+c.Target+".")
				}
			}
		}
		switch c.Name {
		case "portainer":
			i.Verification = append(i.Verification, "Check the Server instance and running version over trusted HTTPS.")
			if !c.current() {
				outages = append(outages, "Portainer administration pauses during restart and any database migration.")
				i.BackupRequired = true
				snapshot = "Verified Portainer snapshot " + u.Backup.Snapshot + ". Recheck before replacement. Valid until " + u.Backup.Expires.UTC().Format(time.RFC3339) + "."
				i.Recovery = "Preserve the Portainer backup, images and journal. Never downgrade a migrated database. Rehearse a compatible restore in isolation."
			}
		case "agent":
			if !c.current() {
				outages = append(outages, "Agent management pauses during replacement.")
				rollback = append(rollback, "Agent")
			}
			agentCheck := "Match the local Agent to " + u.Server.Host + " only after checking its running version. Confirm authenticated connectivity separately in Portainer."
			i.Verification = append(i.Verification, agentCheck)
			if !c.current() {
				review = append(review, "The Agent will match the Server on "+u.Server.Host+".")
			}
		case "traefik":
			if !c.current() {
				outages = append(outages, "Local routing pauses during the Traefik restart.")
				if c.Definition == nil {
					rollback = append(rollback, "Traefik")
				}
			}
			i.Verification = append(i.Verification, "Check the local Traefik HTTPS listener, private ping endpoint and Docker discovery filter.")
		}
	}
	if len(current) > 0 && len(current) == len(u.Services) {
		checks := []string{"Checked Portainer over HTTPS and compared the running images with the registry."}
		if u.Role == "agent" || u.Role == "combined" {
			checks = append(checks, "Confirm Agent access separately in Portainer.")
		}
		return i.WithResultChecks(current, checks)
	}
	if len(i.Restarts) > 0 {
		if images {
			i.Changes = append(i.Changes, "Download reviewed images and update their local tags.")
			review = append(review, "Download images and update local tags.")
		}
		i.Changes = append(i.Changes, "Keep recovery records in "+journalDir+".")
		if definitions {
			const retained = "Keep live credentials, routes, access rules and data volumes."
			const recovery = "The previous Compose files are saved privately. Inspect them and the maintenance journal before recovery. No automatic settings rollback."
			i.Preserves = append(i.Preserves, retained)
			i.Recovery += " " + recovery
			review = append(review, retained, recovery)
		}
		i.Downtime = strings.Join(outages, " ")
		i.Recovery += " Stacksmith stops after a failure."
		if len(rollback) != 0 {
			i.Recovery += " It attempts local rollback for a failed replacement of " + strings.Join(rollback, " or ") + "."
		}
		if i.BackupRequired {
			review = append([]string{"Backup verified until " + u.Backup.Expires.UTC().Format("2 Jan, 15:04:05 UTC") + "."}, review...)
		}
		review = append(review, i.Downtime)
		if i.BackupRequired {
			review = append(review, "A migrated database may need a backup restore. Never downgrade it.")
		}
		if len(rollback) != 0 {
			review = append(review, "Stacksmith stops on failure. It attempts rollback only for a failed "+strings.Join(rollback, " or ")+" replacement.")
		} else {
			review = append(review, "Stacksmith stops on failure.")
		}
	} else {
		review = append(review, "Check only. No image pulls or restarts.")
	}
	review = append(review, "No CLI, app, schedule or other host changes.")
	checks := i.Verification
	if snapshot != "" {
		// The short review already includes backup verification and expiry.
		i.Verification = append([]string{snapshot}, checks...)
	}
	return i.WithReviewChecks(review, checks)
}
