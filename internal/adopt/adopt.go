// Package adopt records independent baselines, never ownership of an application.
// A baseline grants no permission to replace what it observes.
package adopt

import (
	"encoding/json"
	"errors"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"os"
	"reflect"
	"slices"
	"strings"
)

const dir = state.Home + "/baseline"

var components = []string{"portainer", "agent", "traefik", "maintenance", "applications"}

var ErrNoComponent = errors.New("No matching components found. Check this host's inventory before recording a baseline.")

type Baseline struct {
	Host        string                 `json:"host"`
	Component   string                 `json:"component"`
	Containers  []discovery.Container  `json:"containers,omitempty"`
	Maintenance *discovery.Maintenance `json:"maintenance,omitempty"`
}
type Change struct {
	Impact plan.Impact
	Items  []Baseline
}

func selectComponent(s discovery.Snapshot, k string) Baseline {
	b := Baseline{Host: s.Host, Component: k}
	if k == "maintenance" {
		if s.Maintenance.Installed {
			m := s.Maintenance
			// Keep v1 baselines comparable across upgrades. The additional
			// systemd and journal observations are operational detail.
			m.Pending = nil
			m.History = nil
			m.TimerFileState, m.TimerState = "", ""
			m.NextRun, m.NextRunKnown = "", false
			m.ServiceState = ""
			m.ServiceResult = ""
			b.Maintenance = &m
		}
		return b
	}
	for _, c := range s.Containers {
		if c.Kind == k || k == "applications" && c.Kind == "other" {
			c.Health = ""
			c.State = ""
			b.Containers = append(b.Containers, c)
		}
	}
	return b
}
func read(k string) (Baseline, error) {
	var b Baseline
	data, err := state.Read(dir + "/" + k + ".json")
	if err != nil {
		return b, err
	}
	err = json.Unmarshal(data, &b)
	if err != nil || b.Component != k {
		return b, errors.New("Cannot verify the saved " + k + " baseline. Preserve it for review.")
	}
	return b, nil
}
func ValidComponent(target string) bool {
	return target == "" || target == "all" || slices.Contains(components, target)
}

func maintenanceProblem(s discovery.Snapshot) error {
	for _, id := range s.Issues {
		if strings.HasPrefix(id, "maintenance.") {
			return errors.New("Maintenance checks are incomplete. Check the timer and private files before recording it.")
		}
	}
	m := s.Maintenance
	if m.Installed && (!m.ConfigKnown || !m.TimerKnown || m.ScriptSHA256 == "") {
		return errors.New("Cannot identify the installed updater. Check its settings, timer and script with the owner.")
	}
	return nil
}

// Candidates lists components visible to this account. The planner repeats
// these checks with administrator access and compares any private baselines.
func Candidates(s discovery.Snapshot) (names []string, maintenanceUnchecked bool) {
	maintenanceUnchecked = maintenanceProblem(s) != nil
	if !s.Docker {
		return nil, maintenanceUnchecked
	}
	for _, k := range components {
		if k == "maintenance" && maintenanceUnchecked {
			continue
		}
		b := selectComponent(s, k)
		if len(b.Containers) > 0 || b.Maintenance != nil {
			names = append(names, k)
		}
	}
	return names, maintenanceUnchecked
}

func Prepare(s discovery.Snapshot, target string) (Change, error) { return prepare(s, target, read) }

func componentNames(names []string) string {
	if len(names) < 3 {
		return strings.Join(names, " and ")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

func prepare(s discovery.Snapshot, target string, lookup func(string) (Baseline, error)) (Change, error) {
	c := Change{Impact: plan.Impact{Changes: []string{}, Preserves: []string{"Credentials, listeners, workloads, volumes and maintenance schedules"}, Restarts: []string{}, Downtime: "None", Recovery: "Only new local baselines are written. Original owners retain control.", Verification: []string{"Compare each recorded component with local inventory"}}}
	if !s.Docker {
		return c, errors.New("Cannot check all containers. Verify Docker access on this host.")
	}
	if !ValidComponent(target) {
		return c, errors.New("Choose portainer, agent, traefik, maintenance, applications or all.")
	}
	var added, matched []string
	for _, k := range components {
		if target != "" && target != "all" && target != k {
			continue
		}
		b := selectComponent(s, k)
		if k == "maintenance" {
			if err := maintenanceProblem(s); err != nil {
				return c, err
			}
		}
		prev, err := lookup(k)
		if err == nil {
			if !reflect.DeepEqual(prev, b) {
				return c, errors.New("The saved " + k + " baseline differs from this host. Review the changes with its owner. Nothing was overwritten.")
			}
			c.Impact.Preserves = append(c.Impact.Preserves, k+" baseline")
			matched = append(matched, k)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return c, err
		}
		if len(b.Containers) == 0 && b.Maintenance == nil {
			continue
		}
		added = append(added, k)
		c.Items = append(c.Items, b)
		c.Impact.Changes = append(c.Impact.Changes, "Record "+k+" baseline")
	}
	if len(added) == 0 && len(matched) == 0 {
		return c, ErrNoComponent
	}
	// Group the decision separately from the comparisons. Keep one entry
	// per component in the saved impact and the full review.
	var review []string
	if len(added) > 0 {
		if target == "" || target == "all" {
			review = append(review, "Record "+componentNames(added)+" for comparison.")
		} else {
			review = append(review, "Save the current setup for comparison.")
		}
	}
	if len(matched) == 1 {
		review = append(review, "Existing "+matched[0]+" baseline matches.")
	} else if len(matched) > 1 {
		review = append(review, "Saved baselines match for "+componentNames(matched)+".")
	}
	if len(added) == 0 {
		c.Impact = c.Impact.WithResult(review...)
		return c, nil
	}
	review = append(review, "Services, data, credentials and schedules stay in place. Existing owners keep control.")
	c.Impact = c.Impact.WithReview(review...)
	return c, nil
}
func Apply(c Change) error {
	if err := state.PrivateDir(dir); err != nil {
		return err
	}
	for _, b := range c.Items {
		if !slices.Contains(components, b.Component) {
			return os.ErrInvalid
		}
		if err := state.WriteJSON(dir+"/"+b.Component+".json", b); err != nil {
			return err
		}
		old, err := read(b.Component)
		if err != nil || !reflect.DeepEqual(old, b) {
			return progress.Failure("Cannot verify the new " + b.Component + " baseline")
		}
	}
	return nil
}
func Drift(s discovery.Snapshot) []discovery.Finding {
	out := []discovery.Finding{}
	if s.OS != "linux" {
		return out
	}
	for _, k := range components {
		b, e := read(k)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		f := discovery.Finding{ID: "adoption.baseline", Resource: k, Status: "passed", Severity: "info", Message: "Baseline matches this host."}
		if e != nil || !s.Docker || k == "maintenance" && !s.Maintenance.ConfigKnown {
			f.Severity = "medium"
			f.Status = "unverified"
			f.Message = "Baseline or current observation unavailable."
		} else if !reflect.DeepEqual(b, selectComponent(s, k)) {
			f.Severity = "medium"
			f.Status = "recommendation"
			f.Message = "The deployment differs from adoption. Review changes with the recorded owner."
		}
		out = append(out, f)
	}
	return out
}
