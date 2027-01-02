package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

var (
	ErrWorkID       = errors.New("use work, work removal or work with a full 64-character plan ID")
	ErrWorkNotFound = errors.New("no record for that ID on this host. Use work to list saved plans")
)

// WorkReport is private to an authorized local operator. Never include it
// in discovery, health feeds or fleet responses.
type WorkReport struct {
	SchemaVersion int        `json:"schemaVersion"`
	Host          string     `json:"host"`
	State         string     `json:"state"`
	Items         []WorkItem `json:"items"`
	Omitted       int        `json:"omitted,omitempty"`
	Unavailable   []string   `json:"unavailable"`
	// A single-record lookup can see gaps elsewhere in the journal or
	// directory. Keep advice conservative without changing that ID's status.
	OtherWorkIncomplete bool `json:"-"`
}

type WorkItem struct {
	// Only a matching local descriptor can tell us whether the original
	// preparation called for files or just Portainer inputs.
	MatchedCatalog *catalog.Preparation `json:"-"`
	// Keep the full selection available to the authorized local picker.
	// The v1 summary never exports private file names or release pins.
	customConfig  bool
	noChange      bool
	history       string
	finalOrder    int                  // Journal position, independent of the host clock.
	Source        plan.Request         `json:"-"`
	Recovery      *recovery.Evidence   `json:"-"`
	ID            string               `json:"id"`
	Status        string               `json:"status"`
	Host          string               `json:"host,omitempty"`
	Action        string               `json:"action,omitempty"`
	Target        string               `json:"target,omitempty"`
	Created       time.Time            `json:"created,omitzero"`
	Expires       time.Time            `json:"expires,omitzero"`
	Marker        string               `json:"marker"`
	Journal       string               `json:"journal"`
	Started       time.Time            `json:"started,omitzero"`
	Finished      time.Time            `json:"finished,omitzero"`
	StoppedBefore string               `json:"stoppedBefore,omitempty"`
	Explanation   string               `json:"explanation,omitempty"`
	Config        string               `json:"config,omitempty"`
	Catalogs      []string             `json:"catalogs,omitempty"`
	Impact        *plan.Impact         `json:"impact,omitempty"`
	Components    []maintenance.Result `json:"components,omitempty"`

	// Distinguish saved CLI versions in the local picker without changing
	// the v1 work report or treating the saved choice as approval.
	Tag             string `json:"-"`
	Candidate       bool   `json:"-"`
	PublishedStable bool   `json:"-"`
}

// Checked identifies a past local observation. A later operation can
// supersede the review without erasing what was checked. Only apply
// consumes a review. Keep both statuses unchanged in v1 JSON.
func (item WorkItem) Checked(host string) bool {
	return item.noChange && (item.Status == "unused" || item.Status == "superseded") && host != "" && item.Host == host
}

// FailedOperation is the v1 fallback when the final receipt gives no more
// specific reason. A local file check can give the operator a better next step.
const FailedOperation = "A failed operation may have changed the host. Check the result before further action."

func (r WorkReport) Incomplete() bool {
	return len(r.Unavailable) > 0 || slices.ContainsFunc(r.Items, func(item WorkItem) bool { return item.Status == "uncertain" })
}

func localOperator() (string, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return "", errors.New("Stacksmith needs administrator access on this Linux host to read private work. Ask an administrator to check the saved records.")
	}
	return discovery.LocalHostname()
}

// Work reads a specific plan's impact only on request. By default list all
// unfinished work and the most recent ten completed or expired items.
// Only the human detail view requests local catalogue and recovery checks.
func Work(ctx context.Context, id string, all, checkEvidence bool) (WorkReport, error) {
	var report WorkReport
	if id != "" && !plan.ValidID.MatchString(id) {
		return report, ErrWorkID
	}
	host, err := localOperator()
	if err != nil {
		return report, err
	}
	phase := "Checking earlier tasks on " + host
	if id != "" {
		phase = "Reading the saved record on " + host
	}
	// Opening a record is itself the requested action. Even in verbose
	// mode, name it only if the local read takes time.
	done := progress.IfSlow(ctx, phase)
	var interrupted bool
	err = state.ReadLocked(func() {
		h := inspectHistory(ctx, host, id)
		report = h.WorkReport
		_, interrupted = h.interrupted[id]
		if checkEvidence && id != "" && len(report.Items) == 1 {
			report.Items[0].checkSource(host)
		}
	})
	done()
	if err != nil {
		return WorkReport{SchemaVersion: 1, Host: host, State: "unavailable", Items: []WorkItem{}, Unavailable: []string{stateProblem(err)}}, nil
	}
	// Reading a large staged archive can take time. Only check a selected
	// attempt, without holding the host lock or changing the journal result.
	if id != "" && len(report.Items) == 1 && report.Items[0].canCheckRecovery(host, interrupted, checkEvidence) {
		item := &report.Items[0]
		e := recovery.FindEvidence(ctx, host, id, item.Source, *item.Impact)
		item.Recovery = &e
	}
	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	if id != "" && len(report.Items) == 0 && len(report.Unavailable) == 0 {
		return report, ErrWorkNotFound
	}
	if !all {
		report.recent()
	}
	return report, nil
}

