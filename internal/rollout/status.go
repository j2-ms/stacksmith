package rollout

import (
	"slices"
	"time"

	"github.com/j2-ms/stacksmith/internal/plan"
)

const invalidVerified = "Cannot confirm the verified Agents. Check the saved rollout and host journals before acting."

// ReviewError directs the operator back to saved coordinator progress.
// Reading that record never contacts an Agent or retries an approval.
type ReviewError string

func (e ReviewError) Error() string { return string(e) }

// ValidSaved recognizes the persisted v1 format. A status projection may
// suppress an approval ID and must never stand in for the saved record.
func (p Progress) ValidSaved() bool {
	if (p.Status == "complete" || p.Status == "discarded") && (p.Pending != "" || len(p.Batch) > 0 || p.Approval != "") {
		return false
	}
	return p.SchemaVersion == 1 && p.Scope == "" && !p.Expired && !p.ReviewChanged && p.Advice == "" && p.Discard == "" &&
		slices.Contains([]string{"approval-required", "verification-required", "verified", "complete", "discarded"}, p.Status)
}

// savedStatus projects the saved record onto the operator's current choices.
// Never reuse a saved next command, fetch the API key or contact the hosts.
func (c coordinator) savedStatus(p Progress) Progress {
	if p.Status == "" {
		return Progress{SchemaVersion: 1, Status: "idle", Next: "rollout start:<hostname>"}
	}
	now := c.now()
	switch {
	case c.inv.SchemaVersion != 1 || c.config.validate() != nil || !plan.ValidID.MatchString(p.Binding):
		p.Scope = "unknown"
	case p.Binding != c.binding():
		p.Scope = "mismatch"
	default:
		p.Scope = "matched"
	}
	p.Expired = p.batchExpired(now)
	p.ReviewChanged = p.Status == "approval-required" && p.Executable != c.executable
	action, advice := p.Guidance(now)
	p.Advice = advice
	p.Next = ""
	if action != "" {
		p.Next = "rollout " + action
	}
	// An operator can stop between batches or withdraw a stale review.
	// Neither case should publish an ID that can approve a change.
	if action == "next" && p.canDiscard() {
		p.Discard = "rollout discard:" + p.discardID()
	}
	if action != "approve:"+p.Approval {
		p.Approval = ""
	}
	return p
}

func (p Progress) batchExpired(now time.Time) bool {
	return p.Status == "approval-required" && p.Pending == "" &&
		slices.ContainsFunc(p.Batch, func(b batchPlan) bool { return !b.Expires.IsZero() && !now.Before(b.Expires) })
}

func (p Progress) canResume() bool {
	return p.Status == "verification-required" && p.Pending != "" && len(p.Batch) > 0 && p.Batch[0].Host == p.Pending
}

// Guidance derives a safe action and its explanation from the same evidence
// for both output modes. Recheck expiry before displaying an approval.
func (p Progress) Guidance(now time.Time) (action, advice string) {
	switch p.Scope {
	case "unknown":
		return "", "Cannot check the saved scope. Check the selected inventory and protected /etc/stacksmith/rollout.json, then review status again."
	case "mismatch":
		return "", "Saved scope differs. Select the original inventory and check the protected endpoint settings before continuing."
	}
	if p.Pending != "" {
		if p.canResume() {
			return "resume", "Verify without replay"
		}
		return "", "Pending host and batch disagree. Check the saved rollout and host journals before continuing."
	}
	switch p.Status {
	case "approval-required":
		if p.ReviewChanged {
			return "next", "Coordinator changed. Stage a fresh batch for review"
		}
		if p.Expired || p.batchExpired(now) {
			return "next", "Expired. Stage for fresh review"
		}
		if len(p.Batch) == 0 || !plan.ValidID.MatchString(p.Approval) || p.Approval != p.approvalID() {
			return "", "Cannot confirm the batch approval ID. Stop and check the saved rollout."
		}
		return "approve:" + p.Approval, "Only after batch approval"
	case "verified":
		if !p.canDiscard() {
			return "", invalidVerified
		}
		return "next", "Stage the next batch for review"
	case "discarded":
		return "status", "Rollout stopped. Verified Agents remain in place. Check separate host reviews locally with work --verbose."
	case "complete":
		return "status", "Confirm the environments in Portainer."
	}
	return "", "Check the saved rollout and host journals before acting."
}

func (p Progress) approvalID() string {
	p.Discard = ""
	p.Approval, p.Next, p.Scope, p.Advice, p.Expired, p.ReviewChanged = "", "", "", "", false, false
	return plan.Digest(p)
}

func (p Progress) canDiscard() bool {
	if p.Pending != "" {
		return false
	}
	switch p.Status {
	case "approval-required":
		return len(p.Batch) > 0 && p.Approval == p.approvalID()
	case "verified":
		return p.Approval == "" && p.Canary != "" && len(p.Verified) > 0 && p.Verified[0].Host == p.Canary
	}
	return false
}

func (p Progress) discardID() string {
	// Between batches Approval is empty. Bind the decision to the exact
	// verified progress and remaining host reviews. For an open batch this
	// is the same digest as its existing withdrawal ID.
	return plan.Digest("discard:" + p.approvalID())
}
