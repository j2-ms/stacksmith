package control

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
	"github.com/j2-ms/stacksmith/internal/state"
)

// Check both halves of the protocol. A crash can leave a .used marker
// before the first audit write, or a started record with no final receipt.
func completedOperations(data []byte) (map[string]bool, error) {
	done := map[string]bool{}
	invalid := errors.New("cannot confirm operation history. Preserve and inspect " + state.Home + "/operations.jsonl")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return nil, invalid
	}
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, 8<<20)
	for lines.Scan() {
		var r Receipt
		if json.Unmarshal(lines.Bytes(), &r) != nil {
			return nil, invalid
		}
		if r.Action == "rollout" {
			// The coordinator records separate progress entries in this journal.
			var record struct{ Progress rollout.Progress }
			if json.Unmarshal(lines.Bytes(), &record) != nil || record.Progress.SchemaVersion != 1 || record.Progress.Status == "" {
				return nil, invalid
			}
			continue
		}
		if r.SchemaVersion != 1 || !plan.ValidID.MatchString(r.ID) || r.Action == "" || r.Host == "" {
			return nil, invalid
		}
		complete, seen := done[r.ID]
		switch r.Status {
		case "started":
			if seen {
				return nil, invalid
			}
			done[r.ID] = false
		case "applied", "failed":
			if !seen || complete {
				return nil, invalid
			}
			done[r.ID] = true
		default:
			return nil, invalid
		}
	}
	if lines.Err() != nil {
		return nil, invalid
	}
	for _, complete := range done {
		if !complete {
			return nil, errors.New("operation outcome uncertain. Check the host and " + state.Home + "/operations.jsonl before removal")
		}
	}
	return done, nil
}

// Called under the same host lock at preview and again before consuming the
// removal plan. No saved plan, used marker or journal is deleted or edited.
func checkRetirement(current string) error {
	data, err := state.Read(state.Home + "/operations.jsonl")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot read the operation journal. Stop and review it before removal")
	}
	done, err := completedOperations(data)
	if err != nil {
		return err
	}
	data, err = state.Read(state.Home + "/rollout.json")
	if !errors.Is(err, os.ErrNotExist) {
		var r rollout.Progress
		if err != nil || json.Unmarshal(data, &r) != nil || r.SchemaVersion != 1 || r.Status != "complete" || r.Pending != "" || len(r.Batch) > 0 || r.Approval != "" {
			return errors.New("active or unreadable rollout. Check rollout status and finish recovery before removal")
		}
	}
	if err = state.CheckPath(plans, false); err != nil {
		return err
	}
	files, err := os.ReadDir(plans)
	if err != nil {
		return err
	}
	for _, f := range files {
		name := f.Name()
		if id, ok := strings.CutSuffix(name, ".used"); ok {
			if !done[id] || state.CheckPath(plans+"/"+name, true) != nil {
				return errors.New("unconfirmed used plan. Reconcile the operation journal before removal")
			}
			continue
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			if strings.HasPrefix(name, ".pending-") {
				return errors.New("unfinished plan write. Preserve it and inspect the operation journal")
			}
			continue
		}
		if id == current || done[id] {
			continue
		}
		var x plan.Plan
		raw, err := state.Read(plans + "/" + name)
		if err != nil || json.Unmarshal(raw, &x) != nil || !x.Matches(id) {
			return errors.New("unreadable saved plan. Inspect private plans before removal")
		}
		if time.Now().Before(x.Expires) {
			return fmt.Errorf("pending plan %s. Finish approved work or wait until %s", id, x.Expires.Format(time.RFC3339))
		}
	}
	return nil
}
