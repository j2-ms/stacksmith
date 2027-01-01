package base

import (
	"context"
	"slices"

	"github.com/j2-ms/stacksmith/internal/plan"
)

// FilterPlan reads intent only. Removal also needs a completed operation
// and an independent check of the current units and their consumers.
func FilterPlan(p plan.Plan) (install, reuse bool) {
	switch p.Request.Action {
	case "init":
		if !slices.Contains([]string{"server", "combined", "filter"}, p.Request.Target) {
			return false, false
		}
	case "join":
		if !ValidServer(p.Request.Target) {
			return false, false
		}
	default:
		return false, false
	}
	// v0.1.0 through v0.5.0 wrote the earlier wording. v0.6.0
	// used the current wording while still writing schema 1.
	install = slices.Contains(p.Impact.Changes, installFilterChange) ||
		p.SchemaVersion == 1 && slices.Contains(p.Impact.Changes, "Install systemd socket and Docker discovery filter")
	reuse = slices.Contains(p.Impact.Preserves, preserveFilterUnits) ||
		slices.Contains(p.Impact.Preserves, "Existing Stacksmith filter units")
	return install && !reuse, reuse && !install
}

// CheckFilterInstallation checks protected units and effective systemd
// metadata without pinging the socket or starting its service.
func CheckFilterInstallation(ctx context.Context) (bool, error) {
	return filterExists(ctx)
}
