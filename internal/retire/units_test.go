package retire

import (
	"strings"
	"testing"
)

func syntheticUnit(name, trigger string) string {
	values := map[string]string{"Id": name, "Names": name, "LoadState": "loaded", "FragmentPath": unitDir + name, "NeedDaemonReload": "no"}
	if name == trigger {
		values["ActiveState"], values["UnitFileState"], values["WantedBy"], values["Triggers"] = "active", "enabled", target(trigger), partner(trigger)
	} else {
		values["ActiveState"], values["UnitFileState"], values["TriggeredBy"] = "inactive", "static", trigger
	}
	var out strings.Builder
	for _, field := range strings.Split(serviceProps, ",") {
		out.WriteString(field + "=" + values[field] + "\n")
	}
	return out.String()
}

func TestUnitRefusalIdentifiesTheCheckWithoutItsValue(t *testing.T) {
	original := syntheticUnit(observerTimer, observerTimer)
	data := strings.Replace(original, "DropInPaths=", "DropInPaths=/private/settings.conf", 1)
	_, _, err := parseUnit(data, observerTimer, observerTimer)
	if err == nil || !strings.Contains(err.Error(), "DropInPaths for "+observerTimer) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestEffectiveUnitAndReverseDependencies(t *testing.T) {
	for _, trigger := range []string{timer, observerTimer, socket} {
		for _, name := range []string{trigger, partner(trigger)} {
			data := syntheticUnit(name, trigger)
			active, enabled, err := parseUnit(data, name, trigger)
			if err != nil || active != (name == trigger) || enabled != (name == trigger) {
				t.Fatal(trigger, name, active, enabled, err)
			}
			for _, changed := range []string{
				strings.Replace(data, "Job=\n", "", 1),
				strings.Replace(data, "Job=\n", "Job=41\n", 1),
				strings.Replace(data, "NeedDaemonReload=no", "NeedDaemonReload=yes", 1),
				strings.Replace(data, "DropInPaths=", "DropInPaths=/etc/local.conf", 1),
				strings.Replace(data, "Names=", "Names=external.service ", 1),
				strings.Replace(data, "RequiredBy=", "RequiredBy=other.service", 1),
				strings.Replace(data, "BoundBy=", "BoundBy=other.service", 1),
				strings.Replace(data, "WantedBy=", "WantedBy=other.target ", 1),
				strings.Replace(data, "TriggeredBy=", "TriggeredBy=other.timer ", 1),
				strings.Replace(data, "PropagatesStopTo=", "PropagatesStopTo=other.service ", 1),
				data + "ActiveState=inactive\n",
			} {
				if _, _, err := parseUnit(changed, name, trigger); err == nil {
					t.Fatal("accepted ambiguous unit", changed)
				}
			}
			if name != trigger {
				_, _, err := parseUnit(strings.Replace(data, "ActiveState=inactive", "ActiveState=active", 1), name, trigger)
				if (err == nil) != (trigger == socket) {
					t.Fatal("would interrupt an active scheduled run", name, err)
				}
			}
		}
	}
}
