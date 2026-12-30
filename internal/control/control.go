// Package control is the common, non-interactive interface for humans and agents.
// Catalogues, discovery labels and cached requests cannot supply executable code.
package control

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

const plans = state.Home + "/plans"
const ServiceBase = catalog.ServiceBase

type operation struct {
	impact plan.Impact
	inputs any
	run    func() error
}

func prepare(ctx context.Context, s discovery.Snapshot, r plan.Request) (operation, error) {
	// Server readiness reports incomplete inventory alongside any known
	// conflicts and refuses planning before reading bootstrap credentials.
	server := r.Action == "init" && r.Target == "server"
	if s.OS != "linux" || !s.Docker && !server && !r.PausesMaintenance() {
		return operation{}, errors.New("complete local Linux Docker inventory required")
	}
	// Restore and recover only stage private archives for isolated verification.
	// A timer-only pause can prevent another run during recovery. It never
	// invokes the service, writes updater state or resolves the transaction.
	pending := len(s.Maintenance.Pending) > 0 || slices.Contains(s.Issues, "maintenance.journal-unreadable")
	if pending && !r.PausesMaintenance() && r.Action != "restore" && r.Action != "recover" {
		return operation{}, errors.New("resolve maintenance recovery before further operations. Preserve the private journal, images and rollback containers")
	}
	switch r.Action {
	case "adopt":
		c, err := adopt.Prepare(s, r.Target)
		return operation{c.Impact, c, func() error { return adopt.Apply(c) }}, err
	case "init", "join":
		mode := r.Target
		if r.Action == "join" {
			mode = "join"
		} else if mode == "join" {
			return operation{}, errors.New("use join for an agent")
		}
		c, err := base.Plan(ctx, s, mode, r.Config)
		if err == nil && mode == "join" && r.Target != "" && c.ServerConfig.Server != r.Target {
			return operation{}, errors.New("join destination must match the approved bootstrap server")
		}
		return operation{c.Impact, c, func() error { return base.Apply(ctx, c) }}, err
	case "prepare":
		p, err := catalog.Plan(r.Catalogs, r.Target, ServiceBase)
		if err != nil {
			return operation{}, err
		}
		return prepareApplication(s, p)
	case "update", "maintenance":
		target := r.Target
		if r.Action == "update" {
			if target == "server" {
				target = "update-server"
			} else if target == "" {
				target = "update"
			} else {
				return operation{}, errors.New("use update or update server")
			}
		}
		c, e := maintenance.Plan(ctx, s, target)
		return operation{c.Impact, c, func() error { return maintenance.Apply(ctx, c) }}, e
	case "backup", "restore", "recover":
		c, e := recovery.Plan(ctx, s, r.Action, r.Target)
		return operation{c.Impact, c, func() error { return recovery.Apply(ctx, c) }}, e
	case "egress":
		c, e := egress.Plan(ctx, s, r.Target)
		return operation{c.Impact, c, func() error { return egress.Apply(ctx, c) }}, e
	}
	return operation{}, errors.New("unsupported planning operation")
}

func build(ctx context.Context, now time.Time, r plan.Request, current, version string) (plan.Plan, operation, error) {
	var p plan.Plan
	var op operation
	var s discovery.Snapshot
	digest, err := runningDigest()
	if err != nil {
		return p, op, err
	}
	if len(r.Reconciled) > 0 && (r.Action != "uninstall" || r.Target != "cli") {
		return p, op, errors.New("reconciliation is only available for CLI removal")
	}
	if r.ChangesCLI() {
		if r.Config != "" || len(r.Catalogs) != 0 {
			return p, op, errors.New("unexpected CLI management inputs")
		}
		host, err := discovery.LocalHostname()
		if err != nil {
			return p, op, err
		}
		s = discovery.Snapshot{SchemaVersion: 1, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH}
		if r.Action == "uninstall" {
			if r.Tag != "" || r.Commit != "" || r.PublishedStable {
				return p, op, errors.New("unexpected release inputs for removal")
			}
			progress.Report(ctx, "Checking outstanding work and CLI dependencies")
			history, historyErr := checkRetirement(ctx, current, host, r.Reconciled)
			c, installationErr := cliupdate.PlanRemoval(ctx)
			if err := errors.Join(historyErr, installationErr); err != nil {
				return p, op, err
			}
			impact := c.Impact()
			if len(r.Reconciled) > 0 {
				impact.Verification = append(impact.Verification, "Approval confirms independent reconciliation for this removal only. Earlier outcomes remain unconfirmed in the journal.")
				for _, id := range r.Reconciled {
					marker := history.Reviewed[id]
					impact.Verification = append(impact.Verification, fmt.Sprintf("Interrupted %s %s on %s at %s", marker.Action, marker.Target, marker.Host, marker.Time.Format(time.RFC3339)), id)
				}
			}
			op = operation{impact, []any{c, history}, func() error { return c.Apply(ctx) }}
		} else {
			// Resolve only a fresh, unpinned request. A saved approval always
			// names the selected tag and commit, including on the stable channel.
			if current == "" {
				r.PublishedStable = r.Tag == "" && r.Commit == ""
			} else if err := cliupdate.Validate(r.Tag, r.Commit); err != nil {
				return p, op, err
			}
			c, err := cliupdate.Plan(ctx, r, version)
			if err != nil {
				return p, op, err
			}
			r.Tag, r.Commit = c.Tag, c.Commit
			op = operation{c.Impact(), c, func() error { return c.Apply(ctx) }}
		}
	} else {
		if r.Tag != "" || r.Commit != "" || r.PublishedStable {
			return p, op, errors.New("release inputs require update cli")
		}
		collect := discovery.Collect
		if r.PausesMaintenance() {
			collect = discovery.CollectMaintenance
		}
		s, err = collect(ctx)
		if err != nil {
			return p, op, err
		}
		op, err = prepare(ctx, s, r)
		if err != nil {
			return p, op, err
		}
	}
	machine, e := machineIdentity()
	if e != nil {
		return p, op, e
	}
	return plan.New(now, r, s, []any{op.inputs, digest, machine}, op.impact), op, nil
}

