package maintenance

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

type installation string

const (
	absent    installation = ""
	coreJob   installation = "Core"
	legacyJob installation = "legacy"
)

// Check both the bytes on disk and the effective units. Exact property
// matching matters here: a similar fragment path or missing DropInPaths
// cannot establish ownership. --all includes empty properties.
func verifyUnits(ctx context.Context, owner installation, pause *discovery.Maintenance) error {
	expected := units()
	if owner == legacyJob {
		expected["service"] = lf(service)
	}
	for _, suffix := range []string{"service", "timer"} {
		path := unitPath + suffix
		if owner == absent {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return errors.New("maintenance unit already exists")
			}
		} else {
			body := expected[suffix]
			got, err := readProtected(path, int64(len(body)))
			if err != nil || !bytes.Equal(got, body) || owner == coreJob && state.CheckPath(path, true) != nil {
				return errors.New("maintenance unit does not match the protected " + string(owner) + " installation. Preserve it and check ownership")
			}
		}
		want := unitProperties(path, owner, pause)
		fields := strings.Join(slices.Sorted(maps.Keys(want)), ",")
		out, err := command(ctx, nil, "systemctl", "show", "--no-pager", "--all", "--property="+fields, filepath.Base(path))
		if err != nil || !matchProperties(out, want) {
			return errors.New("cannot verify the expected maintenance units. Check systemd for changes, overrides, aliases or other dependencies")
		}
	}
	if pause != nil && !bootLinkMatches(pause.Enabled) {
		return errors.New("maintenance timer boot link is missing, unexpected or unsafe. Review the timer installation")
	}
	return nil
}

func unitProperties(path string, owner installation, pause *discovery.Maintenance) map[string]string {
	if owner == absent {
		return map[string]string{"LoadState": "not-found", "DropInPaths": ""}
	}
	name := filepath.Base(path)
	want := map[string]string{
		"Id": name, "Names": name, "LoadState": "loaded", "FragmentPath": path,
		"DropInPaths": "", "NeedDaemonReload": "no",
	}
	if pause == nil {
		return want
	}
	if name == discovery.ServiceName {
		want["ActiveState"], want["UnitFileState"] = pause.ServiceState, "static"
		return want
	}
	want["ActiveState"], want["UnitFileState"] = pause.TimerState, pause.TimerFileState
	want["Unit"] = discovery.ServiceName
	// Even an unchanged timer can have reverse dependencies added elsewhere
	// that propagate a stop to a workload or pull the timer back in.
	for _, key := range []string{"Job", "RequiredBy", "RequisiteOf", "BoundBy", "ConsistsOf", "PropagatesStopTo", "UpheldBy", "TriggeredBy", "WantedBy"} {
		want[key] = ""
	}
	if pause.Enabled {
		want["WantedBy"] = "timers.target"
	}
	return want
}

func matchProperties(output string, want map[string]string) bool {
	got := map[string]string{}
	for line := range strings.SplitSeq(output, "\n") {
		key, val, ok := strings.Cut(line, "=")
		if _, duplicate := got[key]; !ok || duplicate {
			return false
		}
		got[key] = val
	}
	return maps.Equal(got, want)
}

// Confirm persistence independently of the manager's cached UnitFileState.
func bootLinkMatches(enabled bool) bool {
	const suffix = "/systemd/system/timers.target.wants/" + discovery.TimerName
	if _, err := os.Lstat("/run" + suffix); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	const link = "/etc" + suffix
	info, err := os.Lstat(link)
	if !enabled {
		return errors.Is(err, os.ErrNotExist)
	}
	if err != nil || !rootOwned(info) || state.CheckPath(filepath.Dir(link), false) != nil {
		return false
	}
	target, err := os.Readlink(link)
	return err == nil && (target == unitPath+"timer" || target == "../"+discovery.TimerName)
}
