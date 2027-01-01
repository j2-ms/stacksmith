package base

import "context"

// CheckFilterInstallation checks protected units and effective systemd
// metadata without pinging the socket or starting its service.
func CheckFilterInstallation(ctx context.Context) (bool, error) {
	return filterExists(ctx)
}
