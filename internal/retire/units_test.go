package retire

import (
	"errors"
	"strings"
	"testing"
)

func TestOtherUnitFilesBlockRetirement(t *testing.T) {
	for _, name := range []string{observerTimer, partner(observerTimer)} {
		reviewed := unitDir + name
		var other string
		absent := func(path string) bool { return path != reviewed && path != other }
		if err := checkOtherUnitFiles(name, absent); err != nil {
			t.Fatal("only the reviewed unit is present", err)
		}
		for _, dir := range []string{unitDir, "/run/systemd/system/", "/usr/local/lib/systemd/system/", "/usr/lib/systemd/system/", "/lib/systemd/system/"} {
			for _, path := range []string{dir + name, dir + name + ".d"} {
				if path == reviewed {
					continue
				}
				other = path
				err := checkOtherUnitFiles(name, absent)
				if !errors.Is(err, errUnit) || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), dir) {
					t.Fatalf("expected a refusal identifying %s and %s for %s, got %v", name, dir, path, err)
				}
			}
		}
	}
}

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
	_, _, err := (unit{Name: observerTimer}).properties(data, observerTimer)
	if err == nil || !strings.Contains(err.Error(), "DropInPaths for "+observerTimer) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestEffectiveUnitAndReverseDependencies(t *testing.T) {
	for _, trigger := range []string{timer, observerTimer, socket} {
		u := unit{Name: trigger, Enabled: true, Active: true}
		for _, name := range []string{trigger, partner(trigger)} {
			data := syntheticUnit(name, trigger)
			active, enabled, err := u.properties(data, name)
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
				if _, _, err := u.properties(changed, name); err == nil {
					t.Fatal("accepted ambiguous unit", changed)
				}
			}
			if name != trigger {
				_, _, err := u.properties(strings.Replace(data, "ActiveState=inactive", "ActiveState=active", 1), name)
				if (err == nil) != (trigger == socket) {
					t.Fatal("would interrupt an active scheduled run", name, err)
				}
			}
		}
	}
}

func TestDormantTriggerCanBeUnloadedBetweenQueries(t *testing.T) {
	for _, trigger := range []string{timer, observerTimer, socket} {
		u := unit{Name: trigger}
		data := strings.NewReplacer("ActiveState=active", "ActiveState=inactive", "UnitFileState=enabled", "UnitFileState=disabled", "WantedBy="+target(trigger), "WantedBy=").Replace(syntheticUnit(trigger, trigger))
		var err error
		u.Active, u.Enabled, err = u.properties(data, trigger)
		if err != nil || u.Active || u.Enabled {
			t.Fatal(trigger, err)
		}
		name := partner(trigger)
		if _, _, err := u.properties(strings.Replace(data, "Triggers="+name, "Triggers=", 1), trigger); err == nil {
			t.Fatal("must confirm the trigger's service first", trigger)
		}
		service := strings.Replace(syntheticUnit(name, trigger), "TriggeredBy="+trigger, "TriggeredBy=", 1)
		if _, _, err := u.properties(service, name); err != nil {
			t.Fatal("inactive service and verified dormant trigger", trigger, err)
		}
		for _, changed := range []string{
			strings.Replace(service, "TriggeredBy=\n", "", 1),
			strings.Replace(service, "TriggeredBy=", "TriggeredBy=other.timer", 1),
			strings.Replace(service, "ActiveState=inactive", "ActiveState=active", 1),
		} {
			if _, _, err := u.properties(changed, name); err == nil {
				t.Fatal("accepted unexpected activation evidence", trigger)
			}
		}
		for _, live := range []unit{{Name: trigger, Enabled: true}, {Name: trigger, Active: true}} {
			if _, _, err := live.properties(service, name); err == nil {
				t.Fatal("accepted missing reverse edge for an active or enabled unit", live)
			}
		}
	}
}