func machineIdentity() ([]byte, error) {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil || len(strings.TrimSpace(string(machine))) < 16 {
		return nil, errors.New("machine identity unavailable")
	}
	return machine, nil
}

// A long-lived menu may outlast an update. On Linux os.Executable can
// still name the live path after its original inode has been unlinked.
func runningDigest() ([]byte, error) {
	name, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	running, err := f.Stat()
	if err != nil {
		return nil, err
	}
	current, err := os.Stat(name)
	if err != nil || !os.SameFile(current, running) {
		return nil, errors.New("the running CLI was moved or replaced. Check the active version and restart before continuing")
	}
	digest := sha256.New()
	if _, err = io.Copy(digest, f); err != nil {
		return nil, err
	}
	return digest.Sum(nil), nil
}

func authorized() error {
	if runtime.GOOS != "linux" {
		return errors.New("Run this change on the Linux host you want to manage.")
	}
	if os.Geteuid() != 0 {
		return errors.New("Stacksmith needs administrator access for this change. If you have permission, use sudo with the verified installation.")
	}
	return nil
}

// Stage writes only the nonsecret plan to the root-private spool.
func Stage(ctx context.Context, r plan.Request, version string) (plan.Plan, error) {
	var p plan.Plan
	if e := authorized(); e != nil {
		return p, e
	}
	unlock, e := state.Lock()
	if e != nil {
		return p, e
	}
	defer unlock()
	if e = state.PrivateDir(plans); e != nil {
		return p, e
	}
	p, _, e = build(ctx, time.Now(), r, "", version)
	if e != nil {
		return p, e
	}
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	return p, state.WriteJSON(plans+"/"+p.ID+".json", p)
}

type Receipt struct {
	SchemaVersion int       `json:"schemaVersion"`
	ID            string    `json:"id"`
	Action        string    `json:"action"`
	Target        string    `json:"target,omitempty"`
	Host          string    `json:"host"`
	Status        string    `json:"status"`
	Time          time.Time `json:"time"`
	Tag           string    `json:"tag,omitempty"`
	Commit        string    `json:"commit,omitempty"`
	Previous      string    `json:"previous,omitempty"`
	// Only a failed final receipt can attest to a step we never attempted.
	// Older readers still see a terminal failure and a consumed plan.
	StoppedBefore string `json:"stoppedBefore,omitempty"`
	// Local follow-up instructions only. Keep paths out of receipts and audit.
	Catalogs []string `json:"-"`
}

func (r Receipt) cliStep() string {
	if r.Target == "cli" {
		switch r.Action {
		case "update":
			return "rename"
		case "uninstall":
			return "unlink"
		}
	}
	return ""
}

func (r *Receipt) dispatch(ctx context.Context, run func() error) error {
	err := ctx.Err()
	if err != nil {
		r.StoppedBefore = "dispatch"
	} else {
		err = run()
		if errors.Is(err, cliupdate.ErrBeforeChange) {
			r.StoppedBefore = r.cliStep()
		}
	}
	r.Time = time.Now().UTC()
	r.Status = "applied"
	if err != nil {
		r.Status = "failed"
	}
	return err
}

// Describe only what this operation ruled out. Another operator could
// have changed the installation and a backup link can predate the rename.
func stopExplanation(step string) string {
	switch step {
	case "dispatch":
		return "No host action started."
	case "rename":
		return "Stacksmith did not attempt to replace the CLI. A recovery copy may exist."
	case "unlink":
		return "Stacksmith did not attempt to remove the CLI."
	}
	return ""
}

