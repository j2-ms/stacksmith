package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

// One immutable, private link per operation. It identifies an attempt, never
// its outcome. Neither the journal nor the backup receipt needs a new schema.
type attempt struct {
	Operation     string `json:"operation"`
	Host          string `json:"host"`
	Action        string `json:"action"`
	Target        string `json:"target"`
	Snapshot      string `json:"snapshot"`
	ReceiptDigest string `json:"receiptDigest,omitempty"`
	Stage         string `json:"stage,omitempty"`
}

type verification struct {
	SHA256   string `json:"sha256"`
	Snapshot string `json:"snapshot"`
	Target   string `json:"target"`
}

func attemptPath(target, id string) string {
	return private + "/" + target + "/attempts/" + id + ".json"
}

func (a attempt) save() error {
	return state.WriteJSON(attemptPath(a.Target, a.Operation), a)
}

var stageName = regexp.MustCompile(`^restore-[0-9a-f]{12}-[0-9]+$`)

// Staging reviews contain the exact resolved snapshot as a standalone
// value, even with bare restore APP. An ambiguous review identifies no file.
func reviewedSnapshot(req plan.Request, impact plan.Impact) string {
	if req.Action != "restore" && req.Action != "recover" {
		return ""
	}
	var snapshot string
	for _, change := range impact.Changes {
		if sha.MatchString(change) {
			if snapshot != "" {
				return ""
			}
			snapshot = change
		}
	}
	if _, explicit, ok := strings.Cut(req.Target, "@"); ok && explicit != snapshot {
		return ""
	}
	return snapshot
}

func (a attempt) matches(host, id string, req plan.Request, reviewed string) bool {
	name, _, _ := strings.Cut(req.Target, "@")
	if a.Host != host || a.Operation != id || a.Action != req.Action || a.Target != name || !sha.MatchString(a.Snapshot) {
		return false
	}
	if req.Action == "backup" {
		return a.Stage == "" && sha.MatchString(a.ReceiptDigest)
	}
	return a.Snapshot == reviewed &&
		a.ReceiptDigest == "" && stageName.MatchString(a.Stage) && strings.HasPrefix(a.Stage, "restore-"+a.Snapshot[:12]+"-")
}

type EvidenceState int

const (
	Unknown EvidenceState = iota
	SavedReceipt
	IncompletePlaintext
	CompleteArchive
)

// Evidence is for the authorized local detail view only. It never resolves
// a missing final journal entry or grants permission to retry an operation.
type Evidence struct {
	FollowUp
	State   EvidenceState
	Problem string
}

// FindEvidence reads only the selected attempt. No catalogue, Docker,
// password, repository, network or directory search is needed on return.
func FindEvidence(ctx context.Context, host, id string, req plan.Request, impact plan.Impact) Evidence {
	return inspectEvidence(ctx, host, id, req, impact, func(path string, into any) error {
		if err := state.CheckPrivateDir(filepath.Dir(path)); err != nil {
			return err
		}
		return readJSON(path, into)
	}, state.OpenPrivate)
}

func inspectEvidence(ctx context.Context, host, id string, req plan.Request, impact plan.Impact,
	read func(string, any) error, open func(string) (*os.File, error)) Evidence {
	var a attempt
	app, _, _ := strings.Cut(req.Target, "@")
	reviewed := reviewedSnapshot(req, impact)
	if host == "" || !plan.ValidID.MatchString(id) || ValidateTarget(req.Action, req.Target, false) != nil ||
		read(attemptPath(app, id), &a) != nil || !a.matches(host, id, req, reviewed) {
		return Evidence{FollowUp: FollowUp{Snapshot: reviewed}, Problem: "Cannot match this operation to private files. An older release may have saved no link. Check the original host, journal, recovery records and independent receipt. Never choose by time or snapshot prefix."}
	}
	e := Evidence{FollowUp: FollowUp{Snapshot: a.Snapshot}}
	dir := private + "/" + app + "/"
	if a.Action == "backup" {
		e.Receipt = dir + a.Snapshot + ".json"
		var r receipt
		if read(e.Receipt, &r) != nil || !r.validFor(app) || r.Host != host || r.Snapshot != a.Snapshot || plan.Digest(r) != a.ReceiptDigest {
			e.Problem = "The snapshot receipt is missing, unsafe or inconsistent. Verification may have stopped. Preserve the repository and compare the private records with your independent copy."
			return e
		}
		e.State, e.Checksum = SavedReceipt, r.Checksum
		return e
	}
	dir += a.Stage + "/"
	e.Archive, e.Receipt = dir+app+".tar.gz", dir+"VERIFIED.json"
	f, err := open(e.Archive)
	if err != nil {
		e.Problem = "The plaintext archive is missing or unsafe. Check private permissions and whether the files were moved or cleaned up."
		return e
	}
	defer f.Close()
	var v verification
	err = read(e.Receipt, &v)
	if errors.Is(err, os.ErrNotExist) {
		e.State = IncompletePlaintext
		e.Problem = "Plaintext present without VERIFIED.json. Writing or verification may have stopped."
		return e
	}
	if err != nil || v.Target != app || v.Snapshot != a.Snapshot || !sha.MatchString(v.SHA256) {
		e.Problem = "VERIFIED.json is unreadable or inconsistent with this app and snapshot. Check the directory, permissions and independent receipt."
		return e
	}
	progress.Report(ctx, "Checking the staged archive against VERIFIED.json")
	if !matchesArchive(ctx, f, v.SHA256) {
		e.Problem = "Cannot match the archive bytes to VERIFIED.json. Check for a partial write or changed files and compare with the independent receipt."
		return e
	}
	e.State, e.Checksum = CompleteArchive, v.SHA256
	return e
}

// Hash compressed bytes without extracting anything or loading a potentially
// large archive in memory. Detect a removed, changed or replaced file.
func matchesArchive(ctx context.Context, f *os.File, expected string) bool {
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return false
	}
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for {
		if ctx.Err() != nil {
			return false
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
	}
	after, err := os.Lstat(f.Name())
	return err == nil && os.SameFile(before, after) && before.Size() == after.Size() &&
		before.ModTime().Equal(after.ModTime()) && hex.EncodeToString(h.Sum(nil)) == expected
}
