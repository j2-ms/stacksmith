package retire

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

type bounded struct{ b bytes.Buffer }

func (w *bounded) Write(data []byte) (int, error) {
	if w.b.Len()+len(data) > discovery.MaxProbeBytes {
		return 0, errOwnership
	}
	return w.b.Write(data)
}

// All commands use absolute paths and fixed verbs. Never forward a shell,
// daemon selection, Docker context, user configuration or diagnostics.
func run(ctx context.Context, exe string, args ...string) (string, error) {
	if !slices.Contains([]string{"docker", "systemctl", "tailscale"}, exe) {
		return "", errOwnership
	}
	probe, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, "/usr/bin/"+exe, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/", "LC_ALL=C", "SYSTEMD_COLORS=0", "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_CONFIG=/etc/stacksmith/docker"}
	cmd.WaitDelay = 2 * time.Second
	var out bounded
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", progress.Failure("Check " + exe + " on this host.")
	}
	return strings.TrimSpace(out.b.String()), nil
}

func inspect(ctx context.Context, e Evidence, s discovery.Snapshot, target, current string) (Change, error) {
	if !ValidTarget(target) || os.Geteuid() != 0 || s.Host == "" || e.Host != s.Host || !plan.ValidID.MatchString(e.Machine) {
		return Change{}, errOwnership
	}
	if e.Retired != nil && (e.Retired.Host != e.Host || e.Retired.Machine != e.Machine || e.Retired.Role != e.Role || e.Retired.SetupID != e.SetupID) {
		return Change{}, errOwnership
	}
	installed, err := cliupdate.InstalledIdentity()
	if err != nil {
		return Change{}, cliupdate.ErrInstallation
	}
	if jobs := cliupdate.CheckJobs(target != "services", true); !jobs.Clear() {
		return Change{}, jobs.Err()
	}
	services, err := inspectUnits(ctx, e, s)
	if err != nil {
		return Change{}, err
	}
	services.Docker = s.Docker
	if err := services.inspectDocker(ctx, e, s, target == "purge"); err != nil {
		return Change{}, err
	}
	record := Record{Host: e.Host, Machine: e.Machine, SetupID: e.SetupID, Role: e.Role, Volumes: services.Volumes, Settings: services.Settings,
		Observer: e.Retired != nil && e.Retired.Observer}
	for _, u := range services.Schedules {
		record.Reviewed = append(record.Reviewed, u.Name, partner(u.Name))
		record.Observer = record.Observer || u.Name == observerTimer
	}
	if services.Forward {
		record.Reviewed = append(record.Reviewed, "Tailscale TCP 9001")
	}
	for _, container := range services.Containers {
		record.Reviewed = append(record.Reviewed, container.Name)
	}
	if services.Network.Name != "" {
		record.Reviewed = append(record.Reviewed, services.Network.Name)
	}
	if services.Filter != nil {
		record.Reviewed = append(record.Reviewed, socket, partner(socket))
	}
	c := Change{Target: target, Record: record, Installation: installed, Services: services, evidence: e}
	if err := c.inventory(ctx, current); err != nil {
		return Change{}, err
	}
	return c, ctx.Err()
}

func Plan(ctx context.Context, e Evidence, target, current string) (Change, error) {
	if !ValidTarget(target) {
		return Change{}, errOwnership
	}
	phase := "Checking service ownership and dependencies on " + e.Host
	if current == "" {
		progress.Report(ctx, phase)
		defer progress.Wait(ctx, phase)()
	} else {
		progress.Step(ctx, phase)
	}
	s, err := discovery.Collect(ctx)
	if err != nil {
		return Change{}, err
	}
	if slices.Contains(s.Issues, "maintenance.lock-unavailable") {
		return Change{}, errors.New("Check the independent maintenance lock and recovery records before removal.")
	}
	if target == "purge" {
		progress.Report(ctx, "Checking private files, recovery records and volumes")
	}
	return inspect(ctx, e, s, target, current)
}

func (c Change) verify(ctx context.Context, purged bool) error {
	live, err := systemdPresent()
	if err != nil {
		return err
	}
	for _, name := range []string{timer, observerTimer, socket} {
		if !unitMissing(ctx, name, live) || !unitMissing(ctx, partner(name), live) || !linkMatches(name, false) {
			return errUnit
		}
	}
	if !absent("/run/stacksmith/docker.sock") || !absent("/etc/stacksmith-maintenance.json") ||
		!absent("/usr/local/libexec/stacksmith-maintenance.py") {
		return errUnit
	}
	s := c.Services
	for _, item := range s.Containers {
		if !dockerAbsent(ctx, "container", item.Name) {
			return errDrift
		}
	}
	if s.Network.Name != "" && !dockerAbsent(ctx, "network", s.Network.Name) || s.Forward && !agentRoute(ctx, false) {
		return errDrift
	}
	for _, v := range s.Volumes {
		if purged {
			if !dockerAbsent(ctx, "volume", v.Name) {
				return errDrift
			}
		} else if now, err := readVolume(ctx, v.Name); err != nil || now != v {
			return errDrift
		}
	}
	return ctx.Err()
}