func (item WorkItem) canCheckRecovery(host string, interrupted, requested bool) bool {
	return requested && (item.Action == "backup" || item.Action == "restore" || item.Action == "recover") &&
		item.Host == host && item.Impact != nil && item.Marker == "present" && item.StoppedBefore == "" &&
		(item.Status == "applied" || item.Status == "failed" || interrupted)
}

func (r *WorkReport) recent() {
	finished := 0
	r.Items = slices.DeleteFunc(r.Items, func(item WorkItem) bool {
		if item.Status == "unused" || item.Status == "uncertain" {
			return false
		}
		finished++
		if finished <= 10 {
			return false
		}
		r.Omitted++
		return true
	})
}

type history struct {
	WorkReport
	digest      []byte
	interrupted map[string]Receipt
}

const stateUnavailable = "private state is busy or unavailable. Check host activity and permissions"

func stateProblem(err error) string {
	if errors.Is(err, state.ErrUnsafeLock) {
		return state.ErrUnsafeLock.Error()
	}
	return stateUnavailable
}

// A detail lookup reads only the selected plan and markers. The directory
// and journal alone can still show why the full picker would refuse a task.
type workFiles struct{ plan, used, discarded bool }

func (f workFiles) incomplete(entry journalRecord) bool {
	if !f.plan || entry.conflict {
		return true
	}
	if !f.used {
		return entry.start != nil
	}
	return f.discarded || entry.final == nil
}

