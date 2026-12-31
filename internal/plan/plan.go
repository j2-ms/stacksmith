// Package plan binds an approved operation to a specific machine, binary,
// input set, observation and time window. Reconstruct before applying.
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
	complete bool
}

func (i Impact) WithReview(lines ...string) Impact {
	i.review = &review{digest: Digest(i), lines: slices.Clone(lines)}
	return i
}

// WithResult records the planner's positive evidence that this local task
// is already complete. Empty changes alone never skip a decision. An
// interactive check may finish here without writing an unused approval.
func (i Impact) WithResult(lines ...string) Impact {
	i = i.WithReview(lines...)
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
	Fingerprint   string    `json:"fingerprint"`
	Impact        Impact    `json:"impact"`
}

var ValidID = regexp.MustCompile("^[0-9a-f]{64}$")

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
	p := Plan{SchemaVersion: 1, Request: req, Host: s.Host, Created: now, Expires: now.Add(Lifetime), Fingerprint: Digest([]any{s, inputs}), Impact: impact}
	p.ID = Digest(p)
	return p
}

// Matches checks the complete saved document, independently of expiry.
// Approval still requires a fresh observation and Verify under the host lock.
func (p Plan) Matches(id string) bool {
	if p.SchemaVersion != 1 || !ValidID.MatchString(id) || p.ID != id || p.Expires.Sub(p.Created) != Lifetime {
		return false
	}
	p.ID = ""
	return Digest(p) == id
}

var ErrChanged = errors.New("approval does not match current observation, executable or inputs; generate a fresh plan")

func (p Plan) Verify(now time.Time, id string, rebuilt Plan) error {
	if !p.Matches(id) || !rebuilt.Matches(id) {
		return ErrChanged
	}
	if now.Before(p.Created) || !now.Before(p.Expires) {
		return errors.New("plan outside its 15 minute window; generate a fresh plan")
	}
	return nil
}