func (c Change) steps(ctx context.Context) []step {
	var steps []step
	add := func(label string, run func() error) { steps = append(steps, step{label, run}) }
	purge := c.Target == "purge"
	s := c.Services
	for _, u := range s.Schedules {
		add("retirement of "+u.Name, func() error { return stopUnit(ctx, u, purge) })
	}
	if s.Forward {
		add("removal of the private TCP 9001 forward", func() error { return removeForward(ctx) })
	}
	for _, item := range s.Containers {
		add("removal of "+item.Name, func() error { return c.removeContainer(ctx, item) })
	}
	if s.Network.Name != "" {
		add("removal of "+s.Network.Name, func() error { return c.removeNetwork(ctx) })
	}
	if s.Filter != nil {
		add("removal of the Stacksmith Docker filter and its socket", func() error {
			if err := s.checkConsumers(ctx, purge); err != nil {
				return err
			}
			return stopUnit(ctx, *s.Filter, purge)
		})
	}
	add("service retirement and retained volumes", func() error {
		if err := c.verify(ctx, false); err != nil {
			return err
		}
		if purge {
			progress.Step(ctx, "Erasing the reviewed data")
		}
		return nil
	})
	if purge {
		for _, v := range s.Volumes {
			add("erasure of "+v.Name, func() error { return c.removeVolume(ctx, v) })
		}
		add("erasure of the reviewed private files", func() error {
			if s.Docker {
				if err := s.checkConsumers(ctx, true); err != nil {
					return err
				}
			}
			return c.removeFiles(ctx)
		})
		add("absence of the reviewed services and volumes", func() error { return c.verify(ctx, true) })
	}
	return steps
}

// Called under the exclusive host lock after the controller has consumed
// the exact approval and durably recorded its start. Share the independent
// scheduler lock through service retirement, then let CLI removal acquire
// it again for the last dependency check and unlink.
func (c Change) Apply(ctx context.Context, id string) error {
	if !plan.ValidID.MatchString(id) || !ValidTarget(c.Target) {
		return errOwnership
	}
	scheduled := slices.ContainsFunc(c.Services.Schedules, func(u unit) bool { return u.Name == timer })
	// Repeat the same safety checks with the maintenance lock held.
	// The first pass has already named each check for the operator.
	locked := progress.StepsOnly(ctx)
	s, release, err := maintenance.LockRetirement(locked, scheduled)
	if err != nil {
		return err
	}
	err = func() error {
		defer release()
		fresh, err := inspect(locked, c.evidence, s, c.Target, id)
		if err != nil {
			return err
		}
		// Only this acquisition may have created an empty scheduler lock
		// or its directory after review. Never accept a replaced lock.
		if c.Installation != fresh.Installation || plan.Digest(c.Services) != plan.Digest(fresh.Services) ||
			!slices.Equal(c.Files, fresh.Files) || !slices.Equal(c.Coordinator, fresh.Coordinator) || !slices.Equal(c.Retained, fresh.Retained) ||
			len(fresh.Maintenance) < len(c.Maintenance) || !slices.Equal(c.Maintenance, fresh.Maintenance[:len(c.Maintenance)]) ||
			!scheduled && len(fresh.Maintenance) != len(c.Maintenance) {
			return progress.Failure(errDrift.Error())
		}
		if len(c.Record.Reviewed) > 0 {
			progress.Step(ctx, "Stopping and removing the reviewed services")
		}
		if err := execute(ctx, c.steps(ctx)); err != nil {
			return err
		}
		// No scheduler can restart now. A stale scheduler lock directory
		// would be indistinguishable from interrupted work on reinstall.
		// Keep the exclusive lock until both exact removals are synced.
		if c.Target == "purge" {
			for i := len(fresh.Maintenance) - 1; i >= 0; i-- {
				if err := fresh.Maintenance[i].remove(ctx); err != nil {
					return c.afterDataErasure("Check the maintenance directory and lock. CLI removal was not attempted")
				}
			}
		}
		return nil
	}()
	if err != nil {
		return err
	}
	if c.Target == "services" {
		if active, err := cliupdate.InstalledIdentity(); err != nil || active != c.Installation {
			return errDrift
		}
		return nil
	}
	progress.Report(ctx, "Checking remaining CLI dependencies")
	if err := cliupdate.Removal(c.Installation).Apply(ctx); err != nil {
		if c.Target == "purge" {
			reason := "CLI removal is unconfirmed"
			if errors.Is(err, cliupdate.ErrBeforeChange) {
				reason = "CLI removal was not attempted"
			}
			if detail, ok := errors.AsType[progress.Failure](err); ok {
				reason += ". " + detail.Error()
			}
			return c.afterDataErasure(reason)
		}
		// Only ordinary service retirement can prove data was retained.
		if errors.Is(err, cliupdate.ErrBeforeChange) {
			return err
		}
		return progress.Failure("The reviewed services were retired. Check the installed CLI path and journal before further action.")
	}
	return nil
}
