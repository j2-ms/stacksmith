package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/rollout"
	"github.com/j2-ms/stacksmith/internal/state"
)

// Review is part of the new removal plan only. Never invent a terminal
// receipt for the old operation or make its approval reusable.
type removalHistory struct {
	JournalDigest []byte
	Reviewed      map[string]Receipt
}

type RemovalReport struct {
	SchemaVersion int    `json:"schemaVersion"`
	Host          string `json:"host"`
	State         string `json:"state"`
	cliupdate.RemovalChecks
	LocalChecksPassed bool     `json:"localChecksPassed"`
	ExternalReview    []string `json:"externalReview"`
}

// RemovalReadiness is a snapshot. No operation lock, plan or journal is
// created. Preview and apply must always recheck under the host lock.
func RemovalReadiness(ctx context.Context) (RemovalReport, error) {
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
		report.RemovalChecks = h.blockers("", nil)
		checkRollout(&report.RemovalChecks)
	})
	if err != nil {
		report.State = "unavailable"
		report.Blockers = []string{}
		report.Unavailable = []string{stateProblem(err)}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	report.Blockers = append(report.Blockers, dependencies.Blockers...)
	report.Unavailable = append(report.Unavailable, dependencies.Unavailable...)
	if _, err := machineIdentity(); err != nil {
		report.Unavailable = append(report.Unavailable, "machine identity unavailable. Check /etc/machine-id")
	}
	report.LocalChecksPassed = report.Clear()
	return report, ctx.Err()
}

// Called under the same host lock at preview and again before consuming the
// removal plan. Bind approval to the exact journal and reviewed markers.
func checkRetirement(ctx context.Context, current, host string, ids []string) (removalHistory, error) {
	h := inspectHistory(ctx, host, "")
	approval := removalHistory{JournalDigest: h.digest, Reviewed: make(map[string]Receipt)}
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
			return approval, errors.New("cannot reconcile this ID. Check the local saved plan, consumed marker and operation journal")
		}
		approval.Reviewed[id] = marker
	}
	checks := h.blockers(current, approval.Reviewed)
	checkRollout(&checks)
	return approval, checks.Err()
}

func (h history) blockers(current string, reviewed map[string]Receipt) cliupdate.RemovalChecks {
	checks := cliupdate.RemovalChecks{Blockers: []string{}, Unavailable: h.Unavailable}
	for _, item := range h.Items {
		switch item.Status {
		case "unused":
			if item.ID != current {
				checks.Blockers = append(checks.Blockers, fmt.Sprintf("pending plan %s expires at %s. Finish approved work or wait for expiry", item.ID, item.Expires.Format(time.RFC3339)))
			}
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

func checkRollout(checks *cliupdate.RemovalChecks) {
	data, err := state.Read(state.Home + "/rollout.json")
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var r rollout.Progress
	switch {
	case err != nil || json.Unmarshal(data, &r) != nil || !r.ValidSaved():
		checks.Unavailable = append(checks.Unavailable, "Cannot read rollout progress. Check rollout status before continuing")
	case r.Status != "complete" || r.Pending != "" || len(r.Batch) > 0 || r.Approval != "":
		checks.Blockers = append(checks.Blockers, "Unfinished rollout. Check rollout status and finish recovery before continuing")
	}
}
