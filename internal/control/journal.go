package control

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

const journalPath = state.Home + "/operations.jsonl"

type journalRecord struct {
	start, final *Receipt
	finalOrder   int
	conflict     bool
}

func (r Receipt) sameOperation(other Receipt) bool {
	return r.ID == other.ID && r.Host == other.Host && r.Action == other.Action &&
		r.Target == other.Target && r.Tag == other.Tag && r.Commit == other.Commit && r.Previous == other.Previous &&
		(r.Retirement == nil && other.Retirement == nil || plan.Digest(r.Retirement) == plan.Digest(other.Retirement))
}

// A successful upgrade requires a result for each service in one supported
// installation. An interrupted dispatch has no such evidence. Never accept
// a skipped or unconfirmed service as part of an applied receipt.
func (r Receipt) validComponents() bool {
	if r.Status == "started" || r.StoppedBefore == "dispatch" {
		return len(r.Components) == 0
	}
	if r.Action != "upgrade" {
		// Earlier v1 maintenance receipts have no component detail.
		return len(r.Components) == 0 || maintenance.ValidUpdateResults(r.Action, r.Target, r.Status, r.Components)
	}
	if r.Target != "" || !maintenance.ValidResults(r.Components) {
		return false
	}
	for _, c := range r.Components {
		if c.Status != "current" && c.Status != "changed" {
			return r.Status == "failed"
		}
	}
	return r.Status == "applied"
}

// Stream the append-only journal once. An invalid sequence for a known
// ID leaves that ID uncertain. An unidentifiable record or a torn write
// prevents drawing conclusions from the absence of any record.
func scanJournal(ctx context.Context, journal io.Reader, requested string) (map[string]journalRecord, error) {
	records := make(map[string]journalRecord)
	invalid := errors.New("cannot confirm operation history. Preserve and inspect " + journalPath)
	lines := bufio.NewScanner(journal)
	lines.Buffer(nil, 8<<20)
	lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) != 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	var finalOrder int
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var r struct {
			Receipt
			Progress struct {
				SchemaVersion int
				Status        string
			}
		}
		if json.Unmarshal(lines.Bytes(), &r) != nil {
			return records, invalid
		}
		if r.Action == "rollout" && r.ID == "" {
			// Coordinator progress shares the file but has no local plan ID.
			if r.Progress.SchemaVersion != 1 || r.Progress.Status == "" {
				return records, invalid
			}
			continue
		}
		if !plan.ValidID.MatchString(r.ID) {
			return records, invalid
		}
		if requested != "" && r.ID != requested {
			continue
		}
		entry := records[r.ID]
		switch {
		case r.SchemaVersion != 1 || r.Action == "" || r.Host == "" || r.Time.IsZero():
			entry.conflict = true
		case !r.validComponents():
			entry.conflict = true
		case r.StoppedBefore != "" && (r.Status != "failed" || r.StoppedBefore != "dispatch" && r.StoppedBefore != r.cliStep()):
			entry.conflict = true
		case r.Status == "started" && entry.start == nil:
			entry.start = &r.Receipt
		case (r.Status == "applied" || r.Status == "failed") && entry.start != nil && entry.final == nil &&
			r.sameOperation(*entry.start) && !r.Time.Before(entry.start.Time):
			finalOrder++
			entry.final, entry.finalOrder = &r.Receipt, finalOrder
		default:
			entry.conflict = true
		}
		records[r.ID] = entry
	}
	if lines.Err() != nil {
		return records, invalid
	}
	return records, nil
}

func loadJournal(ctx context.Context, requested string) (map[string]journalRecord, []byte, error) {
	var source io.Reader = strings.NewReader("")
	journal, err := state.OpenPrivate(journalPath)
	if err == nil {
		defer journal.Close()
		source = journal
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.New("cannot read the operation journal. Preserve and inspect " + journalPath)
	}
	hash := sha256.New()
	records, err := scanJournal(ctx, io.TeeReader(source, hash), requested)
	return records, hash.Sum(nil), err
}
