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
	conflict     bool
}

func (r Receipt) sameOperation(other Receipt) bool {
	return r.ID == other.ID && r.Host == other.Host && r.Action == other.Action &&
		r.Target == other.Target && r.Tag == other.Tag && r.Commit == other.Commit && r.Previous == other.Previous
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
		case len(r.Components) != 0 && (r.Action != "upgrade" || r.Status == "started" || !maintenance.ValidResults(r.Components)):
			entry.conflict = true
		case r.StoppedBefore != "" && (r.Status != "failed" || r.StoppedBefore != "dispatch" && r.StoppedBefore != r.cliStep()):
			entry.conflict = true
		case r.Status == "started" && entry.start == nil:
			entry.start = &r.Receipt
		case (r.Status == "applied" || r.Status == "failed") && entry.start != nil && entry.final == nil &&
			r.sameOperation(*entry.start) && !r.Time.Before(entry.start.Time):
			entry.final = &r.Receipt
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
