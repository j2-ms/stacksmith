package cliupdate

import (
	"context"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// RemovalChecks keeps positive evidence separate from checks that could
// not establish absence. Either prevents preview and apply.
type RemovalChecks struct {
	Blockers    []string `json:"blockers"`
	Unavailable []string `json:"unavailable"`

	// Some dependencies, such as the socket filter, can be retired
	// together with managed services. A shared blocker also prevents
	// that preview. For human navigation only. Never authorizes removal.
	ServicesBlocked bool `json:"-"`
}

func (c RemovalChecks) Clear() bool { return len(c.Blockers)+len(c.Unavailable) == 0 }

func (c RemovalChecks) Err() error {
	if c.Clear() {
		return nil
	}
	return progress.Failure(strings.Join(slices.Concat(c.Blockers, c.Unavailable), ". "))
}

func PlanRemoval(ctx context.Context) (Removal, error) {
	r, checks := CheckRemoval(ctx)
	if err := ctx.Err(); err != nil {
		return Removal{}, err
	}
	return r, checks.Err()
}

// Removal binds approval to this installation. Keep its saved fields flat.
type Removal Installation

func (r Removal) Impact() plan.Impact {
	i := plan.Impact{
		Changes:   []string{"Remove only this CLI path", binary, "Installed SHA-256", r.Digest},
		Preserves: []string{"Workloads, timers, configuration, credentials, volumes, backups, plans, journals and other files"},
		Restarts:  []string{},
		Downtime:  "No services stopped. Local and SSH calls to this path will stop working.",
		Recovery:  "Reinstall a compatible signed CLI against the retained private state. No service teardown or data deletion.",
		Verification: []string{
			"Checked the installed executable, outstanding work, filter and observer dependencies",
			"Before approval confirm fleet callers, external jobs and custom services have been handed off",
			"Check that the path is absent and review any other copies on PATH",
		},
	}
	return i.WithReview(
		"Remove only this CLI path", binary,
		"Hand off SSH and fleet callers, external jobs and custom services first.",
		"Services keep running. Settings, credentials, volumes and history stay here.",
		"Reinstall a compatible signed CLI to use the saved work again.",
	)
}