// Called under the host lock. Take the union of all three sources so
// orphaned markers or journal entries never disappear from the report.
func inspectHistory(ctx context.Context, host, requested string) history {
	h := history{
		WorkReport:  WorkReport{SchemaVersion: 1, Host: host, State: "present", Items: []WorkItem{}, Unavailable: []string{}},
		interrupted: make(map[string]Receipt),
	}
	if _, err := os.Lstat(state.Home); errors.Is(err, os.ErrNotExist) {
		h.State = "absent"
		return h
	}
	journal, digest, err := loadJournal(ctx, "")
	h.digest = digest
	journalKnown := err == nil
	if err != nil {
		h.Unavailable = append(h.Unavailable, err.Error())
	}
	ids := make(map[string]workFiles)
	operations := operationsByScope(journal)
	for id := range journal {
		ids[id] = workFiles{}
	}
	var files []os.DirEntry
	if err = state.CheckPrivateDir(plans); err == nil {
		files, err = os.ReadDir(plans)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.Unavailable = append(h.Unavailable, "cannot read the private plans directory. Check its owner and permissions")
		return h
	}
	for _, f := range files {
		name := f.Name()
		if strings.HasPrefix(name, ".pending-") {
			h.Unavailable = append(h.Unavailable, "unfinished plan write. Preserve it and inspect the operation journal")
			continue
		}
		suffix := path.Ext(name)
		id := strings.TrimSuffix(name, suffix)
		found := ids[id]
		switch suffix {
		case ".json":
			found.plan = true
		case ".used":
			found.used = true
		case ".discarded":
			found.discarded = true
		default:
			h.Unavailable = append(h.Unavailable, "unexpected entry in the plans directory. Check for renamed records")
			continue
		}
		if !plan.ValidID.MatchString(id) {
			h.Unavailable = append(h.Unavailable, "unrecognized plan or marker name. Inspect private plans")
			continue
		}
		ids[id] = found
	}
	now := time.Now()
	for id, found := range ids {
		if ctx.Err() != nil {
			break
		}
		if requested != "" && id != requested {
			if found.incomplete(journal[id]) {
				h.OtherWorkIncomplete = true
			}
			continue
		}
		item, interrupted := inspectItem(id, journal[id], journalKnown, now, requested != "", state.Read)
		operations.classify(&item)
		h.Items = append(h.Items, item)
		if interrupted != nil {
			h.interrupted[id] = *interrupted
		}
	}
	slices.SortFunc(h.Items, func(a, b WorkItem) int {
		if order := b.Created.Compare(a.Created); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return h
}

// A valid marker without a final receipt is the only kind of uncertain
// operation eligible for separate, independent removal reconciliation.
func inspectItem(id string, entry journalRecord, journalKnown bool, now time.Time, detail bool, read func(string) ([]byte, error)) (WorkItem, *Receipt) {
	item := WorkItem{ID: id, Status: "uncertain", Journal: "absent", Marker: "absent"}
	var saved savedReview
	raw, err := read(plans + "/" + id + ".json")
	planKnown := err == nil && json.Unmarshal(raw, &saved) == nil && saved.Matches(id) &&
		saved.Request.Action != "" && saved.Host != "" && !saved.Created.IsZero()
	p := saved.Plan
	if planKnown {
		item.Host, item.Action, item.Target = p.Host, p.Request.Action, p.Request.Target
		item.Created, item.Expires = p.Created, p.Expires
		item.customConfig = p.Request.Config != ""
		item.Source, item.history = p.Request, p.History
		if item.Action == "update" && item.Target == "cli" {
			item.Tag, item.Candidate, item.PublishedStable = p.Request.Tag, p.Request.Candidate, p.Request.PublishedStable
		}
		if detail {
			item.Config, item.Catalogs = p.Request.Config, p.Request.Catalogs
			item.Impact = &p.Impact
		}
	}

	var marker Receipt
	raw, err = read(plans + "/" + id + ".used")
	if !errors.Is(err, os.ErrNotExist) {
		item.Marker = "invalid"
		if err == nil && json.Unmarshal(raw, &marker) == nil && marker.SchemaVersion == 1 &&
			marker.Status == "started" && marker.validComponents() && marker.StoppedBefore == "" && marker.ID == id && !marker.Time.IsZero() {
			item.Marker = "present"
			item.Started = marker.Time
		}
	}

	switch {
	case !journalKnown:
		item.Journal = "unavailable"
	case entry.conflict:
		item.Journal = "conflict"
	case entry.final != nil:
		item.Journal = entry.final.Status
		item.Finished = entry.final.Time
		item.finalOrder = entry.finalOrder
	case entry.start != nil:
		item.Journal = "started"
	}

	discard, discardErr := read(discarded(id))
	switch {
	case !planKnown:
		item.Explanation = "Saved plan missing, unreadable or inconsistent with its ID."
	case !journalKnown || entry.conflict:
		item.Explanation = "Journal incomplete or conflicting."
	case !errors.Is(discardErr, os.ErrNotExist):
		if discardErr != nil || string(discard) != id+"\n" || item.Marker != "absent" || entry.start != nil || p.SchemaVersion != 2 {
			item.Explanation = "The discard record is unreadable or conflicts with operation evidence."
		} else {
			item.Status = "discarded"
			item.Explanation = "Review discarded. No action started from it. Settings were kept."
		}
	case item.Marker == "absent" && entry.start == nil:
		switch {
		case now.Before(p.Created):
			item.Explanation = "Plan creation is in the future. Check the host clock."
		case p.Current(now):
			item.Status = "unused"
			item.noChange = saved.checked()
			item.Explanation = "Apply rechecks the host, executable and inputs. If any have changed, review a fresh plan."
		default:
			item.Status = "expired"
		}
	case item.Marker == "absent":
		item.Explanation = "Journal entry without a consumed marker."
	case item.Marker != "present" || !marker.matches(p):
		item.Explanation = "Consumed marker unreadable or inconsistent with the saved plan."
	case entry.start != nil && (!marker.sameOperation(*entry.start) || !marker.Time.Equal(entry.start.Time)):
		item.Explanation = "Consumed marker and journal start disagree."
	case entry.final == nil:
		item.Explanation = "Consumed marker without a final receipt."
		return item, &marker
	default:
		item.Status = entry.final.Status
		if detail {
			item.Components = entry.final.Components
		}
		if entry.final.StoppedBefore != "" {
			item.StoppedBefore = entry.final.StoppedBefore
			reason := stopExplanation(item.StoppedBefore)
			if item.Action == "update" && item.Target == "cli" && item.StoppedBefore == "dispatch" {
				reason = beforeReplacement
			}
			item.Explanation = reason + " Plan consumed. Do not replay."
			if item.retiredServices() {
				item.Explanation = retainedAfterRetirement + " " + item.Explanation
			}
		} else if item.Status == "failed" {
			item.Explanation = FailedOperation
		}
	}
	return item, nil
}

func (r Receipt) matches(p plan.Plan) bool {
	if p.Request.Action == "uninstall" && p.Request.Target != "cli" {
		if r.Retirement == nil || !r.Retirement.Matches(p) {
			return false
		}
	} else if r.Retirement != nil {
		return false
	}
	if r.Host != p.Host || r.Action != p.Request.Action || r.Target != p.Request.Target ||
		r.Tag != p.Request.Tag || r.Commit != p.Request.Commit || !p.Current(r.Time) {
		return false
	}
	if p.Request.Action == "update" && p.Request.Target == "cli" {
		digest, ok := strings.CutPrefix(r.Previous, "/usr/local/bin/stacksmith.previous-")
		return ok && plan.ValidID.MatchString(digest) && strings.HasSuffix(p.Impact.Recovery, " "+r.Previous)
	}
	return r.Previous == ""
}

// Compare only the local catalogue inputs on an authorized detail read.
// Do not probe Docker, run hooks or read the private handoff.
func (item *WorkItem) checkSource(host string) {
	item.MatchedCatalog = nil
	if host == "" || item.Host != host || item.Action != "prepare" || item.Status != "applied" ||
		item.Source.CatalogDigest == "" || len(item.Catalogs) == 0 {
		return
	}
	current, err := catalog.Describe(item.Catalogs, item.Target, ServiceBase)
	if err == nil && current.Entry.Digest == item.Source.CatalogDigest {
		item.MatchedCatalog = &current
	}
}
