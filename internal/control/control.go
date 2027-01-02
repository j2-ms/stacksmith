// Package control is the common, non-interactive interface for humans and agents.
// Catalogues, discovery labels and cached requests cannot supply executable code.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/j2-ms/stacksmith/internal/retire"
	"github.com/j2-ms/stacksmith/internal/state"
)

const plans = state.Home + "/plans"
const ServiceBase = catalog.ServiceBase

var (
	ErrUsedReview       = errors.New("plan already consumed or cannot confirm its availability. Check the host and operation journal. Do not replay")
	ErrJournalReview    = errors.New("plan already recorded in the journal without its marker. Check the host and operation history. Do not replay")
	ErrUnreadableReview = errors.New("Cannot read the saved plan. Check private state and the operation journal on this host.")
)

type operation struct {
	impact plan.Impact
	inputs any
	run    func() error
}

// InventoryError keeps the original machine diagnostic. A local operator can
// distinguish unavailable Docker from a changing or partially observed host.
type InventoryError struct {
	Host, OS        string
	Seen            int
	Issues          []string
	RecoveryPending bool
}

func (*InventoryError) Error() string { return "complete local Linux Docker inventory required" }

func prepare(ctx context.Context, s discovery.Snapshot, r plan.Request, current string) (operation, error) {
	// Server readiness reports incomplete inventory alongside any known
	// conflicts and refuses planning before reading bootstrap credentials.
	server := r.Action == "init" && (r.Target == "server" || r.Target == "combined")
	pending := len(s.Maintenance.Pending) > 0 || slices.Contains(s.Issues, "maintenance.journal-unreadable")
	if s.OS != "linux" || !s.Docker && !server && !r.PausesMaintenance() {
		return operation{}, &InventoryError{Host: s.Host, OS: s.OS, Seen: len(s.Containers), Issues: s.Issues, RecoveryPending: pending}
	}
	// Restore and recover only stage private archives for isolated verification.
	// A timer-only pause can prevent another run during recovery. It never
	// invokes the service, writes updater state or resolves the transaction.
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
		c, err := base.Plan(ctx, s, mode, r.Config, r.Target)
		return operation{c.Impact, c, func() error { return base.Apply(ctx, c) }}, err
	case "prepare":
		p, err := catalog.Plan(r.Catalogs, r.Target, ServiceBase)
		if err != nil {
			return operation{}, err
		}
		if err := catalog.CheckSelection(ctx, p.Entry); err != nil {
			return operation{}, err
		}
		return prepareApplication(s, p)
	case "upgrade":
		if r.Target != "" || r.Config != "" || len(r.Catalogs) != 0 {
			return operation{}, errors.New("Use upgrade on the local host without a target or settings.")
		}
		if err := updateReady(ctx, s.Host, r); err != nil {
			return operation{}, err
		}
		c, err := maintenance.PlanUpgrade(ctx, s)
		return operation{c.Impact, c, func() error { return c.Apply(ctx) }}, err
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
		// A manual update or newly enabled timer can change the Agent
		// or its Server. Keep timer pauses and the coordinator's own
		// version-specific Agent operation available.
		if target == "update" || target == "update-server" || target == "enable" {
			if err := updateReady(ctx, s.Host, r); err != nil {
				return operation{}, err
			}
		}
		c, e := maintenance.Plan(ctx, s, target)
		return operation{c.Impact, c, func() error { return maintenance.Apply(ctx, c) }}, e
	case "backup", "restore", "recover":
		c, e := recovery.Plan(ctx, s, r.Action, r.Target)
		return operation{c.Impact, &c, func() error { return c.Apply(ctx, current) }}, e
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
	digest, err := state.RunningDigest()
	if err != nil {
		return p, op, err
	}
	if len(r.Reconciled) > 0 && (r.Action != "uninstall" || r.Target != "cli") {
		return p, op, errors.New("reconciliation is only available for CLI removal")
	}
	if r.Candidate && (r.Action != "update" || r.Target != "cli" || r.PublishedStable ||
		cliupdate.ValidateCandidate(r.Tag) != nil || current == "" && r.Commit != "") {
		return p, op, cliupdate.ErrCandidateSyntax
	}
	if r.ChangesCLI() || r.Action == "uninstall" {
		if r.Config != "" || len(r.Catalogs) != 0 {
			return p, op, errors.New("unexpected CLI management inputs")
		}
		host, err := discovery.LocalHostname()
		if err != nil {
			return p, op, err
		}
		s = discovery.Snapshot{SchemaVersion: 1, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH}
		if r.Action == "uninstall" && (r.Tag != "" || r.Commit != "" || r.PublishedStable) {
			return p, op, errors.New("unexpected release inputs for removal")
		}
		if r.Action == "uninstall" && r.Target != "cli" {
			op, err = planRetirement(ctx, current, host, r.Target)
			if err != nil {
				return p, op, err
			}
		} else if r.Action == "uninstall" {
			done := progress.IfSlow(ctx, "Checking saved work and what depends on Stacksmith")
			history, historyErr := checkRetirement(ctx, current, host, r.Reconciled)
			c, installationErr := cliupdate.PlanRemoval(ctx)
			done()
			if err := removalErrors(historyErr, installationErr); err != nil {
				return p, op, err
			}
			impact := history.reconciliation(c.Impact(), r.Reconciled)
			op = operation{impact, []any{c, history}, func() error { return c.Apply(ctx) }}
		} else {
			// Resolve only a fresh, unpinned request. A saved approval always
			// names the selected tag and commit, including on the stable channel.
			if current == "" {
				r.PublishedStable = r.Tag == "" && r.Commit == ""
			} else if err := cliupdate.Validate(r.Tag, r.Commit); err != nil {
				return p, op, err
			}
			h := inspectHistory(ctx, host, "")
			if err := h.checkUpdate(r, state.Read); err != nil {
				return p, op, err
			}
			c, err := cliupdate.Plan(ctx, r, version)
			if err != nil {
				return p, op, err
			}
			r.Tag, r.Commit = c.Tag, c.Commit
			op = h.replacement(c, current, ctx)
		}
	} else {
		if r.Tag != "" || r.Commit != "" || r.PublishedStable {
			return p, op, errors.New("release inputs require update cli")
		}
		if r.Action == "join" {
			// Refuse a changed or untrusted destination before even probing
			// Docker. Planning repeats the check before contacting the Server.
			if err := base.CheckJoin(ctx, r.Config, r.Target); err != nil {
				return p, op, err
			}
		}
		collect := discovery.Collect
		if r.PausesMaintenance() {
			collect = discovery.CollectMaintenance
		}
		s, err = collect(ctx)
		if err != nil {
			return p, op, err
		}
		op, err = prepare(ctx, s, r, current)
		if err != nil {
			return p, op, err
		}
	}
	if app, ok := op.inputs.(catalog.Preparation); ok {
		r.CatalogDigest = app.Entry.Digest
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

var ErrAdministrator = errors.New("Stacksmith needs administrator access for this change. If you have permission, use sudo with the verified installation.")

func authorized() error {
	if runtime.GOOS != "linux" {
		return errors.New("Run this change on the Linux host you want to manage.")
	}
	if os.Geteuid() != 0 {
		return ErrAdministrator
	}
	return nil
}

// Check both ends of a rollout at preview and again under the apply lock.
// Replacing a coordinator could strand its batch or revive it on rollback.
func updateReady(ctx context.Context, host string, r plan.Request) error {
	h := inspectHistory(ctx, host, "")
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.checkUpdate(r, state.Read)
}

func (h history) checkUpdate(r plan.Request, read func(string) ([]byte, error)) error {
	checks := h.rolloutChecks()
	checkRollout(&checks, read)
	if err := checks.Err(); err != nil {
		return err
	}
	// A trial needs a complete journal for recovery. A stable update can
	// still recover from an earlier interrupted CLI replacement.
	if r.Candidate && (h.State != "present" || h.Incomplete()) {
		return errors.New("Resolve unfinished work before a CLI trial. Check stacksmith work and rollout status. Use stacksmith resume to revisit an existing plan.")
	}
	if r.Action == "upgrade" && h.Incomplete() {
		return errors.New("Cannot confirm earlier work. Check saved plans and the operation journal before upgrading.")
	}
	for _, item := range h.Items {
		if item.Status == "uncertain" && (item.Action == "" || item.agentRollout()) {
			return errors.New("Cannot rule out an interrupted Agent rollout. Check the host journal and coordinator before continuing.")
		}
	}
	return nil
}

// Replacing the CLI retires unused reviews even though services stay up.
// Bind the affected work to the selection. Another preview of exactly the
// same release is an alternative, never a reason to switch IDs. It still
// rules out acting without a question.
type replacement struct {
	*cliupdate.Change
	Affected    map[string]string `json:",omitempty"`
	otherWork   bool
	unconfirmed bool
}

func (h history) replacement(c cliupdate.Change, current string, ctx context.Context) operation {
	impact := c.Impact()
	lines := impact.Review()
	affected := make(map[string]string)
	if h.State != "present" || len(h.Unavailable) > 0 {
		affected["history"] = plan.Digest([]any{h.State, h.Unavailable})
	}
	// A later successful attempt at this task resolves a recorded failure.
	// Use the order of final receipts, never the time the review was saved.
	completed := map[scope]int{}
	for _, w := range h.Items {
		if w.Status == "applied" {
			task := scope{w.Action, w.Target}
			completed[task] = max(completed[task], w.finalOrder)
		}
	}
	unknown, pending, alternative := len(affected) != 0, false, false
	for _, w := range h.Items {
		switch w.Status {
		case "unused":
			if w.ID == current || w.Checked(h.Host) {
				continue
			}
			if w.Action == "update" && w.Target == "cli" && w.Tag == c.Tag && w.Source.Commit == c.Commit && w.Candidate == (c.Trial != nil) {
				alternative = true
				continue
			}
			pending = true
		case "failed":
			if w.StoppedBefore != "" && !w.retiredServices() || completed[scope{w.Action, w.Target}] > w.finalOrder {
				continue
			}
			unknown = true
		case "uncertain":
			unknown = true
		default:
			continue
		}
		affected[w.ID] = w.Status
	}
	var warnings []string
	if unknown {
		warnings = append(warnings, "Earlier work may be incomplete. Check stacksmith work before updating.")
	}
	if pending {
		warnings = append(warnings, "Other saved changes will need a new review after this update.")
	}
	if len(warnings) != 0 {
		impact.Recovery = strings.Join(warnings, "\n") + "\n" + impact.Recovery
	}
	if alternative && !pending {
		warnings = append(warnings, "Earlier reviews for "+c.Tag+" will no longer apply.")
	}
	if len(lines) != 0 && len(warnings) != 0 {
		impact = impact.WithReview(append(warnings, lines...)...)
	}
	in := &replacement{Change: &c, Affected: affected, otherWork: len(warnings) != 0, unconfirmed: unknown}
	return operation{impact, in, func() error { return c.Apply(ctx) }}
}

var errOtherSavedWork = fmt.Errorf("This update now affects other saved work. %w\nsudo stacksmith work", plan.ErrChanged)

// Check the same narrow permission at selection and immediately before use.
// An equivalent preview can appear between the two without changing the
// release or its impact. Only name other work when we actually found it.
func (op operation) checkRoutineUpdate(ctx context.Context, p plan.Plan) error {
	c, ok := op.inputs.(*replacement)
	r := p.Request
	if ok && c.otherWork {
		return errOtherSavedWork
	}
	if ok && r.Action == "update" && r.Target == "cli" && r.PublishedStable &&
		!r.Candidate && r.Tag == c.Tag && r.Commit == c.Commit && r.Config == "" && len(r.Catalogs) == 0 && r.CatalogDigest == "" &&
		len(r.Reconciled) == 0 && c.Routine(ctx) && plan.Digest(c.Impact()) == plan.Digest(p.Impact) {
		return nil
	}
	return plan.ErrChanged
}

// Stage always saves an explicit preview. An interactive task can finish
// during inspection, but only with affirmative evidence from its planner.
func Stage(ctx context.Context, r plan.Request, version string, interactive bool) (plan.Plan, bool, error) {
	var p plan.Plan
	if e := authorized(); e != nil {
		return p, false, e
	}
	unlock, e := state.Lock()
	if e != nil {
		return p, false, e
	}
	defer unlock()
	if e = state.PrivateDir(plans); e != nil {
		return p, false, e
	}
	journal, _, e := loadJournal(ctx, "")
	if e != nil {
		return p, false, e
	}
	p, op, e := build(ctx, time.Now(), r, "", version)
	if e != nil {
		return p, false, e
	}
	if ctx.Err() != nil {
		return p, false, ctx.Err()
	}
	if interactive && len(p.Impact.Result()) != 0 {
		return p, false, nil
	}
	saved := operationsByScope(journal).bind(p)
	p = saved.Plan
	// Keep a second, independently exportable copy of the exact review
	// before showing the decision. Never derive it from a later journal.
	if r.Action == "update" && r.Target == "cli" {
		const reviews = state.Home + "/cli-recovery"
		if e = state.PrivateDir(reviews); e != nil {
			return p, false, errors.New("Cannot prepare offline recovery. Check the private recovery directory before updating.")
		}
		// Keep v2 reviews out of the original helper's *.json export.
		// It must still check an earlier update until migration is approved.
		suffix := ".json"
		if p.SchemaVersion == 2 {
			suffix = ".v2"
		}
		if e = state.WriteJSON(reviews+"/"+p.ID+suffix, p); e != nil {
			return p, false, errors.New("Cannot save the recovery review. Check private storage before updating.")
		}
	}
	if removing, ok := op.inputs.(*retirement); ok && removing.Change.Target == "purge" {
		if e = removalInventory(p, removing.Change).save(); e != nil {
			return p, false, e
		}
	}
	if e = state.WriteJSON(plans+"/"+p.ID+".json", saved); e != nil {
		return p, false, e
	}
	return p, interactive && op.checkRoutineUpdate(ctx, p) == nil, nil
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
	RecoveryToolChanged bool                 `json:"-"`
	NoChangesNeeded     bool                 `json:"-"`
	Catalogs            []string             `json:"-"`
	Application         *catalog.Preparation `json:"-"`
	Bootstrap           base.FollowUp        `json:"-"`
	Recovery            recovery.FollowUp    `json:"-"`
	Egress              egress.FollowUp      `json:"-"`
	Components          []maintenance.Result `json:"components,omitempty"`
	Retirement          *retire.Record       `json:"retirement,omitempty"`
}

func (r Receipt) cliStep() string {
	switch {
	case r.Action == "update" && r.Target == "cli":
		return "rename"
	case r.Action == "uninstall" && (r.Target == "cli" || r.Target == "all" && r.Retirement != nil):
		return "unlink"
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
	detail        string
	preparedCLI   bool
	cause         error
}

func (e *ApplyError) Unwrap() error { return e.cause }

const beforeReplacement = "CLI replacement did not start. The recovery tool or its records may have changed."

func (e *ApplyError) Error() string {
	step := e.step
	if step == "" {
		step = "Apply stopped"
	}
	if e.preparedCLI && !e.Dispatched {
		return fmt.Sprintf("%s. %s Check offline recovery on %s. Do not replay.", step, beforeReplacement, e.Host)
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

// Detail is the safe, human-facing result of a stopped operation. A CLI
// replacement or removal may need an independent check. Let the caller
// choose the right one without printing the journal advice twice.
func (e *ApplyError) Detail() string {
	detail := e.detail
	if detail == "" {
		detail = e.step
	}
	if e.preparedCLI && !e.Dispatched {
		if e.StoppedBefore == "dispatch" {
			return beforeReplacement
		}
		return strings.TrimSuffix(detail, ".") + ". " + beforeReplacement
	}
	if reason := stopExplanation(e.StoppedBefore); reason != "" {
		if e.StoppedBefore == "dispatch" {
			return strings.TrimSpace(reason + " " + e.detail)
		}
		if detail == "" || detail == "The host may have changed" && e.StoppedBefore == "rename" {
			return reason
		}
		return strings.TrimSuffix(detail, ".") + ". " + reason
	}
	if !e.Dispatched {
		return strings.TrimSuffix(detail, ".") + ". No host action started."
	}
	if detail == "" {
		return "The host may have changed."
	}
	return detail
}

func applyFailure(r Receipt, err error) *ApplyError {
	step := "Apply failed during " + r.Action
	detail := "The host may have changed"
	switch {
	case r.StoppedBefore == "dispatch":
		step, detail = "Interrupted before dispatch", ""
	case errors.Is(err, context.Canceled):
		step = "Interrupted during " + r.Action
		detail = "Interrupted. The host may have changed"
	case errors.Is(err, context.DeadlineExceeded):
		step = "Timed out during " + r.Action
		detail = "Timed out. The host may have changed"
	default:
		if message, ok := errors.AsType[progress.Failure](err); ok {
			detail = message.Error()
			step += ". " + detail
			// Preserve the complete failure for scripts. During a final
			// dependency check, one caller can appear in several locations.
			if blocked, ok := errors.AsType[*cliupdate.WorkBlockers](err); ok && blocked.Error() == detail {
				detail = strings.Join(cliupdate.DistinctFindings(blocked.Reasons), ". ")
			}
		} else if r.Action == "prepare" {
			detail = "Preserve existing credentials, volumes and any private files"
			step += ". " + detail
		}
	}
	if r.Target == "all" && r.StoppedBefore == "unlink" {
		step = retainedAfterRetirement + " " + step
		detail = retainedAfterRetirement + " " + detail
	}
	return &ApplyError{Host: r.Host, Dispatched: r.StoppedBefore != "dispatch", StoppedBefore: r.StoppedBefore, step: step, detail: detail, preparedCLI: r.Action == "update" && r.Target == "cli", cause: err}
}

// Recheck reloads the exact plan selected for resumption. Reading work or
// its evidence never calls this function. Rechecking may contact the original
// services and verify downloads but never stages, consumes or renews a plan.
func Recheck(ctx context.Context, id, version string) (plan.Plan, error) {
	var p plan.Plan
	if err := authorized(); err != nil {
		return p, err
	}
	if !plan.ValidID.MatchString(id) {
		return p, errors.New("Expected the full 64-character plan ID.")
	}
	var checkErr error
	if err := state.ReadLocked(func() {
		p, _, checkErr = revalidate(ctx, id, version)
	}); err != nil {
		return plan.Plan{}, err
	}
	return p, checkErr
}

// Both callers hold the host lock. Apply always rebuilds under its own
// exclusive lock after the operator's decision, even after a recent check.
func revalidate(ctx context.Context, id, version string) (plan.Plan, operation, error) {
	b, e := state.Read(plans + "/" + id + ".json")
	var p plan.Plan
	if e != nil || json.Unmarshal(b, &p) != nil {
		return p, operation{}, ErrUnreadableReview
	}
	if _, e = os.Lstat(plans + "/" + id + ".used"); !errors.Is(e, os.ErrNotExist) {
		return p, operation{}, ErrUsedReview
	}
	// A missing marker never erases evidence of an earlier attempt.
	journal, _, err := loadJournal(ctx, "")
	if err != nil {
		return p, operation{}, err
	}
	if _, used := journal[id]; used {
		return p, operation{}, ErrJournalReview
	}
	if _, e = os.Lstat(discarded(id)); !errors.Is(e, os.ErrNotExist) {
		return p, operation{}, errors.New("This review was discarded or its status cannot be confirmed. Check work on the original host.")
	}
	if e = p.Verify(time.Now(), id, p); e != nil {
		return p, operation{}, e
	}
	if p.SchemaVersion != 2 {
		return p, operation{}, fmt.Errorf("An earlier CLI saved this review. %w", plan.ErrChanged)
	}
	operations := operationsByScope(journal)
	if p.History != operations.history(p.Request.Action, p.Request.Target) {
		return p, operation{}, errors.New("Another operation superseded this review. Check the host and operation history before proceeding.")
	}
	if !p.Request.ChangesCLI() && p.Request.Action != "uninstall" {
		progress.Report(ctx, "Checking for changes on "+p.Host+" since the review")
	}
	fresh, op, e := build(ctx, p.Created, p.Request, id, version)
	if e != nil {
		return p, operation{}, e
	}
	fresh = operations.bind(fresh).Plan
	approvedAt := time.Now().UTC()
	if e = p.Verify(approvedAt, id, fresh); e != nil {
		if c, ok := op.inputs.(*replacement); ok && errors.Is(e, plan.ErrChanged) &&
			p.Host == fresh.Host && p.History == fresh.History && plan.Digest(p.Request) == plan.Digest(fresh.Request) {
			switch {
			case c.unconfirmed:
				return p, operation{}, errors.New("Earlier work is unconfirmed. Check offline recovery and saved work on this host before updating.")
			case c.AddsRecoveryTool(p.Impact):
				return p, operation{}, fmt.Errorf("This update now needs to install or replace stacksmith-recover. %w", plan.ErrChanged)
			case len(c.Affected) > 0 && p.Impact.Recovery != fresh.Impact.Recovery && slices.Equal(p.Impact.Changes, fresh.Impact.Changes):
				return p, operation{}, errOtherSavedWork
			}
		}
		return p, operation{}, e
	}
	// Both resume and apply need the independent inventory. Don't offer
	// an erasure decision if the evidence would disappear with the host.
	if removing, ok := op.inputs.(*retirement); ok && removing.Change.Target == "purge" {
		if e = removalInventory(fresh, removing.Change).check(nil); e != nil {
			return p, operation{}, e
		}
	}
	if ctx.Err() != nil {
		return p, operation{}, ctx.Err()
	}
	// The saved and rebuilt documents match in full. Use the local
	// planner's display text for a resumed decision, just as on first use.
	return fresh, op, nil
}

// Apply runs an exact, explicitly authorized ID. An immediate stable update
// has the narrower authority of the originating request. Recheck that limit
// under the lock before even preparing recovery.
func Apply(ctx context.Context, id, version string, requestedUpdate bool) (Receipt, error) {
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
	var results []maintenance.Result
	ctx = maintenance.WithResults(ctx, func(components []maintenance.Result) {
		results = slices.Clone(components)
	})
	p, op, e := revalidate(ctx, id, version)
	if e != nil {
		return rec, e
	}
	if requestedUpdate {
		if err := op.checkRoutineUpdate(ctx, p); err != nil {
			return rec, err
		}
	}
	if e = checkErasure(ctx, p); e != nil {
		return rec, e
	}
	entered, bindingErr := base.FirstPasswordFor(ctx, p)
	if bindingErr != nil {
		return Receipt{}, bindingErr
	}
	change, replacing := op.inputs.(*replacement)
	if replacing {
		if e = change.PrepareRecovery(ctx, p.ID); e != nil {
			return rec, e
		}
	}
	approvedAt := time.Now().UTC()
	if !p.Current(approvedAt) {
		if replacing {
			return rec, fmt.Errorf("%w Check the host clock and offline recovery before continuing.", cliupdate.ErrRecoverySetup)
		}
		return rec, errors.New("Cannot confirm the host clock. Check it before continuing.")
	}
	rec = Receipt{SchemaVersion: 1, ID: id, Action: p.Request.Action, Target: p.Request.Target, Host: p.Host, Status: "started", Time: approvedAt, Catalogs: p.Request.Catalogs}
	rec.NoChangesNeeded = len(p.Impact.Result()) != 0
	if c, ok := op.inputs.(base.Change); ok {
		rec.Bootstrap = c.FollowUp()
		rec.Bootstrap.PasswordEntered = entered
	}
	if app, ok := op.inputs.(catalog.Preparation); ok {
		rec.Application = &app
	}
	if replacing {
		rec.Tag, rec.Commit, rec.Previous = change.Tag, change.Commit, change.Previous()
		rec.RecoveryToolChanged = change.InstallsRecoveryTool()
	}
	removing, _ := op.inputs.(*retirement)
	if removing != nil {
		rec.Retirement = &removing.Change.Record
	}
	erasing := removing != nil && removing.Change.Target == "purge"
	if e = state.WriteJSON(plans+"/"+id+".used", rec); e != nil {
		return rec, &ApplyError{Host: rec.Host, step: "Could not confirm that this review was marked as used", preparedCLI: replacing, cause: e}
	}
	if e = state.Audit(rec); e != nil {
		return rec, &ApplyError{Host: rec.Host, step: "Could not confirm the journal start", preparedCLI: replacing, cause: e}
	}
	if erasing {
		if e = rec.recordErasure(nil); e != nil {
			return rec, &ApplyError{Host: rec.Host, step: "Could not save the independent start record", cause: e}
		}
	}
	started := rec
	err := rec.dispatch(ctx, op.run)
	rec.Components = results
	if err == nil && erasing && removalInventory(p, removing.Change).check(&started) != nil {
		// Service retirement can take time. Never erase the local evidence
		// if the independent inventory or start record changed meanwhile.
		rec.Status = "failed"
		err = progress.Failure("CLI and reviewed data removed. The independent removal record changed. Stopped before clearing local history")
	}
	if err == nil && erasing {
		// Never recreate erased history or claim completion in a journal
		// whose removal has not yet succeeded. Return the receipt directly.
		start, e := json.Marshal(started)
		if e == nil {
			e = removing.Change.Finish(ctx, id, removing.History.JournalDigest, start)
		}
		rec.Time = time.Now().UTC()
		if e != nil {
			rec.Status = "failed"
			failure := &ApplyError{Host: rec.Host, Dispatched: true, step: "CLI removed but erasure of local history is unconfirmed. Compare the remaining files with your private review", cause: e}
			failure.withRecordError(rec.recordErasure(failure))
			return rec, failure
		}
		if e = rec.recordErasure(nil); e != nil {
			return rec, &ApplyError{Host: rec.Host, Dispatched: true, step: "Erasure finished but the independent receipt could not be confirmed", cause: e}
		}
		return rec, nil
	}
	var recordErr error
	if erasing {
		// A failed removal can leave the CLI unavailable even with a journal.
		// Preserve both results without masking the first failed step.
		recordErr = rec.recordErasure(applyFailure(rec, err))
	}
	if e = state.Audit(rec); e != nil {
		step := "Could not confirm the final " + rec.Status + " receipt"
		if err != nil {
			step = applyFailure(rec, err).step + ". " + step
		}
		// Without a confirmed final receipt the history still needs review.
		failure := &ApplyError{Host: rec.Host, Dispatched: rec.StoppedBefore != "dispatch", preparedCLI: replacing, step: step, cause: errors.Join(err, e)}
		failure.withRecordError(recordErr)
		return rec, failure
	}
	if err != nil {
		failure := applyFailure(rec, err)
		failure.withRecordError(recordErr)
		return rec, failure
	}
	switch c := op.inputs.(type) {
	case *recovery.Change:
		rec.Recovery = c.FollowUp
	case egress.Change:
		rec.Egress = c.FollowUp()
	}
	return rec, nil
}
