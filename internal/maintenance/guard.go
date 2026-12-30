package maintenance

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

const (
	lockPath    = journalDir + "/lock"
	oneTime     = journalDir + "/one-time"
	ownerRecord = "Stacksmith one-time service upgrades v1\n"
)

var errBusy = errors.New("The maintenance lock is busy or unsafe. Check the running updater and recovery files on this host.")

// An upgrade before scheduler installation must not strand the operator.
// Only accept the exact private directory we created for one-time local
// work. Legacy, retired, interrupted or additional files still need review.
func oneTimeHistory(history []string) string {
	if state.CheckPrivateDir(journalDir) != nil {
		return ""
	}
	data, err := state.Read(oneTime)
	if err != nil || string(data) != ownerRecord {
		return ""
	}
	files, err := os.ReadDir(journalDir)
	if err != nil {
		return ""
	}
	expected := []string{"one-time", "lock"}
	for _, component := range history {
		expected = append(expected, component+".json")
	}
	if len(files) != len(expected) {
		return ""
	}
	var records []string
	for _, entry := range files {
		if !slices.Contains(expected, entry.Name()) {
			return ""
		}
		record, err := state.Read(journalDir + "/" + entry.Name())
		if err != nil || entry.Name() == "lock" && len(record) != 0 {
			return ""
		}
		records = append(records, entry.Name(), sum(record))
	}
	return plan.Digest(records)
}

func checkJournal(s discovery.Snapshot) error {
	err := state.CheckPrivateDir(journalDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !s.Maintenance.Installed && oneTimeHistory(s.Maintenance.History) == "" {
		return errors.New("Review the retained maintenance state and ownership with its operator before upgrading.")
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
		f, err := openMaintenanceLock(false)
		if err != nil {
			return err
		}
		f.Close()
	}
	return nil
}

// The caller already holds the Stacksmith host lock. Share the original
// updater's nonblocking lock across pulls, backup readback and all services.
func lockUpgrade(installed bool) (*os.File, error) {
	if err := state.NewPrivateDir(journalDir); err == nil {
		if !installed {
			if err := state.WriteNew(oneTime, []byte(ownerRecord)); err != nil {
				return nil, errBusy
			}
		}
	} else if !errors.Is(err, os.ErrExist) || state.CheckPrivateDir(journalDir) != nil {
		return nil, errBusy
	} else if !installed {
		// An existing directory must already be ours, including its lock.
		data, err := state.Read(oneTime)
		if err != nil || string(data) != ownerRecord {
			return nil, errBusy
		}
		return openMaintenanceLock(false)
	}
	return openMaintenanceLock(true)
}

func held(lock *os.File) bool {
	fi, err := os.Lstat(lockPath)
	ours, e := lock.Stat()
	return err == nil && e == nil && fi.Mode() == 0600 && rootOwned(fi) && os.SameFile(ours, fi)
}

func lockedSnapshot(ctx context.Context, lock *os.File) (discovery.Snapshot, error) {
	s, err := discovery.Collect(ctx)
	if err != nil {
		return s, err
	}
	if !held(lock) {
		return s, errBusy
	}
	if !s.Maintenance.Installed {
		// Discovery probes a retained lock only when no scheduler exists.
		// Its own attempt must conflict with our verified exclusive lock.
		s.Issues = slices.DeleteFunc(s.Issues, func(issue string) bool { return issue == "maintenance.lock-unavailable" })
		if oneTimeHistory(s.Maintenance.History) == "" {
			return s, errBusy
		}
	}
	return s, nil
}
