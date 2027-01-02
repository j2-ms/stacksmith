package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/rollout"
	"github.com/j2-ms/stacksmith/internal/state"
)

var ErrReconciliation = errors.New("cannot reconcile this ID. Check the local saved plan, consumed marker and operation journal")

// Review is part of the new removal plan only. Never invent a terminal
// receipt for the old operation or make its approval reusable.
type removalHistory struct {
	JournalDigest []byte
	Reviewed      map[string]Receipt
	work          WorkReport
}

// Include the exact interrupted operations in both the evidence and the
// decision. Removing the CLI never resolves an earlier uncertain outcome.
func (h removalHistory) reconciliation(impact plan.Impact, ids []string) plan.Impact {
	lines := impact.Review()
	if len(ids) == 0 {
		return impact
	}
	impact.Verification = append(impact.Verification, "Approval confirms independent reconciliation for this removal only. Earlier outcomes remain unconfirmed in the journal.")
	if len(lines) != 0 {
		lines = append(lines, "Check first: Confirm the outcome of each interruption independently. Removal leaves the journal unconfirmed.")
	}
	for _, id := range ids {
		marker := h.Reviewed[id]
		summary := fmt.Sprintf("Interrupted %s %s on %s at %s", marker.Action, marker.Target, marker.Host, marker.Time.Format(time.RFC3339))
		impact.Verification = append(impact.Verification, summary, id)
		if len(lines) != 0 {
			lines = append(lines, summary, id)
		}
	}
	if len(lines) == 0 {
		return impact
	}
	return impact.WithReview(lines...)
}

type RemovalReport struct {
	SchemaVersion int    `json:"schemaVersion"`
	Host          string `json:"host"`
	State         string `json:"state"`
	cliupdate.RemovalChecks
	LocalChecksPassed bool     `json:"localChecksPassed"`
	ExternalReview    []string `json:"externalReview"`

	// Navigation only. The public report checks CLI-only removal.
	AllBlocked  bool     `json:"-"`
	ServiceJobs []string `json:"-"`
}

