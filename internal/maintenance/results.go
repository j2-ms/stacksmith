package maintenance

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/progress"
)

// Result contains only public, validated evidence. No diagnostics, container
// inspect output or private settings enter a receipt. Absent details identify
// an earlier v1 receipt, not proof that nothing restarted.
type Result struct {
	Component         string `json:"component"`
	Status            string `json:"status"`
	PreviousVersion   string `json:"previousVersion,omitempty"`
	Version           string `json:"version,omitempty"`
	Restart           string `json:"restart,omitempty"`
	ImageChanged      bool   `json:"imageChanged,omitempty"`
	DefinitionChanged bool   `json:"definitionChanged,omitempty"`
}

func (c upgradeService) restartSinceCheck(after Upgrade, index int) string {
	if index >= len(after.Services) || c.StartedAt == "" {
		return "unknown"
	}
	got := after.Services[index]
	if got.Name != c.Name || got.StartedAt == "" || got.ImageID != c.ImageID {
		return "unknown"
	}
	if got.ContainerID != c.ContainerID || got.StartedAt != c.StartedAt {
		return "yes"
	}
	return "no"
}

func (c upgradeService) result(outcome string) Result {
	r := Result{Component: c.Name, Status: outcome, PreviousVersion: c.Current}
	switch outcome {
	case "current":
		r.Restart, r.Version = "unknown", c.Current
		if c.StartedAt != "" {
			r.Restart = "no"
		}
	case "changed":
		r.Restart, r.Version = "yes", c.Target
		r.ImageChanged, r.DefinitionChanged = !c.imageCurrent(), c.Definition != nil
	case "restored":
		// The old container can still be running after a failed stop.
		r.Restart, r.Version = "unknown", c.Current
	default:
		r.Restart = "unknown"
	}
	return r
}

func (r Result) validDetails() bool {
	if r.Version != "" && !numericVersion.MatchString(r.Version) || r.PreviousVersion != "" && !numericVersion.MatchString(r.PreviousVersion) {
		return false
	}
	if r.Restart == "" {
		return r.Version == "" && r.PreviousVersion == "" && !r.ImageChanged && !r.DefinitionChanged
	}
	if r.Status == "changed" {
		return r.Restart == "yes" && (r.ImageChanged || r.DefinitionChanged) &&
			(!r.DefinitionChanged || r.Component != "agent") && (r.ImageChanged || r.Version == r.PreviousVersion)
	}
	if r.ImageChanged || r.DefinitionChanged {
		return false
	}
	if r.Status == "unconfirmed" {
		return r.Restart == "unknown" && r.Version == ""
	}
	if r.Version != r.PreviousVersion {
		return false
	}
	switch r.Status {
	case "current", "restored":
		return r.Restart == "yes" || r.Restart == "no" || r.Restart == "unknown"
	case "failed":
		return r.Restart == "yes" || r.Restart == "no"
	}
	return false
}

func (r Result) Summary() string {
	if !r.validDetails() || !slices.Contains([]string{"changed", "current", "unconfirmed", "failed", "restored", "skipped"}, r.Status) {
		return "unconfirmed"
	}
	line := r.Status
	if r.DefinitionChanged {
		line += " Compose settings"
		if r.ImageChanged {
			line += " and image"
		}
	} else if r.ImageChanged {
		line += " image"
	}
	switch {
	case r.PreviousVersion != "" && r.Version != "" && r.PreviousVersion != r.Version:
		line += " from " + r.PreviousVersion + " to " + r.Version
	case r.Version != "":
		line += " at " + r.Version
	case r.PreviousVersion != "":
		line += ", previously " + r.PreviousVersion
	}
	switch r.Restart {
	case "yes":
		if r.Status == "current" {
			line += ". A restart was observed during a later step."
		} else {
			line += ". Restarted."
		}
	case "no":
		line += ". No restart during this check."
	case "unknown":
		line += ". Restart unknown."
	}
	return line
}

func (r Result) validUpdateDetails() bool {
	return r.validDetails() && !r.DefinitionChanged && (r.Status != "current" || r.Restart == "no")
}

// Validate the order and scope of manual updates separately from upgrade.
// Agent-only rollout steps and the Server-only path must stay narrow.
func ValidUpdateResults(action, target, status string, rows []Result) bool {
	if len(rows) == 0 || status != "applied" && status != "failed" {
		return false
	}
	var names []string
	previous := ""
	for _, r := range rows {
		if !r.validUpdateDetails() {
			return false
		}
		switch r.Status {
		case "current", "changed":
			if previous != "" || r.Restart == "" {
				return false
			}
		case "failed", "unconfirmed":
			if previous != "" && !(previous == "unconfirmed" && r.Status == "unconfirmed") || r.Restart == "" || status == "applied" {
				return false
			}
			previous = r.Status
		case "skipped":
			if previous == "" {
				return false
			}
			previous = r.Status
		default:
			return false
		}
		names = append(names, r.Component)
	}
	switch {
	case action == "update" && target == "server" || action == "maintenance" && target == "update-server":
		return slices.Equal(names, []string{"portainer"})
	case action == "maintenance" && strings.HasPrefix(target, "agent-v") && numericVersion.MatchString(strings.TrimPrefix(target, "agent-v")):
		return slices.Equal(names, []string{"agent"})
	case action == "update" && target == "" || action == "maintenance" && target == "update":
		return slices.Equal(names, []string{"agent"}) || slices.Equal(names, []string{"traefik"}) || slices.Equal(names, []string{"traefik", "agent"})
	}
	return false
}

func readResult(line, name string) (Result, bool) {
	var r Result
	data := []byte(line)
	ok := len(data) < 512 && json.Valid(data) && configFields(data, map[string]any{
		"component": &r.Component, "status": &r.Status, "restart": &r.Restart,
		"previousVersion": &r.PreviousVersion, "version": &r.Version, "imageChanged": &r.ImageChanged,
	}) && r.Component == name && r.validUpdateDetails() && r.Restart != "" &&
		slices.Contains([]string{"current", "changed", "unconfirmed", "failed"}, r.Status)
	return r, ok
}

// Each completed step emits its own line, including before a failed exit.
// Retain verified earlier steps after interruption. A missing, malformed or
// out-of-order report never establishes a successful replacement.
func (c Change) report(ctx context.Context, output string, err error) error {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	var rows []Result
	stopped, missing := false, false
	for _, name := range []string{"portainer", "traefik", "agent"} {
		if _, ok := c.Services[name]; !ok {
			continue
		}
		row := Result{Component: name, Status: "unconfirmed", Restart: "unknown"}
		if stopped {
			row = Result{Component: name, Status: "skipped"}
		} else if !missing && len(lines) > 0 {
			if got, ok := readResult(lines[0], name); ok {
				row = got
				lines = lines[1:]
				stopped = row.Status == "failed" || row.Status == "unconfirmed"
			} else {
				missing = true
			}
		} else {
			missing = true
		}
		rows = append(rows, row)
	}
	if len(lines) != 0 && !missing {
		// Conflicting evidence. Do not present a successful result.
		for i := range rows {
			rows[i] = Result{Component: rows[i].Component, Status: "unconfirmed", Restart: "unknown"}
		}
		missing = true
	}
	if receive, ok := ctx.Value(resultsKey{}).(func([]Result)); ok {
		receive(rows)
	}
	if err == nil && (stopped || missing) {
		return progress.Failure("Could not confirm the maintenance outcome. Check the host and private journals before another update")
	}
	return err
}
