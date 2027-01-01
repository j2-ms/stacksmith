package retire

import (
	"slices"
	"testing"
)

// Inspect the labels only. No Linux host probe or action is executed.
func TestRemovalSequence(t *testing.T) {
	c := Change{Target: "purge", Services: services{
		Schedules: []unit{{Name: timer}, {Name: observerTimer}},
		Forward:   true, Containers: []resource{{Name: router}, {Name: agent}},
		Network: resource{Name: agentNet}, Filter: &unit{Name: socket}, Volumes: []resource{{Name: certVolume}},
	}}
	want := []string{"retirement of " + timer, "retirement of " + observerTimer, "removal of the private TCP 9001 forward",
		"removal of " + router, "removal of " + agent, "removal of " + agentNet,
		"removal of the Stacksmith Docker filter and its socket", "service retirement and retained volumes",
		"erasure of " + certVolume, "erasure of the reviewed private files", "absence of the reviewed services and volumes"}
	for _, target := range []string{"purge", "all", "services"} {
		c.Target = target
		var names []string
		for _, step := range c.steps(t.Context()) {
			names = append(names, step.label)
		}
		expected := want
		if target != "purge" {
			expected = expected[:8]
		}
		if !slices.Equal(names, expected) {
			t.Fatal(target, names)
		}
	}
}
