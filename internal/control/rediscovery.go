package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/maintenance"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
	"github.com/j2-ms/stacksmith/internal/state"
)

// SetupEvidence is a hint for an ordinary login. It reads no private files,
// makes no requests and never interprets a permission error as an empty host.
func SetupEvidence() bool {
	for _, dir := range []string{base.SetupDir, state.Home} {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// SetupState has three possible ways back. A running installation wins over
// an unused plan, and an unused plan wins over collecting missing settings.
// A failed check never becomes an invitation to start over.
type SetupState struct {
	Host, Role                   string
	SecretOnly, ChooseServerRole bool
	Installed                    maintenance.Retained
	Pending                      []WorkItem
	EarlierCustom                []WorkItem
	OlderReviews                 bool
	receipt, machine             string
	hasSetupRecord               bool
}

// The normal work list omits private paths. Reopen a custom setup by
// its full ID so the operator sees the selected file before a recheck.
func (item WorkItem) UsesCustomConfig() bool { return item.customConfig || item.Config != "" }

var ErrSetupHistory = errors.New("Cannot confirm earlier work. Check the operation journal before continuing. Do not replay a change.")
var ErrStatusOnly = errors.New("Found a Portainer status file but no Stacksmith setup record. This host may use Stacksmith only for maintenance.")
var ErrRetiredSetup = errors.New("The removal receipt records an intentional service retirement. Keep the saved settings and volumes. Review them with their owner before restoring services. Nothing started.")

func setupRole(item WorkItem) string {
	switch {
	case item.Action == "init" && (item.Target == "server" || item.Target == "combined"):
		return item.Target
	case item.Action == "join" && base.ValidServer(item.Target):
		return "agent"
	}
	return ""
}

func setupHistory(work WorkReport) (SetupState, WorkItem, error) {
	x := SetupState{Host: work.Host}
	var applied WorkItem
	if work.Incomplete() || work.Host == "" {
		return x, applied, ErrSetupHistory
	}
	// inspectHistory returns newest first, including old completed plans.
	// A CLI reinstall or many subsequent updates must not hide the setup.
	var direct, combined bool
	for _, item := range work.Items {
		role := setupRole(item)
		if role == "" {
			continue
		}
		x.hasSetupRecord = true
		if item.Host != x.Host {
			return x, applied, ErrSetupHistory
		}
		switch item.Status {
		case "applied":
			for _, later := range work.Items {
				if later.Host != x.Host || later.Action != "uninstall" || later.Target == "cli" || !later.Finished.After(item.Finished) {
					continue
				}
				if later.Status == "applied" && (later.Target == "services" || later.Target == "all") {
					return x, applied, ErrRetiredSetup
				}
				if later.Status == "failed" && later.StoppedBefore != "dispatch" {
					return x, applied, ErrSetupHistory
				}
			}
			x.receipt = item.ID
			return x, item, nil
		case "failed", "expired", "superseded":
			// Never use a custom review to choose a role for a different
			// settings file. Keep prior choices accessible by their source.
			if item.Status == "failed" && item.StoppedBefore != "dispatch" {
				return x, applied, ErrSetupHistory
			}
			// A plan that never reached dispatch can identify the role
			// chosen for the default files. It never supplies approval.
			if !item.UsesCustomConfig() {
				direct = direct || role == "server"
				combined = combined || role == "combined"
				if x.Role == "" {
					x.Role = role
				}
			}
			if item.UsesCustomConfig() && (item.Status == "expired" || item.Status == "superseded") &&
				item.Marker == "absent" && item.Journal == "absent" && !slices.ContainsFunc(x.EarlierCustom, func(prior WorkItem) bool {
				return prior.Action == item.Action && prior.Target == item.Target && prior.Source.Config == item.Source.Config
			}) {
				x.EarlierCustom = append(x.EarlierCustom, item)
			}
		case "unused":
			// Correcting a device list leaves the original plan on disk for
			// audit. Recheck only the latest plan for the same default setup.
			// Different roles, destinations, explicit files or tied dates
			// still require a choice. An ID cannot break a tie in intent.
			if !item.UsesCustomConfig() && slices.ContainsFunc(x.Pending, func(newer WorkItem) bool {
				return newer.Action == item.Action && newer.Target == item.Target &&
					!newer.UsesCustomConfig() && newer.Created.After(item.Created)
			}) {
				x.OlderReviews = true
				continue
			}
			x.Pending = append(x.Pending, item)
		}
	}
	// Server and combined share their settings file. Review order alone
	// cannot decide which component the operator wants to control Docker.
	if direct && combined {
		x.Role = ""
	}
	return x, applied, nil
}

func readSetup(ctx context.Context, work WorkReport, saved func() (base.SetupFiles, error)) (SetupState, error) {
	x, applied, err := setupHistory(work)
	if err != nil {
		return x, err
	}
	files, err := saved()
	if err != nil {
		return x, err
	}
	if files.StatusOnly && !x.hasSetupRecord {
		return x, ErrStatusOnly
	}
	if files.StatusOnly || files.Project != (applied.ID != "") {
		return x, fmt.Errorf("Setup files and receipts disagree. %w", ErrSetupHistory)
	}
	if applied.ID == "" {
		if files.MixedCredentials && len(x.Pending) == 0 {
			return x, fmt.Errorf("%w %w", base.ErrMixedCredentials, ErrSetupHistory)
		}
		if len(x.Pending) > 0 || files.Role != "" && !files.SecretOnly {
			x.EarlierCustom = nil
		}
		// Both Server roles use the same settings. A disconnect after
		// saving them can precede the first plan that records the choice.
		if files.Role == "server" {
			if x.Role != "server" && x.Role != "combined" {
				x.Role = ""
				x.ChooseServerRole = len(x.Pending) == 0
			}
		} else {
			x.Role = files.Role
		}
		x.SecretOnly = files.SecretOnly
		return x, ctx.Err()
	}
	machine, err := machineIdentity()
	if err != nil {
		return x, errors.New("Cannot verify this host's identity. Check /etc/machine-id before continuing.")
	}
	x.machine = plan.Digest(machine)
	s, err := discovery.Collect(ctx)
	if err != nil {
		return x, err
	}
	if !s.Docker || s.Host != x.Host {
		return x, errors.New("Cannot verify Docker on this host. Check local Docker access and try setup again.")
	}
	if s.Role != setupRole(applied) {
		return x, errors.New("The Docker services differ from the completed setup. Check the existing containers and volumes with their owner.")
	}
	x.Role, x.Pending, x.EarlierCustom = s.Role, nil, nil
	x.Installed, err = maintenance.Recognize(ctx, s)
	if err != nil {
		return x, err
	}
	if s.Role == "agent" && x.Installed.Target.Host() != applied.Target {
		return x, errors.New("The installed Server differs from the approved Agent destination. Check the settings and the operation journal.")
	}
	return x, ctx.Err()
}

// InspectSetup reads local evidence only. Never hold a lock across a prompt.
func InspectSetup(ctx context.Context) (SetupState, error) {
	host, err := localOperator()
	if err != nil {
		return SetupState{}, err
	}
	var x SetupState
	if lockErr := state.ReadLocked(func() {
		x, err = readSetup(ctx, inspectHistory(ctx, host, "").WorkReport, base.SavedSetup)
	}); lockErr != nil {
		return SetupState{}, fmt.Errorf("%s. %w", stateProblem(lockErr), ErrSetupHistory)
	}
	if err != nil {
		return SetupState{}, err
	}
	return x, nil
}

// Reconnect is a credential-free check of the exact reviewed installation.
// Neither accepting nor declining changes ownership or persists a permission.
func (x SetupState) Reconnect(ctx context.Context) (string, error) {
	current, err := InspectSetup(ctx)
	if err != nil {
		return "", err
	}
	return x.reconnect(ctx, current, current.Installed.Target.Observe)
}

func (x SetupState) reconnect(ctx context.Context, current SetupState, observe func(context.Context) (recovery.Server, error)) (string, error) {
	if x.receipt == "" || x.machine == "" || x.machine != current.machine || !slices.Contains([]string{"server", "agent", "combined"}, x.Role) ||
		x.Host != current.Host || x.Role != current.Role || x.receipt != current.receipt || x.Installed != current.Installed {
		return "", errors.New("The installation changed during review. Check the host and run setup again. No Server contacted.")
	}
	server, err := observe(ctx)
	if err != nil {
		return "", err
	}
	return server.Version, nil
}
