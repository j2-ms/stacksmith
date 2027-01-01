package maintenance

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

// CheckRetirement deliberately excludes the legacy timer. Pausing it is
// supported, but ownership of that installation remains with its operator.
func CheckRetirement(ctx context.Context, s discovery.Snapshot) error {
	m := s.Maintenance
	data, configErr := state.Read(configPath)
	implementation, scriptErr := state.Read(scriptPath)
	if configErr != nil || scriptErr != nil || timerOwner(m, data, implementation) != coreJob ||
		m.ServiceRunning() || len(m.Pending) != 0 || !m.TimerKnown || !m.NextRunKnown {
		return errors.New("Cannot retire this scheduler. Check for a legacy installation, a running job or pending maintenance recovery.")
	}
	return verifyUnits(ctx, coreJob, &m)
}

// LockRetirement coordinates with the independent Python updater. Do not
// create a lock on hosts with no scheduler. Never treat a busy lock as an
// idle scheduler merely because systemd currently reports no job.
func LockRetirement(ctx context.Context, scheduled bool) (discovery.Snapshot, func(), error) {
	var lock *os.File
	var err error
	if scheduled {
		lock, err = lockUpgrade(true)
	} else if _, e := os.Lstat(lockPath); !errors.Is(e, os.ErrNotExist) {
		lock, err = openMaintenanceLock(false)
	}
	if err != nil {
		return discovery.Snapshot{}, nil, err
	}
	unlock := func() {
		if lock != nil {
			lock.Close()
		}
	}
	s, err := discovery.Collect(ctx)
	if err != nil || lock != nil && !held(lock) || s.Maintenance.Installed != scheduled {
		unlock()
		return discovery.Snapshot{}, nil, errBusy
	}
	if lock != nil && !scheduled {
		s.Issues = slices.DeleteFunc(s.Issues, func(id string) bool { return id == "maintenance.lock-unavailable" })
	}
	return s, unlock, nil
}
