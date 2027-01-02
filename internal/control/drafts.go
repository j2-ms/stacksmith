package control

import (
	"context"
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/state"
)

var ErrDiscardReview = errors.New("Only an unused review on this host can be discarded. Check the task and operation history.")

// Use actual operation starts, never wall-clock order or a list of previews.
// An installation can have several possible roles or settings under review.
// Starting the chosen one retires the competing reviews, even after rollback.
type scope struct{ action, target string }

func affected(action, target string) scope {
	switch {
	case action == "uninstall", action == "update" && target == "cli":
		return scope{} // removal and replacement retire every older review
	case action == "init", action == "join":
		return scope{"setup", ""}
	case action == "update", action == "upgrade", action == "maintenance":
		return scope{"maintenance", ""}
	case action == "restore", action == "recover":
		app, _, _ := strings.Cut(target, "@")
		return scope{"staging", app}
	}
	return scope{action, target}
}

type operations map[scope]string

func operationsByScope(journal map[string]journalRecord) operations {
	groups := map[scope]map[string]bool{}
	for id, record := range journal {
		key := scope{}
		if r := record.start; r != nil && !record.conflict {
			key = affected(r.Action, r.Target)
		}
		if groups[key] == nil {
			groups[key] = map[string]bool{}
		}
		groups[key][id] = true
	}
	out := operations{}
	for key, ids := range groups {
		out[key] = plan.Digest(ids)
	}
	return out
}

func (o operations) history(action, target string) string {
	global, local := o[scope{}], o[affected(action, target)]
	if global == "" && local == "" {
		return ""
	}
	return plan.Digest([2]string{global, local})
}

// Only an explicit local preview can save positive evidence that no change
// was needed. Keep it inside the same atomic private write, outside the
// public v2 document. Bind it to the fingerprint and thus to the plan ID.
// Adding this field to an ordinary plan cannot turn it into a past check.
type savedReview struct {
	plan.Plan
	NoChangeObservation string `json:"noChangeObservation,omitempty"`
}

func checkedFingerprint(observation string) string {
	return plan.Digest([2]string{"no change needed", observation})
}

func (o operations) bind(p plan.Plan) savedReview {
	var observation string
	if len(p.Impact.Result()) != 0 {
		observation = p.Fingerprint
		p.Fingerprint = checkedFingerprint(observation)
	}
	return savedReview{p.After(o.history(p.Request.Action, p.Request.Target)), observation}
}

// Only for an intact unused review. This describes the original observation,
// never the current host. It cannot authorize a change or supply a Result.
func (s savedReview) checked() bool {
	return s.SchemaVersion == 2 && plan.ValidID.MatchString(s.NoChangeObservation) &&
		s.Fingerprint == checkedFingerprint(s.NoChangeObservation) &&
		len(s.Impact.Changes) == 0 && len(s.Impact.Restarts) == 0 && !s.Impact.BackupRequired
}

func (o operations) classify(item *WorkItem) {
	if item.Status != "unused" {
		return
	}
	switch {
	case !item.Expires.IsZero():
		item.Status = "superseded"
		item.Explanation = "An earlier CLI saved this review. Check the original settings and review the task again."
	case item.history != o.history(item.Action, item.Target):
		item.Status = "superseded"
		item.Explanation = "Another operation superseded this review. Check the latest outcome before starting again."
	}
}

func discarded(id string) string { return plans + "/" + id + ".discarded" }

// Discard publishes a private, non-replacing record under the same lock
// as Apply. Keep the original review and settings. Never write a start
// marker, a completion receipt or anything that could obscure an attempt.
func Discard(ctx context.Context, id string) (WorkReport, error) {
	var report WorkReport
	if !plan.ValidID.MatchString(id) {
		return report, errors.New("Use work discard with the full ID from work --verbose.")
	}
	host, err := localOperator()
	if err != nil {
		return report, err
	}
	unlock, err := state.Lock()
	if err != nil {
		return report, err
	}
	defer unlock()
	report = inspectHistory(ctx, host, id).WorkReport
	if err := ctx.Err(); err != nil {
		return WorkReport{}, err
	}
	if report.Incomplete() || len(report.Items) != 1 || report.Items[0].Host != host || report.Items[0].Status != "unused" {
		return WorkReport{}, ErrDiscardReview
	}
	if err := state.WriteNew(discarded(id), []byte(id+"\n")); err != nil {
		return WorkReport{}, errors.New("Could not confirm the discard. Check the private record with work before continuing.")
	}
	return inspectHistory(ctx, host, id).WorkReport, ctx.Err()
}
