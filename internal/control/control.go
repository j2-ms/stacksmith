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
const ServiceBase = state.Home + "/services"

type operation struct {
	impact plan.Impact
	inputs any
	run    func() error
}

func prepare(ctx context.Context, s discovery.Snapshot, r plan.Request) (operation, error) {
	if !s.Docker || s.OS != "linux" {
		return operation{}, errors.New("complete local Linux Docker inventory required")
	}
	// Restore and recover only stage private archives for isolated verification.
	pending := len(s.Maintenance.Pending) > 0 || slices.Contains(s.Issues, "maintenance.journal-unreadable")
	if pending && r.Action != "restore" && r.Action != "recover" {
		return operation{}, errors.New("resolve maintenance recovery before further operations")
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
		if len(p.Changes) > 0 && len(p.Secrets) > 0 {
			for _, item := range s.Containers {
				id := strings.ReplaceAll(r.Target, "-", "_")
				if item.Project == r.Target || item.Service == r.Target || strings.HasPrefix(item.Name, "stacksmith_"+id) {
					return operation{}, errors.New("existing application detected; preserve its credentials and adopt before migration")
				}
			}
		}
		i := plan.Impact{Changes: p.Changes, Restarts: []string{}, Downtime: "None", Preserves: []string{"Portainer remains deployment owner. No application containers started."}, Recovery: "Preserve generated secrets. Only host prerequisites are prepared.", Verification: []string{"Validate private resources for " + p.Entry.ComposePath, "Supply separately in Portainer: " + strings.Join(p.Inputs, ", ")}}
		return operation{i, p, func() error {
			if e := catalog.Apply(p); e != nil {
				return e
			}
			return catalog.Verify(p)
		}}, nil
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

func build(ctx context.Context, now time.Time, r plan.Request, current string) (plan.Plan, operation, error) {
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
		host, err := os.Hostname()
		if err != nil {
			return p, op, err
		}
		s = discovery.Snapshot{SchemaVersion: 1, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH}
		if r.Action == "uninstall" {
			if r.Tag != "" || r.Commit != "" {
				return p, op, errors.New("unexpected release inputs for removal")
			}
			progress.Report(ctx, "Checking outstanding work and CLI dependencies")
			history, err := checkRetirement(current, host, r.Reconciled)
			if err != nil {
				return p, op, err
			}
			c, err := cliupdate.PlanRemoval(ctx)
			if err != nil {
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
			c, err := cliupdate.Plan(ctx, r.Tag, r.Commit)
			if err != nil {
				return p, op, err
			}
			op = operation{c.Impact(), c, func() error { return c.Apply(ctx) }}
		}
	} else {
		if r.Tag != "" || r.Commit != "" {
			return p, op, errors.New("release inputs require update cli")
		}
		s, err = discovery.Collect(ctx)
		if err != nil {
			return p, op, err
		}
		op, err = prepare(ctx, s, r)
		if err != nil {
			return p, op, err
		}
	}
	machine, e := os.ReadFile("/etc/machine-id")
	if e != nil || len(strings.TrimSpace(string(machine))) < 16 {
		return p, op, errors.New("machine identity unavailable")
	}
	return plan.New(now, r, s, []any{op.inputs, digest, machine}, op.impact), op, nil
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
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("local changes require an authorized Linux host operator; discovery remains available")
	}
	return nil
}

// Stage writes only the nonsecret plan to the root-private spool.
func Stage(ctx context.Context, r plan.Request) (plan.Plan, error) {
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
	p, _, e = build(ctx, time.Now(), r, "")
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
	// Local follow-up instructions only. Keep paths out of receipts and audit.
	Catalogs []string `json:"-"`
}

func Apply(ctx context.Context, id string) (Receipt, error) {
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
	if e != nil {
		return rec, e
	}
	var p plan.Plan
	if json.Unmarshal(b, &p) != nil {
		return rec, errors.New("cannot read approved plan")
	}
	if e = p.Verify(time.Now(), id, p); e != nil {
		return rec, e
	}
	if _, e = os.Lstat(plans + "/" + id + ".used"); !errors.Is(e, os.ErrNotExist) {
		return rec, errors.New("plan already consumed or cannot confirm its availability. Check the host and operation journal")
	}
	progress.Report(ctx, "Rechecking the approved plan on "+p.Host)
	fresh, op, e := build(ctx, p.Created, p.Request, id)
	if e != nil {
		return rec, e
	}
	if e = p.Verify(time.Now(), id, fresh); e != nil {
		return rec, e
	}
	if ctx.Err() != nil {
		return rec, ctx.Err()
	}
	rec = Receipt{SchemaVersion: 1, ID: id, Action: p.Request.Action, Target: p.Request.Target, Host: p.Host, Status: "started", Time: time.Now().UTC(), Catalogs: p.Request.Catalogs}
	if c, ok := op.inputs.(cliupdate.Change); ok {
		rec.Tag, rec.Commit, rec.Previous = c.Tag, c.Commit, c.Previous()
	}
	if e = state.WriteJSON(plans+"/"+id+".used", rec); e != nil {
		return rec, errors.New("plan already consumed or cannot create operation journal")
	}
	if e = state.Audit(rec); e != nil {
		return rec, e
	}
	progress.Report(ctx, "Applying "+rec.Action+" on "+rec.Host)
	err := ctx.Err()
	if err == nil {
		err = op.run()
	}
	rec.Time = time.Now().UTC()
	rec.Status = "applied"
	if err != nil {
		rec.Status = "failed"
	}
	if e = state.Audit(rec); e != nil {
		return rec, fmt.Errorf("operation %s, audit write failed: %w", rec.Status, e)
	}
	return rec, err
}
