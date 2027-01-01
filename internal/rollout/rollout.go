// Package rollout serializes explicit, single-use approvals for agent-only
// upgrades. The server update and any local timer changes remain independent.
package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

type settings struct {
	Server    string         `json:"server"`
	Endpoints map[string]int `json:"endpoints"`
	BatchSize int            `json:"batchSize"`
}
type batchPlan struct {
	Host          string    `json:"host"`
	Endpoint      int       `json:"endpoint"`
	PreviousID    string    `json:"previousId"`
	PreviousImage string    `json:"previousImage"`
	PlanID        string    `json:"planId"`
	Expires       time.Time `json:"expires"`
}
type verified struct {
	Host        string    `json:"host"`
	ContainerID string    `json:"containerId"`
	PlanID      string    `json:"planId"`
	Checked     time.Time `json:"checked"`
}

// Progress is the saved, non-secret state of one rollout.
type Progress struct {
	SchemaVersion int         `json:"schemaVersion"`
	Executable    string      `json:"executable,omitempty"`
	Binding       string      `json:"binding"`
	Version       string      `json:"version"`
	Canary        string      `json:"canary"`
	Status        string      `json:"status"`
	Verified      []verified  `json:"verified"`
	Batch         []batchPlan `json:"batch"`
	Approval      string      `json:"approval,omitempty"`
	Pending       string      `json:"pending,omitempty"`
	Next          string      `json:"next"`
	Impact        string      `json:"impact"`

	// Only the read-only status view includes these fields. Keep them out of
	// saved progress and the v1 batch approval digest.
	Scope         string `json:"scope,omitempty"`
	ReviewChanged bool   `json:"reviewChanged,omitempty"`
	Expired       bool   `json:"expired,omitempty"`
	Advice        string `json:"advice,omitempty"`
	Discard       string `json:"discard,omitempty"`
}

type coordinator struct {
	executable string
	inv        fleet.Inventory
	config     settings
	now        func() time.Time
	remote     func(context.Context, fleet.Inventory, string, []string) ([]fleet.Result, error)
	status     func(context.Context) (string, error)
	check      func(context.Context, int, discovery.Container) error
	save       func(Progress) error
}

var version = regexp.MustCompile(`^[0-9]{1,8}[.][0-9]{1,8}[.][0-9]{1,8}$`)
var image = regexp.MustCompile(`^portainer/agent:[0-9]{1,8}[.][0-9]{1,8}[.][0-9]{1,8}$`)

func numbers(tag string) []int {
	parts := strings.Split(tag, ".")
	out := make([]int, len(parts))
	for i, part := range parts {
		out[i], _ = strconv.Atoi(part) // validated, at most eight digits
	}
	return out
}

func (cfg settings) validate() error {
	if cfg.BatchSize < 1 || cfg.BatchSize > 5 || len(cfg.Endpoints) == 0 {
		return errors.New("expected a v1 inventory, a named canary and batchSize from 1 to 5")
	}
	seen := map[int]bool{}
	for _, id := range cfg.Endpoints {
		if id <= 0 || seen[id] {
			return errors.New("each configured endpoint must map to one distinct agent-only inventory host")
		}
		seen[id] = true
	}
	return nil
}

func (c coordinator) validate() error {
	if err := c.config.validate(); err != nil {
		return err
	}
	if c.inv.SchemaVersion != 1 {
		return errors.New("expected a v1 inventory")
	}
	for name := range c.config.Endpoints {
		if c.inv.Hosts[name].Role != "agent" {
			return errors.New("each configured endpoint must map to one distinct agent-only inventory host")
		}
	}
	return nil
}

func (c coordinator) binding() string { return plan.Digest([]any{c.inv, c.config}) }

func (c coordinator) call(ctx context.Context, name string, args []string, out any) error {
	if name == "" || c.inv.Hosts[name].Role != "agent" || c.config.Endpoints[name] <= 0 {
		return errors.New("invalid rollout host")
	}
	rows, err := c.remote(ctx, c.inv, name, args)
	if err != nil || len(rows) != 1 || rows[0].Name != name || rows[0].Role != "agent" || rows[0].Error != "" ||
		(rows[0].Code != 0 && !(args[0] == "discover" && rows[0].Code == 2)) || json.Unmarshal(rows[0].Output, out) != nil {
		return fmt.Errorf("%s failed on %s; inspect host status and journal before continuing", args[0], name)
	}
	return nil
}

