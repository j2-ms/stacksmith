// Command stacksmith operates a single Linux host or a named fleet.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/j2-ms/stacksmith"
	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/filter"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

var version = "dev"

var errRolloutPending = errors.New("Check the pending host and its operation journal. Do not replay.")

func isChange(s string) bool {
	return slices.Contains([]string{"plan", "adopt", "init", "join", "prepare", "maintenance", "update", "upgrade", "uninstall", "backup", "restore", "recover", "egress"}, s)
}

type options struct {
	args, remote, roots, reconciled      []string
	asJSON, all, preview, verbose, ascii bool
	check, setup, firstHost, candidate   bool
	interactive, purge, coverage         bool
	inventorySet, requestedUpdate        bool
	id, config, inventory, host          string
	tag, commit, erase                   string
}

// The first occurrence has already passed the option switch, so this
// can only carry a known flag. Preserve the machine diagnostic.
type duplicateOption string

func (duplicateOption) Error() string { return "duplicate option" }

func parse(args []string) (options, error) {
	o := options{inventory: defaultInventory, asJSON: slices.Contains(args, "--json"), verbose: slices.Contains(args, "--verbose"), ascii: slices.Contains(args, "--ascii")}
	seen := map[string]bool{}
	var componentError error
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") && a != "--catalog" && a != "--reconciled" {
			if seen[a] {
				return o, duplicateOption(a)
			}
			seen[a] = true
			// Never reuse a conflicting release in an example, even after
			// an unrelated parse failure or an early help request.
			if seen["--candidate"] && (seen["--tag"] || seen["--commit"]) {
				o.tag = ""
				return o, cliupdate.ErrCandidateSyntax
			}
		}
		switch a {
		case "--json", "--ascii", "--verbose":
			// Recognized even after an early --help, --version or parse error.
		case "--purge":
			o.purge = true
		case "--check":
			o.check = true
		case "--setup":
			o.setup = true
		case "--fleet":
			o.all = true
		case "--coverage":
			o.coverage = true
		case "--inventory", "--host", "--config", "--catalog", "--component", "--tag", "--commit", "--candidate", "--reconciled", "--erase":
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "-") || args[i] == "" {
				if a == "--candidate" {
					return o, cliupdate.ErrCandidateSyntax
				}
				if a == "--tag" || a == "--commit" {
					return o, cliupdate.ErrReleaseSyntax
				}
				return o, fmt.Errorf("%s needs a value", a)
			}
			v := args[i]
			switch a {
			case "--erase":
				o.erase = v
				continue
			case "--candidate":
				o.candidate, o.tag = true, v
				continue
			case "--reconciled":
				if !plan.ValidID.MatchString(v) || slices.Contains(o.reconciled, v) {
					return o, errors.New("supply each reconciled full plan ID exactly once")
				}
				o.reconciled = append(o.reconciled, v)
				continue
			case "--tag":
				o.tag = v
				continue
			case "--commit":
				o.commit = v
				continue
			case "--inventory":
				o.inventory = v
				o.inventorySet = true
				continue
			case "--host":
				o.host = v
				continue
			case "--config":
				o.config = v
			case "--catalog":
				o.roots = append(o.roots, v)
			case "--component":
				if len(o.args) == 0 || o.args[len(o.args)-1] != "adopt" {
					componentError = errors.New("--component follows adopt")
					if len(o.args) == 0 || !nearWord(o.args[len(o.args)-1], "adopt") {
						return o, componentError
					}
					// Keep the selection for a spelling correction. Don't
					// change the command or let it reach dispatch.
				}
				o.args = append(o.args, v)
			}
			o.remote = append(o.remote, a, v)
		case "--plan":
			o.remote = append(o.remote, a)
			if len(o.args) > 0 && o.args[0] == "apply" || slices.Equal(o.args, []string{"help", "apply"}) {
				if slices.Contains(args, "-h") || slices.Contains(args, "--help") || o.args[0] == "help" {
					// Help is offline. A missing or abbreviated example ID cannot authorize anything.
					if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
						i++
					}
					continue
				}
				i++
				if i >= len(args) || !plan.ValidID.MatchString(args[i]) {
					return o, errors.New("apply requires the full 64-character plan ID")
				}
				o.id = args[i]
				o.remote = append(o.remote, o.id)
			} else {
				o.preview = true
			}
		case "--help", "-h":
			if len(o.args) == 0 {
				o.args = []string{"help"}
				continue
			}
			if o.args[0] != "help" {
				o.args = append([]string{"help"}, o.args...)
			}
		case "--version", "-v":
			if componentError != nil {
				return o, componentError
			}
			if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
				o.args = []string{"help", "version"}
				return o, nil
			}
			o.args = []string{"version"}
			return o, nil
		default:
			if strings.HasPrefix(a, "-") {
				return o, errors.New("unknown option; see --help")
			}
			o.args = append(o.args, a)
			o.remote = append(o.remote, a)
		}
	}
	if componentError != nil {
		return o, componentError
	}
	// "help COMMAND" and "COMMAND --help" both describe the request.
	// Neither needs a usable inventory, setup files or private access.
	if len(o.args) > 0 && o.args[0] == "help" {
		return o, nil
	}
	if retired(o.args) {
		return o, errRetired
	}
	if o.coverage && !slices.Equal(o.args, []string{"export"}) {
		return o, errors.New("Use --coverage only with export to keep the checked scope alongside the proposal.")
	}
	if o.host != "" && !fleet.ValidName(o.host) {
		return o, errors.New("Use the inventory name under hosts for --host. Put the SSH login or address in the inventory.")
	}
	if len(o.args) == 0 && (o.config != "" || len(o.roots) != 0) {
		return o, errors.New("Name the task. Use init with --config or catalog with --catalog.")
	}
	if len(o.args) > 0 && (o.args[0] == "resume" || o.args[0] == "catalog" && len(o.args) == 1) {
		if len(o.args) != 1 || o.all || o.host != "" || o.asJSON || o.config != "" || len(o.roots) > 0 && o.args[0] != "catalog" {
			return o, terminalRequired(o.args[0])
		}
	}
	// The interactive goal is chosen before dispatch. The initial options
	// constrain setup to the same local terminal as init server --setup.
	if len(o.args) > 0 && o.args[0] == "setup" {
		if len(o.args) != 1 || o.setup || o.preview || o.check || o.asJSON || o.all || o.host != "" ||
			o.config != "" || len(o.roots) != 0 || seen["--inventory"] {
			return o, errors.New("Run stacksmith setup in a private terminal on the Linux host. For automation, use init server --plan with private settings.")
		}
		o.args = []string{"init", "server"}
		o.firstHost, o.setup = true, true
	}
	command := o.args
	if o.setup && (!slices.Equal(command, []string{"init", "server"}) && !slices.Equal(command, []string{"init", "combined"}) || o.preview || o.check || o.asJSON ||
		o.host != "" || o.all || o.config != "" || len(o.roots) != 0) {
		return o, errors.New("Use init server --setup or init combined --setup in a local terminal. For automation supply private inputs and use --plan.")
	}
	if o.check && slices.Equal(command, []string{"upgrade"}) {
		return o, errors.New("Use upgrade --plan on the Linux host to check for service updates and stop after the preview.")
	}
	if o.check && (!slices.Equal(command, []string{"init", "server"}) || o.preview || o.host != "" ||
		o.all || o.config != "" || len(o.roots) != 0) {
		return o, errors.New("use init server --check locally without a plan or bootstrap settings")
	}
	if len(command) > 0 && command[0] == "plan" {
		command = command[1:]
	}
	if err := o.validateScope(command); err != nil {
		return o, err
	}
	if o.candidate && (!slices.Equal(command, []string{"update", "cli"}) ||
		cliupdate.ValidateCandidate(o.tag) != nil) {
		return o, cliupdate.ErrCandidateSyntax
	}
	if err := o.validateUninstall(command); err != nil {
		return o, err
	}
	if len(command) > 0 && command[0] == "licenses" {
		if len(o.args) != 1 || o.host != "" || o.all || o.config != "" || len(o.roots) != 0 {
			return o, errLocalLicenses
		}
	}
	if len(command) > 0 && command[0] == "upgrade" &&
		(len(command) != 1 || o.host != "" || o.all || o.config != "" || len(o.roots) != 0 || seen["--inventory"]) {
		return o, errors.New("Run upgrade on the Linux host you want to change. It accepts no host, inventory, settings or component selection.")
	}
	if len(command) >= 2 && command[0] == "update" && (command[1] != "cli" && command[1] != "server" || len(command) != 2) {
		return o, cliupdate.ErrReleaseSyntax
	}
	if len(command) == 2 && command[0] == "update" && command[1] == "cli" {
		if o.host != "" || o.all || o.config != "" || len(o.roots) != 0 {
			return o, errors.New("update cli accepts only local release options")
		}
		if !o.candidate && (o.tag != "" || o.commit != "") {
			if err := cliupdate.Validate(o.tag, o.commit); err != nil {
				return o, err
			}
		}
	} else if o.tag != "" || o.commit != "" {
		return o, cliupdate.ErrReleaseSyntax
	}
	if o.all && o.host != "" {
		return o, errors.New("select one host or the whole fleet")
	}
	if seen["--inventory"] && !o.all && o.host == "" && (len(o.args) == 0 || o.args[0] != "rollout" && o.args[0] != "inventory") {
		if len(o.args) != 0 && o.args[0] == "apply" {
			return o, errors.New("Choose exactly one --host NAME from the inventory to apply this change.")
		}
		return o, errInventorySelection
	}
	if o.preview && (len(o.args) == 0 || !isChange(o.args[0])) {
		return o, errPlanOnly
	}
	// Only a named host gets the --plan shorthand. Send the same plan
	// command that the transport already accepts and the renderer reviews.
	if o.preview && o.host != "" && o.args[0] != "plan" {
		o.args = append([]string{"plan"}, o.args...)
		o.remote = slices.DeleteFunc(o.remote, func(s string) bool { return s == "--plan" })
		o.remote = append([]string{"plan"}, o.remote...)
		o.preview = false
	}
	if len(o.args) > 0 {
		if o.args[0] == "socket-filter" && (o.all || o.host != "") {
			return o, filter.ErrActivation
		}
		// Only an explicit plan can preview changes across a fleet.
		// A bare update still goes through routeUpdate's ambiguity check.
		if (o.all || o.host != "") && isChange(o.args[0]) && o.args[0] != "plan" && !slices.Equal(o.args, []string{"update"}) {
			if o.all {
				return o, errFleetChange
			}
			return o, errRemoteChange
		}
		switch o.args[0] {
		case "apply":
			if len(o.args) != 1 || o.id == "" || o.config != "" || o.all || len(o.roots) > 0 {
				return o, errors.New("expected apply --plan <id> on one host")
			}
		}
	}
	return o, nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	code := execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}

