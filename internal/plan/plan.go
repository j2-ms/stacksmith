// Package plan binds an approved operation to a specific machine, binary,
// input set and observation. Reconstruct before applying.
package plan

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
)

type Request struct {
	Action          string   `json:"action"`
	Target          string   `json:"target,omitempty"`
	Catalogs        []string `json:"catalogs,omitempty"`
	CatalogDigest   string   `json:"catalogDigest,omitempty"`
	Config          string   `json:"config,omitempty"`
	Tag             string   `json:"tag,omitempty"`
	Commit          string   `json:"commit,omitempty"`
	PublishedStable bool     `json:"publishedStable,omitempty"`
	Candidate       bool     `json:"candidate,omitempty"`
	Reconciled      []string `json:"reconciled,omitempty"`
}

func (r Request) ChangesCLI() bool {
	return r.Target == "cli" && (r.Action == "update" || r.Action == "uninstall")
}

func (r Request) PausesMaintenance() bool {
	return r.Action == "maintenance" && r.Target == "disable"
}

type Impact struct {
	Changes        []string `json:"changes"`
	Preserves      []string `json:"preserves"`
	Restarts       []string `json:"restarts"`
	Downtime       string   `json:"downtime"`
	Recovery       string   `json:"recovery"`
	BackupRequired bool     `json:"backupRequired"`
	Verification   []string `json:"verification"`

	review *review
}

// Only a local planner can supply a shorter account of its own impact.
// Never read it from a saved plan or a remote host. If another check adds
// evidence (e.g. reconciliation on removal), show the full impact instead.
type review struct {
	digest   string
	lines    []string
	checks   []string
	complete bool
}

func (i Impact) WithReview(lines ...string) Impact {
	return i.WithReviewChecks(lines, i.Verification)
}

// WithReviewChecks selects the checks that add information to the short
// review. The entire verification record remains available in details.
func (i Impact) WithReviewChecks(lines, checks []string) Impact {
	i.review = &review{digest: Digest(i), lines: slices.Clone(lines), checks: slices.Clone(checks)}
	return i
}

func (i Impact) ReviewChecks() []string {
	if i.review == nil || i.review.digest != Digest(i) {
		return slices.Clone(i.Verification)
	}
	return slices.Clone(i.review.checks)
}

// WithResult records the planner's positive evidence that this local task
// is already complete. Empty changes alone never skip a decision. An
// interactive check may finish here without writing an unused approval.
func (i Impact) WithResult(lines ...string) Impact {
	return i.WithResultChecks(lines, i.Verification)
}

// WithResultChecks records what was actually checked when no replacement
// is needed. Keep instructions for a future change out of that result.
func (i Impact) WithResultChecks(lines, checks []string) Impact {
	i = i.WithReviewChecks(lines, checks)
	i.review.complete = len(i.Changes) == 0 && len(i.Restarts) == 0 && !i.BackupRequired
	return i
}

func (i Impact) Result() []string {
	if i.review == nil || !i.review.complete {
		return nil
	}
	return i.Review()
}

func (i Impact) Review() []string {
	if i.review == nil || i.review.digest != Digest(i) {
		return nil
	}
	return slices.Clone(i.review.lines)
}

type Plan struct {
	SchemaVersion int       `json:"schemaVersion"`
	ID            string    `json:"id"`
	Request       Request   `json:"request"`
	Host          string    `json:"host"`
	Created       time.Time `json:"created"`
	Expires       time.Time `json:"expires"`
	History       string    `json:"history,omitempty"`
	Fingerprint   string    `json:"fingerprint"`
	Impact        Impact    `json:"impact"`
}

var ValidID = regexp.MustCompile("^[0-9a-f]{64}$")

// Lifetime is fixed for legacy v1 documents only. Never extend their approval.
const Lifetime = 15 * time.Minute

func Digest(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func New(now time.Time, req Request, s discovery.Snapshot, inputs any, impact Impact) Plan {
	now = now.UTC()
	// Bind approval to whether a run is scheduled. Its precise time may
	// vary with systemd's randomized delay.
	if s.Maintenance.NextRun != "" {
		s.Maintenance.NextRun = "scheduled"
	}
	p := Plan{SchemaVersion: 2, Request: req, Host: s.Host, Created: now, Fingerprint: Digest([]any{s, inputs}), Impact: impact}
	p.ID = Digest(p)
	return p
}

// After binds a new review to the most recent operation on these resources.
// A later change invalidates it even if the original files are restored.
func (p Plan) After(operation string) Plan {
	p.History, p.ID = operation, ""
	p.ID = Digest(p)
	return p
}

func (p Plan) validWindow() bool {
	if p.Created.IsZero() {
		return false
	}
	switch p.SchemaVersion {
	case 1:
		return p.History == "" && p.Request.CatalogDigest == "" && p.Expires.Equal(p.Created.Add(Lifetime))
	case 2:
		return p.Expires.IsZero() && (p.History == "" || ValidID.MatchString(p.History))
	}
	return false
}

// Current only checks the clock. An unused review is never evidence that
// its contents still match or that anyone has authorized the operation.
func (p Plan) Current(now time.Time) bool {
	return p.validWindow() && !now.Before(p.Created) && (p.SchemaVersion == 2 || now.Before(p.Expires))
}

// Matches checks the complete saved document, independently of expiry.
// Approval still requires a fresh observation and Verify under the host lock.
func (p Plan) Matches(id string) bool {
	if !p.validWindow() || !ValidID.MatchString(id) || p.ID != id {
		return false
	}
	p.ID = ""
	return Digest(p) == id
}

var ErrChanged = errors.New("Review the change again before continuing.")

func (p Plan) Verify(now time.Time, id string, rebuilt Plan) error {
	switch {
	case !p.Matches(id):
		return errors.New("The saved review does not match its ID. Check the private record and operation history.")
	case now.Before(p.Created):
		return errors.New("The saved review is dated in the future. Check the host clock.")
	case !p.Current(now):
		return fmt.Errorf("This earlier review expired. %w", ErrChanged)
	case !rebuilt.Matches(rebuilt.ID):
		return errors.New("Cannot verify the new observation. No change started.")
	case rebuilt.ID == id:
		return nil
	case p.SchemaVersion != rebuilt.SchemaVersion:
		return fmt.Errorf("This review was saved by an older CLI. %w", ErrChanged)
	case p.Host != rebuilt.Host:
		return fmt.Errorf("The host name changed. %w", ErrChanged)
	case p.History != rebuilt.History:
		return fmt.Errorf("Another operation superseded this review. Check its outcome. %w", ErrChanged)
	case Digest(p.Request) != Digest(rebuilt.Request):
		return fmt.Errorf("The selected task or settings changed. %w", ErrChanged)
	case Digest(p.Impact) != Digest(rebuilt.Impact):
		return fmt.Errorf("The effects or recovery requirements changed. %w", ErrChanged)
	default:
		return fmt.Errorf("The host, executable or inputs changed. %w", ErrChanged)
	}
}