// ApplyError distinguishes a consumed approval from an attempted change.
// Even a failed marker write can leave a durable marker behind.
type ApplyError struct {
	Host          string
	Dispatched    bool
	StoppedBefore string
	step          string
	cause         error
}

func (e *ApplyError) Unwrap() error { return e.cause }

func (e *ApplyError) Error() string {
	step := e.step
	if step == "" {
		step = "Apply stopped"
	}
	if reason := stopExplanation(e.StoppedBefore); reason != "" {
		return fmt.Sprintf("%s. %s Plan consumed on %s. Do not replay.", step, reason, e.Host)
	}
	outcome := "No host action started. The approval may have been consumed."
	if e.Dispatched {
		outcome = "Apply may have changed the host."
	}
	return fmt.Sprintf("%s. %s Check %s and %s before further action. Do not replay.", step, outcome, e.Host, journalPath)
}

func applyFailure(r Receipt, err error) *ApplyError {
	step := "Apply failed during " + r.Action
	switch {
	case r.StoppedBefore == "dispatch":
		step = "Interrupted before dispatch"
	case errors.Is(err, context.Canceled):
		step = "Interrupted during " + r.Action
	case errors.Is(err, context.DeadlineExceeded):
		step = "Timed out during " + r.Action
	default:
		if message, ok := errors.AsType[progress.Failure](err); ok {
			step += ". " + message.Error()
		} else if r.Action == "prepare" {
			step += ". Preserve existing credentials, volumes and any private files"
		}
	}
	return &ApplyError{Host: r.Host, Dispatched: r.StoppedBefore != "dispatch", StoppedBefore: r.StoppedBefore, step: step, cause: err}
}

func Apply(ctx context.Context, id, version string) (Receipt, error) {
	var rec Receipt
	if e := authorized(); e != nil {
		return rec, e
	}
	if !plan.ValidID.MatchString(id) {
		return rec, errors.New("expected the full 64-character plan ID")
	}
	unlock, e := state.Lock()
	if e != nil {
		return rec, e
	}
	defer unlock()
	b, e := state.Read(plans + "/" + id + ".json")
	var p plan.Plan
	if e != nil || json.Unmarshal(b, &p) != nil {
		return rec, errors.New("cannot read the approved plan. Check saved work and private state on this host")
	}
	if _, e = os.Lstat(plans + "/" + id + ".used"); !errors.Is(e, os.ErrNotExist) {
		return rec, errors.New("plan already consumed or cannot confirm its availability. Check the host and operation journal. Do not replay")
	}
	// Evidence of a previous attempt takes priority over advice to replan.
	// Only a valid removal goes on to check the entire history in build.
	verification := p.Verify(time.Now(), id, p)
	if verification != nil || p.Request.Action != "uninstall" {
		journal, _, err := loadJournal(ctx, id)
		if err != nil {
			return rec, err
		}
		if _, used := journal[id]; used {
			return rec, errors.New("plan already recorded in the journal without its marker. Check the host and operation history. Do not replay")
		}
	}
	if verification != nil {
		return rec, verification
	}
	progress.Report(ctx, "Rechecking the approved plan on "+p.Host)
	fresh, op, e := build(ctx, p.Created, p.Request, id, version)
	if e != nil {
		return rec, e
	}
	approvedAt := time.Now().UTC()
	if e = p.Verify(approvedAt, id, fresh); e != nil {
		return rec, e
	}
	if ctx.Err() != nil {
		return rec, ctx.Err()
	}
	rec = Receipt{SchemaVersion: 1, ID: id, Action: p.Request.Action, Target: p.Request.Target, Host: p.Host, Status: "started", Time: approvedAt, Catalogs: p.Request.Catalogs}
	if c, ok := op.inputs.(cliupdate.Change); ok {
		rec.Tag, rec.Commit, rec.Previous = c.Tag, c.Commit, c.Previous()
	}
	if e = state.WriteJSON(plans+"/"+id+".used", rec); e != nil {
		return rec, &ApplyError{Host: rec.Host, step: "Could not confirm the consumed marker", cause: e}
	}
	if e = state.Audit(rec); e != nil {
		return rec, &ApplyError{Host: rec.Host, step: "Could not confirm the journal start", cause: e}
	}
	progress.Report(ctx, "Applying "+rec.Action+" on "+rec.Host)
	err := rec.dispatch(ctx, op.run)
	if e = state.Audit(rec); e != nil {
		step := "Could not confirm the final " + rec.Status + " receipt"
		if err != nil {
			step = applyFailure(rec, err).step + ". " + step
		}
		// Without a confirmed final receipt the history still needs review.
		return rec, &ApplyError{Host: rec.Host, Dispatched: rec.StoppedBefore != "dispatch", step: step, cause: errors.Join(err, e)}
	}
	if err != nil {
		return rec, applyFailure(rec, err)
	}
	return rec, nil
}