func execute(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) > 0 && args[0] == "--local-task" {
		return protectedTask(ctx, args[1:], out, errOut)
	}
	o, err := parse(args)
	p, interactive := console(out, errOut, o)
	// Let a disconnected operator's command cancel its subprocesses and
	// remove private staging files. Keep normal service signals for the
	// separately socket-activated filter.
	task := interactive && o.guidedTask()
	change := o.id != "" || len(o.args) > 0 && isChange(o.args[0])
	if err == nil && runtime.GOOS == "linux" && (task || change) {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTERM)
		defer stop()
	}
	diag := p
	diag.out = errOut
	if err != nil && !o.asJSON {
		diag.failure(o.correctionScope(args), err)
		return 1
	}
	if interactive {
		ctx = diag.progress(ctx, o.verbose)
	}
	if err == nil && len(o.args) == 0 {
		switch {
		case o.asJSON || o.all || o.host != "":
			// Retain the existing machine and explicitly targeted status requests.
			o.args = []string{"status"}
			o.remote = []string{"status"}
		default:
			p.version()
			p.commandIndex(o.verbose)
			return 0
		}
	}
	if err == nil {
		err = o.routeUpdate(interactive)
	}
	if err == nil && interactive && (o.host != "" || o.all) {
		cmd, target := o.localCommand()
		err = validateProtectionTarget(cmd, target, true)
	}
	if err == nil && task {
		g := newGuide(ctx, os.Stdin, p, diag, o)
		return g.startTask(o, runtime.GOOS != "linux")
	}
	if err == nil && !interactive && (slices.Equal(o.args, []string{"resume"}) || slices.Equal(o.args, []string{"catalog"})) {
		err = terminalRequired(o.args[0])
	}
	if err == nil && interactive && runtime.GOOS == "linux" && o.localChange() {
		g := newGuide(ctx, os.Stdin, p, diag, o)
		g.direct = true
		err := g.perform(o)
		// A sudo child can return Back to the original goal menu. An
		// explicit init --setup has no menu to return to.
		if o.setup && !o.firstHost && errors.Is(err, changeGoal) {
			p.text("Setup cancelled. No services started.")
			return 1
		}
		return directExit(err, diag)
	}
	if err == nil && o.setup && o.args[0] == "init" {
		err = errors.New("Guided setup requires a local Linux terminal with private input and output. Use protected files and --plan for automation.")
	}
	if err == nil {
		if o.args[0] == "help" && !o.asJSON {
			err = p.commandHelp(o)
			if err == nil {
				return 0
			}
		} else {
			result, code, e := dispatch(ctx, o)
			if e == nil {
				if inv, ok := result.(fleet.Inventory); ok {
					return p.inventoryResult(inv, o, code, diag)
				}
				if o.asJSON {
					if json.NewEncoder(out).Encode(result) != nil {
						return 1
					}
				} else {
					p.render(result, o, code)
				}
				return code
			}
			err = e
			if !o.asJSON && (o.all || o.host != "") && o.args[0] == "plan" && errors.Is(e, context.Canceled) {
				if rows, ok := result.([]fleet.Result); ok {
					diag.interruptedPreviews(rows, o)
					return 1
				}
			}
			if !o.asJSON && (o.all || o.host != "" && o.args[0] == "export") && errors.Is(e, context.Canceled) &&
				slices.Contains([]string{"status", "discover", "doctor", "brief", "export", "verify"}, o.args[0]) {
				if rows, ok := result.([]fleet.Result); ok && len(rows) > 0 {
					diag.interruptedFleet(rows, o)
					if o.args[0] != "export" {
						return 1 // The report already explains the interruption.
					}
				}
			}
			if receipt, ok := result.(control.Receipt); ok && len(receipt.Components) > 0 {
				return displayUpgradeFailure(o, receipt, e, diag, out)
			}
			if receipt, ok := result.(control.Receipt); ok && !o.asJSON {
				diag.applyFailure(o, receipt, e)
				return 1
			}
		}
	}
	if o.asJSON {
		detail := map[string]string{"code": "operation.failed", "message": err.Error()}
		if failure, ok := errors.AsType[*control.ApplyError](err); ok && failure.StoppedBefore != "" {
			detail["stoppedBefore"] = failure.StoppedBefore
		}
		_ = json.NewEncoder(out).Encode(map[string]any{"schemaVersion": 1, "error": detail})
	} else {
		diag.failure(o, err)
	}
	return 1
}

