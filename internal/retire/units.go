package retire

import (
	"errors"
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

// Refuse incomplete evidence rather than treating a missing property as
// empty. No outside unit may be stopped, restarted or activated indirectly.
func parseUnit(out, name, trigger string) (active, enabled bool, err error) {
	props := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if _, seen := props[k]; !ok || seen {
			return false, false, errUnit
		}
		props[k] = v
	}
	for _, key := range strings.Split(serviceProps, ",") {
		if _, ok := props[key]; !ok {
			return false, false, errUnit
		}
	}
	if props["Id"] != name || props["Names"] != name || props["LoadState"] != "loaded" ||
		props["FragmentPath"] != unitDir+name || props["NeedDaemonReload"] != "no" ||
		!slices.Contains([]string{"active", "inactive"}, props["ActiveState"]) {
		return false, false, errUnit
	}
	for _, key := range []string{"DropInPaths", "Job", "RequiredBy", "RequisiteOf", "BoundBy", "ConsistsOf", "PropagatesStopTo", "UpheldBy"} {
		if props[key] != "" {
			return false, false, errUnit
		}
	}
	active = props["ActiveState"] == "active"
	if name == trigger {
		enabled = props["UnitFileState"] == "enabled"
		if !enabled && props["UnitFileState"] != "disabled" || enabled && props["WantedBy"] != target(trigger) ||
			!enabled && props["WantedBy"] != "" || props["TriggeredBy"] != "" || props["Triggers"] != partner(trigger) {
			return false, false, errUnit
		}
	} else if name != partner(trigger) || props["UnitFileState"] != "static" || props["WantedBy"] != "" ||
		props["TriggeredBy"] != trigger || props["Triggers"] != "" || active && trigger != socket {
		return false, false, errUnit
	}
	return active, enabled, nil
}