func (c coordinator) observe(ctx context.Context, name, target string) (discovery.Container, error) {
	var s discovery.Snapshot
	var a discovery.Container
	if err := c.call(ctx, name, []string{"discover"}, &s); err != nil {
		return a, err
	}
	m := s.Maintenance
	if s.SchemaVersion != 1 || !s.Docker || s.Host != name || s.Role != "agent" || s.OS != "linux" ||
		!m.Installed || !m.ConfigKnown || m.Core || len(m.Pending) != 0 || m.StatusURL != c.config.Server+"/api/status" ||
		!m.TimerKnown || m.Enabled || m.Active || m.PortainerAutoUpdate {
		return a, fmt.Errorf("ineligible %s: require exact host, trusted agent-only maintenance, no pending journal and no competing timer", name)
	}
	for _, issue := range s.Issues {
		if strings.HasPrefix(issue, "maintenance.") {
			return a, fmt.Errorf("maintenance discovery incomplete on %s", name)
		}
	}
	for _, x := range s.Containers {
		if x.Kind == "portainer" || x.Name == "portainer_agent__stacksmith_previous" {
			return a, fmt.Errorf("unexpected server or rollback container on %s", name)
		}
		if x.Kind != "agent" {
			continue
		}
		if a.ID != "" || !plan.ValidID.MatchString(x.ID) || x.Name != "portainer_agent" || x.State != "running" ||
			x.Project != "" || !image.MatchString(x.Image) || x.Health != "" && x.Health != "healthy" {
			return a, fmt.Errorf("unexpected or unhealthy agent on %s", name)
		}
		a = x
	}
	if a.ID == "" || target != "" && a.Image != "portainer/agent:"+target {
		return a, fmt.Errorf("agent on %s is not at the required version", name)
	}
	if err := c.check(ctx, c.config.Endpoints[name], a); err != nil {
		return a, fmt.Errorf("could not confirm authenticated Portainer access to the running agent on %s", name)
	}
	return a, nil
}

func (c coordinator) confirm(ctx context.Context, p Progress) error {
	current, err := c.status(ctx)
	if err != nil || !version.MatchString(current) || current != p.Version {
		return errors.New("Portainer server unavailable or version changed; stop rollout")
	}
	for _, v := range p.Verified {
		a, err := c.observe(ctx, v.Host, p.Version)
		if err != nil {
			return err
		}
		if a.ID != v.ContainerID {
			return fmt.Errorf("previously verified agent changed on %s; review drift", v.Host)
		}
	}
	return nil
}

func (c coordinator) stage(ctx context.Context, p *Progress) error {
	// A missing host name cannot turn an unconfirmed dispatch into an
	// unused batch. Keep the original evidence even for a direct next.
	if p.Pending != "" || p.Status == "verification-required" {
		if !p.canResume() {
			return errors.New("pending host and batch disagree. Check rollout status and host journals")
		}
		return errors.New("resolve uncertain apply with rollout resume before planning")
	}
	if p.Status == "verified" && !p.canDiscard() {
		return errors.New(invalidVerified)
	}
	if err := c.confirm(ctx, *p); err != nil {
		return err
	}
	pending := []string{p.Canary}
	if len(p.Verified) > 0 {
		if p.Verified[0].Host != p.Canary {
			return errors.New("missing verified canary")
		}
		pending = nil
		for name := range c.config.Endpoints {
			if !slices.ContainsFunc(p.Verified, func(v verified) bool { return v.Host == name }) {
				pending = append(pending, name)
			}
		}
		sort.Strings(pending)
		pending = pending[:min(len(pending), c.config.BatchSize)]
	}
	if len(pending) == 0 {
		return errors.New("rollout already complete")
	}
	p.Executable = c.executable
	p.Status = "approval-required"
	p.Batch = []batchPlan{}
	p.Approval = ""
	p.Next = ""
	for _, name := range pending {
		a, err := c.observe(ctx, name, "")
		if err != nil {
			return err
		}
		direction := slices.Compare(numbers(strings.TrimPrefix(a.Image, "portainer/agent:")), numbers(p.Version))
		if direction > 0 {
			return fmt.Errorf("refusing an agent downgrade on %s", name)
		}
		if name == p.Canary && direction == 0 {
			return errors.New("choose a canary that needs an upgrade to exercise replacement before expanding")
		}
		var req plan.Plan
		target := "agent-v" + p.Version
		if err = c.call(ctx, name, []string{"plan", "maintenance", target}, &req); err != nil {
			return err
		}
		id := req.ID
		now := c.now()
		if !req.Matches(id) || req.Host != name || req.Request.Action != "maintenance" || req.Request.Target != target ||
			req.Request.Config != "" || len(req.Request.Catalogs) != 0 || len(req.Request.Reconciled) != 0 || !slices.Equal(req.Impact.Restarts, []string{"portainer_agent"}) ||
			!req.Current(now) {
			return fmt.Errorf("unexpected, expired or non-agent plan from %s", name)
		}
		p.Batch = append(p.Batch, batchPlan{name, c.config.Endpoints[name], a.ID, a.Image, id, req.Expires})
	}
	// An older Agent can still issue a time-limited v1 review.
	if p.batchExpired(c.now()) {
		return errors.New("batch expired during staging. Check host clocks and connectivity, then stage again")
	}
	p.Approval = p.approvalID()
	p.Next = "rollout approve:" + p.Approval
	return c.save(*p)
}