func dispatch(ctx context.Context, o options) (any, int, error) {
	// Early flags may follow a complete remote request. Never read an
	// inventory or forward the preceding arguments for help or version.
	if o.args[0] == "version" {
		return map[string]any{"schemaVersion": 1, "version": version}, 0, nil
	}
	if o.args[0] == "help" {
		var b bytes.Buffer
		err := (printer{out: &b, width: 80, ascii: true}).commandHelp(o)
		return b.String(), 0, err
	}
	if retired(o.args) {
		return nil, 1, errRetired
	}
	if o.args[0] == "licenses" {
		if o.asJSON {
			return map[string]any{"schemaVersion": 1, "spdx": "Apache-2.0", "license": stacksmith.License, "notice": stacksmith.Notice}, 0, nil
		}
		return stacksmith.License + "\n" + stacksmith.Notice, 0, nil
	}
	if o.args[0] == "work" {
		return work(ctx, o)
	}
	if o.args[0] == "inventory" {
		inv, err := readInventory(o.inventory)
		return inv, 0, err
	}
	if o.setup {
		return nil, 1, errors.New("guided setup requires a local terminal")
	}
	if o.check {
		r, err := base.CheckServer(ctx)
		if err != nil {
			return nil, 1, err
		}
		if r.Err() != nil {
			return r, 2, nil
		}
		return r, 0, nil
	}
	if o.args[0] == "rollout" {
		if o.preview || o.host != "" || o.all || len(o.args) != 2 || o.config != "" || len(o.roots) != 0 {
			return nil, 1, errRolloutScope
		}
		inv, e := readInventory(o.inventory)
		if e != nil {
			if o.args[1] != "status" {
				return nil, 1, e
			}
			// A bad selection must not hide an uncertain apply. Never use a
			// partially decoded inventory when comparing the saved scope.
			inv = fleet.Inventory{}
		}
		x, err := rollout.Run(ctx, inv, o.args[1])
		if e != nil {
			if err != nil {
				// Wrapping the inventory error would make the terminal show
				// only that error and hide the coordinator's diagnosis.
				return nil, 1, fmt.Errorf("Cannot check saved rollout progress (%w). %v", err, e)
			}
			if x.Status == "idle" {
				return nil, 1, e
			}
		}
		if err != nil && x.Pending != "" {
			return nil, 1, fmt.Errorf("%s %w", explanation(err.Error()), errRolloutPending)
		}
		return x, 0, err
	}
	if o.all || o.host != "" {
		inv, e := o.selectedInventory(ctx)
		if e != nil {
			return nil, 1, e
		}
		rows, e := fleet.RunWithDiagnostics(ctx, inv, o.host, o.remote, o.previewDiagnostics())
		if ctx.Err() != nil && (o.args[0] == "export" || o.args[0] == "plan" && !o.asJSON) {
			return rows, 1, ctx.Err()
		}
		code := 0
		for i := range rows {
			r := &rows[i]
			if o.args[0] == "plan" && r.Code != 1 {
				if _, ok := o.remotePlan(*r); !ok {
					r.Code, r.Output, r.Error = 1, nil, "unexpected plan. Check the host and requested change"
				}
			}
			if r.Code == 1 {
				code = 1
			} else if r.Code == 2 && code == 0 {
				code = 2
			}
		}
		if e == nil && o.args[0] == "export" && code != 1 {
			x, err := fleet.Merge(inv, rows)
			return x, code, err
		}
		return rows, code, e
	}
	args := o.args
	if args[0] == "plan" {
		if len(args) == 1 {
			return nil, 1, errors.New("choose a change, for example plan adopt")
		}
		args = args[1:]
		if !isChange(args[0]) || args[0] == "plan" {
			return nil, 1, errors.New("plan requires a host change")
		}
	}
	cmd := args[0]
	target := ""
	if len(args) > 1 {
		target = args[1]
	}
	if len(args) > 2 && cmd != "catalog" && cmd != "secrets" {
		return nil, 1, errors.New("unexpected additional arguments")
	}
	needsCatalog := cmd == "catalog" || cmd == "secrets" || cmd == "prepare" || cmd == "verify" && target != ""
	if needsCatalog && len(o.roots) == 0 {
		root, e := os.Getwd()
		if e != nil {
			return nil, 1, errors.New("current directory unavailable. Select an absolute --catalog path")
		}
		o.roots = []string{root}
	}
	switch cmd {
	case "socket-filter":
		if len(args) != 1 || o.preview || o.asJSON || o.host != "" || o.all {
			return nil, 1, filter.ErrActivation
		}
		return nil, 0, filter.Serve()
	case "catalog":
		if target == "list" && len(args) == 2 {
			x, e := catalog.Search(o.roots, "")
			return x, 0, e
		}
		if target == "search" && len(args) == 3 {
			x, e := catalog.Search(o.roots, args[2])
			return x, 0, e
		}
		return nil, 1, errors.New("expected catalog list or catalog search <term>")
	case "secrets":
		if target != "list" || len(args) != 3 {
			return nil, 1, errors.New("use secrets list <app> to see secret names")
		}
		p, e := catalog.Describe(o.roots, args[2], control.ServiceBase)
		return p, 0, e
	case "apply":
		if o.erase != "" {
			ctx = control.WithErasure(ctx, o.id, o.erase)
		}
		r, e := control.Apply(ctx, o.id, version, o.requestedUpdate)
		if _, attempted := errors.AsType[*control.ApplyError](e); e != nil && !attempted {
			if o.asJSON {
				return nil, 1, fmt.Errorf("Apply stopped before dispatch. %w", e)
			}
			if errors.Is(e, cliupdate.ErrRecoverySetup) {
				return nil, 1, e
			}
			return nil, 1, fmt.Errorf("Change did not start. %w", e)
		}
		return r, 0, e
	case "status", "discover", "export", "doctor", "verify", "brief":
		if target != "" && cmd != "verify" {
			return nil, 1, errors.New("unexpected target")
		}
		if target != "" {
			p, e := catalog.Check(o.roots, target, control.ServiceBase)
			return p, 0, e
		}
		s, e := discovery.Collect(observationContext(ctx, cmd))
		if e != nil {
			return nil, 1, e
		}
		code := 0
		if !s.Docker || len(s.Issues) > 0 {
			code = 2
		}
		if cmd == "doctor" || cmd == "verify" || cmd == "brief" {
			r := observedReport(s, true)
			f := r.Findings
			for _, item := range f {
				if item.Status == "failed" || item.Status == "unverified" {
					code = 2
				}
			}
			if cmd == "brief" {
				return summarize(s, f), code, nil
			}
			return r, code, nil
		}
		if cmd == "export" {
			return fleet.LocalExport(s, code == 2), code, nil
		}
		return s, code, nil
	case "init", "join", "adopt", "prepare", "maintenance", "update", "upgrade", "uninstall", "backup", "restore", "recover", "egress":
		if cmd == "update" && target == "" && o.args[0] != "plan" {
			return nil, 1, errAmbiguousUpdate
		}
		if cmd == "join" && !base.ValidServer(target) {
			return nil, 1, errors.New("Name the configured Portainer Server or run join in a private Linux terminal.")
		}
		if cmd == "uninstall" && target == "" {
			return work(ctx, options{args: []string{"work", "removal"}, asJSON: o.asJSON})
		}
		if o.purge {
			target = "purge"
		}
		r := plan.Request{Action: cmd, Target: target, Config: o.config, Tag: o.tag, Commit: o.commit, Candidate: o.candidate, Reconciled: o.reconciled}
		if o.config != "" && cmd != "init" && cmd != "join" {
			return nil, 1, errors.New("bootstrap settings apply only to init and join")
		}
		if cmd == "prepare" {
			for _, p := range o.roots {
				if !filepath.IsAbs(p) {
					return nil, 1, errors.New("use absolute catalogue paths")
				}
			}
			r.Catalogs = o.roots
		}
		p, routine, e := control.Stage(ctx, r, version, o.interactive)
		if routine && e == nil {
			return verifiedUpdate{p}, 0, nil
		}
		return p, 0, e
	}
	return nil, 1, errors.New("unknown command")
}

type report struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Host          string              `json:"host"`
	Findings      []discovery.Finding `json:"findings"`
	snapshot      *discovery.Snapshot
}