// RemovalReadiness is a snapshot. No operation lock, plan or journal is
// created. Preview and apply must always recheck under the host lock.
func RemovalReadiness(ctx context.Context, human bool) (RemovalReport, error) {
	var report RemovalReport
	host, err := localOperator()
	if err != nil {
		return report, err
	}
	report = RemovalReport{SchemaVersion: 1, Host: host, ExternalReview: []string{
		"Hand off SSH and fleet callers, external jobs and custom services that use this CLI.",
	}}
	// A writer may stage work during slow service probes. Take the private
	// snapshot last, without holding the operation lock during those probes.
	progress.Report(ctx, "Checking the installed CLI, service dependencies and maintenance")
	_, dependencies := cliupdate.CheckRemoval(ctx)
	if err := ctx.Err(); err != nil {
		return report, err
	}
	progress.Report(ctx, "Checking saved work and rollout progress")
	err = state.ReadLocked(func() {
		h := inspectHistory(ctx, host, "")
		report.State = h.State
		report.RemovalChecks = h.blockers(nil)
		checkRollout(&report.RemovalChecks, state.Read)
	})
	if err != nil {
		report.State = "unavailable"
		report.Blockers = []string{}
		report.Unavailable = []string{stateProblem(err)}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	// All scopes require the same saved work, rollout and machine checks.
	report.ServicesBlocked = !report.Clear() || dependencies.ServicesBlocked
	report.Blockers = append(report.Blockers, dependencies.Blockers...)
	report.Unavailable = append(report.Unavailable, dependencies.Unavailable...)
	if _, err := machineIdentity(); err != nil {
		report.ServicesBlocked = true
		report.Unavailable = append(report.Unavailable, "machine identity unavailable. Check /etc/machine-id")
	}
	report.LocalChecksPassed = report.Clear()
	// The filter and observer can be retired with their owner. Independent
	// jobs can instead require the CLI, services or both. Use the same
	// scope checks as retirement, without reading job contents into the UI.
	if human && !report.ServicesBlocked && !cliupdate.CheckJobs(true, true).Clear() {
		report.AllBlocked = true
		jobs := cliupdate.CheckJobs(false, true)
		report.ServicesBlocked = !jobs.Clear()
		report.ServiceJobs = slices.Concat(jobs.Blockers, jobs.Unavailable)
	}
	return report, ctx.Err()
}

// Called under the same host lock at preview and again before consuming the
// removal plan. Bind approval to the exact journal and reviewed markers.
func checkRetirement(ctx context.Context, current, host string, ids []string) (removalHistory, error) {
	h := inspectHistory(ctx, host, "")
	approval := removalHistory{JournalDigest: h.digest, Reviewed: make(map[string]Receipt), work: h.WorkReport}
	if err := ctx.Err(); err != nil {
		return approval, err
	}
	if h.State != "present" {
		return approval, errors.New(stateUnavailable)
	}
	for _, id := range ids {
		if _, seen := approval.Reviewed[id]; seen || id == current {
			return approval, errors.New("supply each interrupted plan ID exactly once")
		}
		marker, ok := h.interrupted[id]
		if !ok || marker.Host != host {
			return approval, ErrReconciliation
		}
		approval.Reviewed[id] = marker
	}
	checks := h.blockers(approval.Reviewed)
	checkRollout(&checks, state.Read)
	return approval, workBlockers(checks)
}

// WorkBlockers keeps the individual findings available to the local
// renderer. The joined diagnostic and its error chain stay intact for
// scripts and callers that don't display the individual checks.
type WorkBlockers struct {
	Reasons []string
	Cause   error
}

func (e *WorkBlockers) Error() string { return e.Cause.Error() }
func (e *WorkBlockers) Unwrap() error { return e.Cause }

func workBlockers(checks cliupdate.RemovalChecks) error {
	if checks.Clear() {
		return nil
	}
	return &WorkBlockers{Reasons: slices.Concat(checks.Blockers, checks.Unavailable), Cause: checks.Err()}
}

// CLI-only removal checks the installation even when saved work blocks
// every scope. Keep those dependencies visible alongside the rollout.
func removalErrors(history, installation error) error {
	err := errors.Join(history, installation)
	if blocked, ok := history.(*WorkBlockers); ok && installation != nil {
		if issue, ok := errors.AsType[progress.Failure](installation); ok {
			return &WorkBlockers{Reasons: append(blocked.Reasons, issue.Error()), Cause: err}
		}
	}
	return err
}

// These findings are also part of the v1 JSON removal report.
const (
	OpenAgentReview          = "An Agent rollout is open on this host. Check rollout status with the coordinator first. After the batch is withdrawn, check work --verbose and use work discard ID for each unused Agent review"
	UnreadableRollout        = "cannot read rollout progress. Check rollout status on the coordinator before continuing"
	RolloutBetweenBatches    = "unfinished rollout. Check rollout status on the coordinator. Continue the rollout or stop between verified batches with rollout discard:ID"
	RolloutAwaitingApproval  = "unfinished rollout. Check rollout status on the coordinator. Finish the rollout or withdraw the unused batch with rollout discard:ID"
	RolloutNeedsVerification = "unfinished rollout. Check rollout status and resolve any pending verification on the coordinator before continuing"
)

func (item WorkItem) agentRollout() bool {
	return item.Action == "maintenance" && strings.HasPrefix(item.Target, "agent-v")
}

// A coordinator may still be relying on a local Agent review. Unlike an
// ordinary unused preview it needs an explicit handoff before retirement.
func (h history) rolloutChecks() cliupdate.RemovalChecks {
	checks := cliupdate.RemovalChecks{Blockers: []string{}, Unavailable: h.Unavailable}
	for _, item := range h.Items {
		if item.Status == "unused" && item.agentRollout() {
			checks.Blockers = append(checks.Blockers, OpenAgentReview)
			break
		}
	}
	return checks
}

func (h history) blockers(reviewed map[string]Receipt) cliupdate.RemovalChecks {
	checks := h.rolloutChecks()
	for _, item := range h.Items {
		switch item.Status {
		case "uncertain":
			if _, ok := reviewed[item.ID]; ok {
				continue
			}
			if _, ok := h.interrupted[item.ID]; ok {
				checks.Blockers = append(checks.Blockers, "operation outcome uncertain for plan "+item.ID+" on this host. Inspect the saved plan and journal before removal")
			} else {
				checks.Unavailable = append(checks.Unavailable, "cannot establish the outcome for plan "+item.ID+" on this host. "+item.Explanation)
			}
		}
	}
	return checks
}

func checkRollout(checks *cliupdate.RemovalChecks, read func(string) ([]byte, error)) {
	data, err := read(state.Home + "/rollout.json")
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var r rollout.Progress
	switch {
	case err != nil || json.Unmarshal(data, &r) != nil || !r.ValidSaved():
		checks.Unavailable = append(checks.Unavailable, UnreadableRollout)
	case r.Status == "verified" && r.Pending == "" && r.Approval == "":
		checks.Blockers = append(checks.Blockers, RolloutBetweenBatches)
	case r.Status == "approval-required" && r.Pending == "":
		checks.Blockers = append(checks.Blockers, RolloutAwaitingApproval)
	case r.Status != "complete" && r.Status != "discarded" || r.Pending != "" || len(r.Batch) > 0 || r.Approval != "":
		checks.Blockers = append(checks.Blockers, RolloutNeedsVerification)
	}
}
