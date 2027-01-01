package retire

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	unitDir       = "/etc/systemd/system/"
	timer         = "stacksmith-maintenance.timer"
	observerTimer = "stacksmith-observer.timer"
	socket        = "stacksmith-filter.socket"
	serviceProps  = "Id,Names,LoadState,FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState,ActiveState,Job,RequiredBy,RequisiteOf,BoundBy,ConsistsOf,PropagatesStopTo,UpheldBy,WantedBy,TriggeredBy,Triggers"
)

var errUnit = errors.New("Cannot confirm the installed units and their consumers. Check systemd for overrides, aliases, activation links, running jobs or shared dependencies.")

// FilterError points to a relevant local review, never a removal approval.
// Do not include systemd output, private paths or the ID in the error text.
type FilterError struct {
	ReviewID string
	message  string
}

func (e *FilterError) Error() string { return e.message }

func (e Evidence) checkFilter(intact bool) error {
	switch {
	case !intact:
		return &FilterError{e.FailedFilterID, "Cannot verify the Docker socket filter. Check stacksmith-filter.socket and stacksmith-filter.service for missing files, changes or overrides."}
	case e.Filter:
		return nil
	case e.FailedFilterID != "":
		return &FilterError{e.FailedFilterID, "Setup proposed installing the Docker socket filter but failed. The record cannot confirm who installed the current filter. Check the remaining services with their owner."}
	case e.ReusedFilterID != "":
		return &FilterError{e.ReusedFilterID, "Setup reused an existing Docker socket filter. Stacksmith found no completed installation for it. Arrange a handoff with its owner."}
	default:
		return &FilterError{message: "No completed setup record confirms that Stacksmith installed the Docker socket filter. Check the original setup history and who uses the filter."}
	}
}

func partner(name string) string {
	stem, _, _ := strings.Cut(name, ".")
	return stem + ".service"
}

func target(name string) string {
	if name == socket {
		return "sockets.target"
	}
	return "timers.target"
}

func bootLink(name string) string { return unitDir + target(name) + ".wants/" + name }

// A vendor or runtime copy hidden by the reviewed unit can take its
// place after daemon-reload. Check before retirement and again afterward.
// The caller checks the reviewed file itself in unitDir.
func checkOtherUnitFiles(name string, absent func(string) bool) error {
	for _, dir := range []string{unitDir, "/run/systemd/system/", "/usr/local/lib/systemd/system/", "/usr/lib/systemd/system/", "/lib/systemd/system/"} {
		if dir != unitDir && !absent(dir+name) || !absent(dir+name+".d") {
			return fmt.Errorf("Check for another copy or a drop-in for %s in %s. %w", name, dir, errUnit)
		}
	}
	return nil
}

// Refuse incomplete evidence rather than treating a missing property as
// empty. No outside unit may be stopped, restarted or activated indirectly.
func (u unit) properties(out, name string) (active, enabled bool, err error) {
	trigger := u.Name
	// Only return fixed property names and known units. A unit or drop-in
	// may contain private paths and commands that must not appear in logs.
	refuse := func(field string) (bool, bool, error) {
		return false, false, fmt.Errorf("Check %s for %s. %w", field, name, errUnit)
	}
	props := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if _, seen := props[k]; !ok || seen {
			return refuse("systemctl output")
		}
		props[k] = v
	}
	for _, key := range strings.Split(serviceProps, ",") {
		if _, ok := props[key]; !ok {
			return refuse(key)
		}
	}
	if props["Id"] != name || props["Names"] != name || props["LoadState"] != "loaded" ||
		props["FragmentPath"] != unitDir+name || props["NeedDaemonReload"] != "no" ||
		!slices.Contains([]string{"active", "inactive"}, props["ActiveState"]) {
		return refuse("unit identity and state")
	}
	for _, key := range []string{"DropInPaths", "Job", "RequiredBy", "RequisiteOf", "BoundBy", "ConsistsOf", "PropagatesStopTo", "UpheldBy"} {
		if props[key] != "" {
			return refuse(key)
		}
	}
	active = props["ActiveState"] == "active"
	if name == trigger {
		enabled = props["UnitFileState"] == "enabled"
		if !enabled && props["UnitFileState"] != "disabled" || enabled && props["WantedBy"] != target(trigger) ||
			!enabled && props["WantedBy"] != "" || props["TriggeredBy"] != "" || props["Triggers"] != partner(trigger) {
			return refuse("activation and dependencies")
		}
	} else {
		if name != partner(trigger) || props["UnitFileState"] != "static" || props["WantedBy"] != "" ||
			props["Triggers"] != "" || active && trigger != socket {
			return refuse("service state and triggers")
		}
		// The trigger was checked first, including its exact Triggers edge
		// and boot link. systemd can unload a disabled, inactive trigger
		// between queries. Only then may an idle service have an empty
		// reverse edge. A missing field or another trigger always blocks.
		if by := props["TriggeredBy"]; by != trigger && (by != "" || u.Active || u.Enabled || active) {
			return refuse("TriggeredBy")
		}
	}
	return active, enabled, nil
}