func (c coordinator) verify(ctx context.Context, p *Progress) error {
	if !p.canResume() {
		return errors.New("no pending agent verification")
	}
	if err := c.confirm(ctx, *p); err != nil {
		return err
	}
	x := p.Batch[0]
	a, err := c.observe(ctx, x.Host, p.Version)
	if err != nil {
		return err
	}
	p.Verified = append(p.Verified, verified{x.Host, a.ID, x.PlanID, c.now().UTC()})
	p.Pending = ""
	p.Batch = p.Batch[1:]
	p.Status = "verified"
	p.Next = "rollout next"
	if len(p.Verified) == len(c.config.Endpoints) {
		p.Status = "complete"
		p.Next = "rollout status"
	}
	return c.save(*p)
}

func (c coordinator) approve(ctx context.Context, p *Progress, id string) error {
	if p.Executable != c.executable {
		return errors.New("The coordinator executable changed. Check status and stage a fresh batch with rollout next.")
	}
	if p.Status != "approval-required" || p.Pending != "" || len(p.Batch) == 0 || !plan.ValidID.MatchString(id) || id != p.Approval {
		return errors.New("expected the full current batch approval ID")
	}
	if id != p.approvalID() {
		return errors.New("batch identity mismatch")
	}
	// A later host can still have a legacy deadline. Check the entire
	// batch before contacting any host and again before first dispatch.
	if p.batchExpired(c.now()) {
		return errors.New("Batch expired. Review a fresh batch with rollout next.")
	}
	p.Approval = ""
	p.Next = ""
	for len(p.Batch) > 0 {
		x := p.Batch[0]
		if err := c.confirm(ctx, *p); err != nil {
			return err
		}
		a, err := c.observe(ctx, x.Host, "")
		if err != nil {
			return err
		}
		now := c.now()
		if p.batchExpired(now) {
			return errors.New("Batch expired. Review a fresh batch with rollout next.")
		}
		if a.ID != x.PreviousID || a.Image != x.PreviousImage || !x.Expires.IsZero() && !now.Before(x.Expires) {
			return fmt.Errorf("%s changed or approval expired; review and run rollout next", x.Host)
		}
		p.Pending = x.Host
		p.Status = "verification-required"
		p.Next = "rollout resume"
		if err = c.save(*p); err != nil {
			return err
		}
		var receipt struct {
			SchemaVersion                    int
			Host, ID, Action, Target, Status string
		}
		if err = c.call(ctx, x.Host, []string{"apply", "--plan", x.PlanID}, &receipt); err != nil {
			return err
		}
		if receipt.SchemaVersion != 1 || receipt.Host != x.Host || receipt.ID != x.PlanID || receipt.Action != "maintenance" ||
			receipt.Target != "agent-v"+p.Version || receipt.Status != "applied" {
			return fmt.Errorf("receipt mismatch on %s; verify the host and use rollout resume", x.Host)
		}
		if err = c.verify(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

func (c coordinator) run(ctx context.Context, p Progress, target string) (Progress, error) {
	if target == "status" {
		return c.savedStatus(p), nil
	}
	if err := c.validate(); err != nil {
		return p, err
	}
	binding := c.binding()
	op, arg, hasArg := strings.Cut(target, ":")
	if op == "start" {
		if !hasArg || c.config.Endpoints[arg] <= 0 {
			return p, errors.New("choose a configured canary with rollout start:<hostname>")
		}
		if p.Status != "" && p.Status != "complete" && p.Status != "discarded" {
			return p, errors.New("an active rollout already exists; inspect rollout status")
		}
		v, err := c.status(ctx)
		if err != nil || !version.MatchString(v) {
			return p, errors.New("cannot establish Portainer server version")
		}
		p = Progress{SchemaVersion: 1, Binding: binding, Version: v, Canary: arg, Verified: []verified{}, Impact: "Agent replacement may briefly interrupt management. Applications and timers remain untouched. Verify each agent from Portainer before advancing."}
		err = c.stage(ctx, &p)
		return p, err
	}
	if p.SchemaVersion != 1 || p.Binding != binding || p.Status == "discarded" {
		return p, errors.New("no matching active rollout; check inventory, endpoint settings and rollout status")
	}
	var err error
	switch {
	case target == "next":
		err = c.stage(ctx, &p)
	case op == "discard" && hasArg:
		// Recheck under the coordinator lock. Another operator might have
		// staged a batch or dispatched an Agent since the status check.
		if !p.canDiscard() || !plan.ValidID.MatchString(arg) || arg != p.Approval && arg != p.discardID() {
			return p, errors.New("Use the full discard ID from rollout status. Resolve any pending verification first.")
		}
		p.Batch, p.Approval, p.Status, p.Next = nil, "", "discarded", "rollout status"
		err = c.save(p)
	case op == "approve" && hasArg:
		err = c.approve(ctx, &p, arg)
	case target == "resume":
		err = c.verify(ctx, &p)
	default:
		err = errors.New("expected rollout start:<hostname>, approve:<id>, discard:<id>, next, resume or status")
	}
	return p, err
}
