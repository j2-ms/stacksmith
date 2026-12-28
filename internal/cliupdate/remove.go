package cliupdate

import "github.com/j2-ms/stacksmith/internal/plan"

// Bind approval to this installation, even if a later reinstall has
// identical bytes. Neither the executable nor its backups are edited.
type Removal struct {
	Digest        string
	Device, Inode uint64
	Changed       int64
}

func (r Removal) Impact() plan.Impact {
	return plan.Impact{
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
}
