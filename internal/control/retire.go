package control

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
	"github.com/j2-ms/stacksmith/internal/state"
)

// Review is part of the new removal plan only. Never invent a terminal
// receipt for the old operation or make its approval reusable.
type removalHistory struct {
	JournalDigest []byte
	Reviewed      map[string]Receipt
}

func (r Receipt) sameOperation(other Receipt) bool {
	return r.ID == other.ID && r.Host == other.Host && r.Action == other.Action &&
		r.Target == other.Target && r.Tag == other.Tag && r.Commit == other.Commit && r.Previous == other.Previous
}

// A consumed marker is written before the first append, so an interruption
// can leave either a marker alone or a marker plus a matching journal start.
func accountedOperations(journal io.Reader, reviewed map[string]Receipt) (map[string]bool, error) {
	pending := map[string]Receipt{}
	done := map[string]bool{}
	invalid := errors.New("cannot confirm operation history. Preserve and inspect " + state.Home + "/operations.jsonl")
	lines := bufio.NewScanner(journal)
	lines.Buffer(nil, 8<<20)
	// A missing final newline may mean the last audit write was interrupted.
	lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) != 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	for lines.Scan() {
		var r struct {
			Receipt
			Progress struct {
				SchemaVersion int
				Status        string
			}
		}
		if json.Unmarshal(lines.Bytes(), &r) != nil {
			return nil, invalid
		}
		if r.Action == "rollout" {
			// The coordinator records separate progress entries in this journal.
			if r.Progress.SchemaVersion != 1 || r.Progress.Status == "" {
				return nil, invalid
			}
			continue
		}
		if r.SchemaVersion != 1 || !plan.ValidID.MatchString(r.ID) || r.Action == "" || r.Host == "" {
			return nil, invalid
		}
		start, active := pending[r.ID]
		switch r.Status {
		case "started":
			if active || done[r.ID] {
				return nil, invalid
			}
			if marker, ok := reviewed[r.ID]; ok && (!r.sameOperation(marker) || !r.Time.Equal(marker.Time)) {
				return nil, invalid
			}
			pending[r.ID] = r.Receipt
		case "applied", "failed":
			if !active || !r.sameOperation(start) {
				return nil, invalid
			}
			delete(pending, r.ID)
			done[r.ID] = true
		default:
			return nil, invalid
		}
	}
	if lines.Err() != nil {
		return nil, invalid
	}
	for id := range reviewed {
		if done[id] {
			return nil, fmt.Errorf("plan %s already has a final receipt. Check the journal and omit it from --reconciled", id)
		}
		delete(pending, id)
		done[id] = true
	}
	for id := range pending {
		return nil, fmt.Errorf("operation outcome uncertain for plan %s on this host. Inspect the saved plan and %s/operations.jsonl before removal", id, state.Home)
	}
	return done, nil
}

func interruptedPlan(host, id string) (Receipt, error) {
	var p plan.Plan
	var marker Receipt
	invalid := errors.New("cannot reconcile this ID. Check the local saved plan, consumed marker and operation journal")
	if !plan.ValidID.MatchString(id) {
		return marker, invalid
	}
	// An old plan may have expired. Check its integrity, never authorize it.
	raw, err := state.Read(plans + "/" + id + ".json")
	if err != nil || json.Unmarshal(raw, &p) != nil || !p.Matches(id) || p.Host != host {
		return marker, invalid
	}
	raw, err = state.Read(plans + "/" + id + ".used")
	if err != nil || json.Unmarshal(raw, &marker) != nil || marker.SchemaVersion != 1 || marker.Status != "started" ||
		marker.ID != id || marker.Host != host || marker.Time.IsZero() || marker.Action != p.Request.Action ||
		marker.Target != p.Request.Target || marker.Tag != p.Request.Tag || marker.Commit != p.Request.Commit {
		return marker, invalid
	}
	return marker, nil
}

// Called under the same host lock at preview and again before consuming the
// removal plan. Bind approval to the exact journal and reviewed markers.
func checkRetirement(current, host string, ids []string) (removalHistory, error) {
	history := removalHistory{Reviewed: make(map[string]Receipt)}
	for _, id := range ids {
		if _, seen := history.Reviewed[id]; seen || id == current {
			return history, errors.New("supply each interrupted plan ID exactly once")
		}
		marker, err := interruptedPlan(host, id)
		if err != nil {
			return history, err
		}
		history.Reviewed[id] = marker
	}
	var source io.Reader = strings.NewReader("")
	journal, err := state.OpenPrivate(state.Home + "/operations.jsonl")
	if err == nil {
		defer journal.Close()
		source = journal
	} else if !errors.Is(err, os.ErrNotExist) {
		return history, errors.New("cannot read the operation journal. Stop and review it before removal")
	}
	hash := sha256.New()
	accounted, err := accountedOperations(io.TeeReader(source, hash), history.Reviewed)
	if err != nil {
		return history, err
	}
	history.JournalDigest = hash.Sum(nil)
	return history, checkOutstanding(current, accounted)
}

func checkOutstanding(current string, accounted map[string]bool) error {
	data, err := state.Read(state.Home + "/rollout.json")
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
			if !plan.ValidID.MatchString(id) || state.CheckPath(plans+"/"+name, true) != nil {
				return errors.New("invalid consumed marker. Inspect private plans before removal")
			}
			if !accounted[id] {
				return fmt.Errorf("unconfirmed used plan %s on this host. Inspect its marker and operation journal before removal", id)
			}
		}
	}
	// ReadDir puts .json before .used. Check every consumed marker first
	// so an interruption before the first append cannot look like an unused plan.
	for _, f := range files {
		name := f.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			if strings.HasPrefix(name, ".pending-") {
				return errors.New("unfinished plan write. Preserve it and inspect the operation journal")
			}
			continue
		}
		if id == current || accounted[id] {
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
