// Command stacksmith operates a single Linux host or a named fleet.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/j2-ms/stacksmith"
	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/filter"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/rollout"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

var version = "dev"

const help = `Stacksmith   /   infrastructure for humans and agents

  Observe   discover · status · doctor · brief · export · verify [app]
  Remote    inspect <user@tailnet-host> · doctor <user@tailnet-host>
            inspect --fleet              Read-only, no install
  Catalogue catalog list · catalog search <term> · secrets list <app>
  Prepare   adopt [component] · init server|combined|filter · join <server>
            prepare <app> · maintenance install|enable · update [server]
            backup <app> · restore <app> · recover <app>@<snapshot>
            egress init|verify
  CLI       update cli --tag vX.Y.Z --commit <reviewed 40-character SHA>
            Plan a local Linux CLI replacement from a signed release
            licenses                     Show the license and third-party notices

  Host changes start with a plan. Review it, then run apply --plan <id>.
  Example   stacksmith plan adopt --component maintenance --json
  Rollout   rollout start:<canary> · status · next · approve:<id> · resume

  --json                       One machine-readable result, no prompts
  --catalog <absolute path>    Local catalogue, repeatable
  --config <absolute path>     Private bootstrap settings
  --inventory <path>           Fleet inventory (default fleet.yml)
  --host <name> | --fleet      SSH using known host keys
  --plan                       Only prepare the reviewable plan
  --version                    Build version
`

type options struct {
	args, remote, roots         []string
	asJSON, all, preview        bool
	id, config, inventory, host string
	tag, commit                 string
}

func parse(args []string) (options, error) {
	o := options{inventory: "fleet.yml"}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") && a != "--catalog" {
			if seen[a] {
				return o, errors.New("duplicate option")
			}
			seen[a] = true
		}
		switch a {
		case "--json":
			o.asJSON = true
		case "--fleet":
			o.all = true
		case "--inventory", "--host", "--config", "--catalog", "--component", "--tag", "--commit":
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "-") || args[i] == "" {
				return o, errors.New("missing option value")
			}
			v := args[i]
			switch a {
			case "--tag":
				o.tag = v
				continue
			case "--commit":
				o.commit = v
				continue
			case "--inventory":
				o.inventory = v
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
					return o, errors.New("--component follows adopt")
				}
				o.args = append(o.args, v)
			}
			o.remote = append(o.remote, a, v)
		case "--plan":
			o.remote = append(o.remote, a)
			if len(o.args) > 0 && o.args[0] == "apply" {
				i++
				if i >= len(args) || !plan.ValidID.MatchString(args[i]) {
					return o, errors.New("apply requires a plan ID")
				}
				o.id = args[i]
				o.remote = append(o.remote, o.id)
			} else {
				o.preview = true
			}
		case "--help", "-h":
			o.args = []string{"help"}
			return o, nil
		case "--version":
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
	command := o.args
	if len(command) > 0 && command[0] == "plan" {
		command = command[1:]
	}
	if len(command) > 0 && command[0] == "licenses" {
		if len(o.args) != 1 || o.host != "" || o.all || o.config != "" || len(o.roots) != 0 {
			return o, errors.New("licenses accepts only --json")
		}
	}
	if len(command) >= 2 && command[0] == "update" && command[1] == "cli" {
		if len(command) != 2 || o.host != "" || o.all || o.config != "" || len(o.roots) != 0 {
			return o, errors.New("update cli accepts only local release options")
		}
		if err := cliupdate.Validate(o.tag, o.commit); err != nil {
			return o, err
		}
	} else if o.tag != "" || o.commit != "" {
		return o, errors.New("--tag and --commit require update cli")
	}
	if o.all && o.host != "" {
		return o, errors.New("select one host or the whole fleet")
	}
	if seen["--inventory"] && !o.all && o.host == "" && (len(o.args) == 0 || o.args[0] != "rollout") {
		return o, errors.New("select --host or --fleet with --inventory")
	}
	if o.preview && (len(o.args) == 0 || !slices.Contains([]string{"plan", "adopt", "init", "join", "prepare", "maintenance", "update", "backup", "restore", "recover", "egress"}, o.args[0])) {
		return o, errors.New("--plan requires a host change")
	}
	if len(o.args) > 0 && o.args[0] == "doctor" && len(o.args) > 1 && (o.host != "" || o.all) {
		return o, errors.New("choose one inspection method")
	}
	return o, nil
}
func terminal(f *os.File) bool {
	st, e := f.Stat()
	return e == nil && st.Mode()&os.ModeCharDevice != 0
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	code := execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}
func execute(ctx context.Context, args []string, out, errOut io.Writer) int {
	o, err := parse(args)
	if err == nil && len(o.args) == 0 {
		if !o.asJSON && terminal(os.Stdin) && terminal(os.Stdout) && !o.all && o.host == "" {
			return menu(ctx, os.Stdin, out, errOut, runtime.GOOS != "linux", o.roots)
		}
		o.args = []string{"status"}
		o.remote = []string{"status"}
	}
	if err == nil {
		result, code, e := dispatch(ctx, o)
		if e == nil {
			if o.asJSON {
				if json.NewEncoder(out).Encode(result) != nil {
					return 1
				}
			} else {
				render(out, result)
			}
			return code
		}
		err = e
	}
	if slices.Contains(args, "--json") {
		_ = json.NewEncoder(out).Encode(map[string]any{"schemaVersion": 1, "error": map[string]any{"code": "operation.failed", "message": err.Error()}})
	} else {
		fmt.Fprintln(errOut, "Stacksmith ·", clean(err.Error()))
	}
	return 1
}
func dispatch(ctx context.Context, o options) (any, int, error) {
	if o.args[0] == "licenses" {
		if o.asJSON {
			return map[string]any{"schemaVersion": 1, "spdx": "Apache-2.0", "license": stacksmith.License, "notice": stacksmith.Notice}, 0, nil
		}
		return stacksmith.License + "\n" + stacksmith.Notice, 0, nil
	}
	if o.args[0] == "rollout" {
		if o.preview || o.host != "" || o.all || len(o.args) != 2 || o.config != "" || len(o.roots) != 0 {
			return nil, 1, errors.New("use rollout start:<canary>, status, next, approve:<id> or resume with --inventory")
		}
		inv, e := fleet.Read(o.inventory)
		if e != nil {
			return nil, 1, e
		}
		x, e := rollout.Run(ctx, inv, o.args[1])
		return x, 0, e
	}
	if o.all || o.host != "" {
		inv, e := fleet.Read(o.inventory)
		if e != nil {
			return nil, 1, e
		}
		if o.args[0] == "inspect" {
			if len(o.args) != 1 {
				return nil, 1, errors.New("use inventory addresses or a single SSH destination")
			}
			return inspectFleet(ctx, inv, o.host, discovery.Observe)
		}
		rows, e := fleet.Run(ctx, inv, o.host, o.remote)
		code := 0
		for _, r := range rows {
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
		if !slices.Contains([]string{"adopt", "init", "join", "prepare", "maintenance", "update", "backup", "restore", "recover", "egress"}, args[0]) {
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
	if len(o.roots) == 0 {
		root, e := os.Getwd()
		if e != nil {
			return nil, 1, e
		}
		o.roots = []string{root}
	}
	switch cmd {
	case "help":
		return help, 0, nil
	case "inspect":
		s, e := discovery.Observe(ctx, target)
		return s, 2, e
	case "version":
		return map[string]any{"schemaVersion": 1, "version": version}, 0, nil
	case "socket-filter":
		if len(args) != 1 || o.preview || o.asJSON {
			return nil, 1, errors.New("socket-filter requires systemd socket activation")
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
		if len(args) != 1 || o.preview || o.id == "" || o.config != "" {
			return nil, 1, errors.New("expected apply --plan <id>")
		}
		r, e := control.Apply(ctx, o.id)
		return r, 0, e
	case "status", "discover", "export", "doctor", "verify", "brief":
		if target != "" && cmd == "doctor" {
			if o.preview {
				return nil, 1, errors.New("doctor is read-only")
			}
			s, e := discovery.Observe(ctx, target)
			return report{1, s.Host, discovery.Diagnose(s)}, 2, e
		}
		if target != "" && cmd != "verify" {
			return nil, 1, errors.New("unexpected target")
		}
		if target != "" {
			p, e := catalog.Plan(o.roots, target, control.ServiceBase)
			if e != nil {
				return nil, 1, e
			}
			return p, 0, catalog.Verify(p)
		}
		s, e := discovery.Collect(ctx)
		if e != nil {
			return nil, 1, e
		}
		code := 0
		if !s.Docker || len(s.Issues) > 0 {
			code = 2
		}
		if cmd == "doctor" || cmd == "verify" || cmd == "brief" {
			f := append(discovery.Diagnose(s), adopt.Drift(s)...)
			for _, item := range f {
				if item.Status == "failed" || item.Status == "unverified" {
					code = 2
				}
			}
			if cmd == "brief" {
				return summarize(s, f), code, nil
			}
			return report{1, s.Host, f}, code, nil
		}
		if cmd == "export" {
			apps := []string{}
			for _, c := range s.Containers {
				if c.Kind == "other" && c.Project != "" && !slices.Contains(apps, c.Project) {
					apps = append(apps, c.Project)
				}
			}
			return fleet.Inventory{SchemaVersion: 1, Hosts: map[string]fleet.Host{s.Host: {Address: s.Host, Role: s.Role, Applications: apps}}}, code, nil
		}
		return s, code, nil
	case "init", "join", "adopt", "prepare", "maintenance", "update", "backup", "restore", "recover", "egress":
		r := plan.Request{Action: cmd, Target: target, Config: o.config, Tag: o.tag, Commit: o.commit}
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
		p, e := control.Stage(ctx, r)
		return p, 0, e
	}
	return nil, 1, errors.New("unknown command; see stacksmith --help")
}

type report struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Host          string              `json:"host"`
	Findings      []discovery.Finding `json:"findings"`
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r >= 127 && r < 160 {
			return -1
		}
		return r
	}, s)
}
func render(out io.Writer, x any) {
	line := func(format string, a ...any) { fmt.Fprintln(out, clean(fmt.Sprintf(format, a...))) }
	switch v := x.(type) {
	case string:
		fmt.Fprint(out, v)
	case []fleet.Result:
		for _, r := range v {
			if r.Error != "" {
				line("  ×  %s   %s", r.Name, r.Error)
				continue
			}
			var s discovery.Snapshot
			if json.Unmarshal(r.Output, &s) == nil && s.Host != "" && s.Role != "" {
				line("  %-24s  %-10s  %3d containers    %s", r.Name, s.Role, len(s.Containers), s.Maintenance.Schedule)
				for _, issue := range s.Issues {
					line("     ?  %s", issue)
				}
			} else {
				line("  %s   exit %d", r.Name, r.Code)
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				_ = enc.Encode(r.Output)
			}
		}
	case discovery.Snapshot:
		line("Stacksmith  /  %s   ·   %s/%s   ·   %s", v.Host, v.OS, v.Arch, v.Role)
		line("  %d containers   ·   maintenance installed %t   ·   tailnet connected %t", len(v.Containers), v.Maintenance.Installed, v.Tailscale.Connected)
		if v.Maintenance.Installed {
			line("  Schedule %s   ·   server auto-update %t", v.Maintenance.Schedule, v.Maintenance.PortainerAutoUpdate)
		}
		for _, c := range v.Containers {
			line("  %-32s  %-12s  %s   %s", c.Name, c.State, c.Owner, c.Image)
		}
		for _, issue := range v.Issues {
			line("  ?  %s", issue)
		}
	case report:
		line("Stacksmith  /  %s   ·   health and access", v.Host)
		for _, f := range v.Findings {
			line("  %s  %s    %s", map[string]string{"failed": "×", "recommendation": "!", "passed": "✓", "unverified": "?"}[f.Status], f.Resource, f.ID)
			line("     %s", f.Message)
		}
	case []catalog.Entry:
		for _, e := range v {
			line("  %-26s  %-15s  %s", e.ID, e.Access, e.Name)
		}
		line("%d apps   ·   stacksmith prepare <id> --plan", len(v))
	case catalog.Preparation:
		line("Stacksmith  /  %s   ·   %s", v.Entry.Name, v.Entry.Access)
		line("  Compose   %s", v.Entry.ComposePath)
		if len(v.Entry.Requires) > 0 {
			line("  Needs     %s", strings.Join(v.Entry.Requires, ", "))
		}
		if len(v.Secrets) > 0 {
			line("  Generated names   %s", strings.Join(v.Secrets, ", "))
		}
		if len(v.Inputs) > 0 {
			line("  Supply privately  %s", strings.Join(v.Inputs, ", "))
		}
		if v.Handoff != "" {
			line("  Private handoff   %s", v.Handoff)
		}
		if len(v.Secrets) == 0 && len(v.Inputs) == 0 {
			line("  No variables declared in this descriptor. Check the application guide.")
		}
		line("  Recovery  %s", v.Entry.Backup)
	case plan.Plan:
		line("Stacksmith  /  %s    ·    %s %s", v.Host, v.Request.Action, v.Request.Target)
		for _, a := range v.Impact.Changes {
			line("  +  %s", a)
		}
		for _, a := range v.Impact.Preserves {
			line("  =  %s", a)
		}
		for _, a := range v.Impact.Restarts {
			line("  ↻  %s", a)
		}
		line("  Downtime   %s", v.Impact.Downtime)
		line("  Recovery   %s", v.Impact.Recovery)
		if v.Impact.BackupRequired {
			line("  !  Verified backup required")
		}
		for _, a := range v.Impact.Verification {
			line("  ?  %s", a)
		}
		line("Review before %s. No resources changed.", v.Expires.Format(time.RFC3339))
		line("  stacksmith apply --plan %s", v.ID)
	case control.Receipt:
		line("✓  %s %s   ·   %s on %s", v.Action, v.Target, v.Status, v.Host)
		if v.Action == "update" && v.Target == "cli" {
			line("  Confirm %s with /usr/local/bin/stacksmith --version", v.Tag)
			line("  Previous executable   %s", v.Previous)
			return
		}
		switch v.Action {
		case "prepare":
			line("  Verify with stacksmith verify %s using the same catalogue", v.Target)
		case "adopt", "init", "join", "maintenance", "update":
			line("  Next   stacksmith doctor")
		}
	default:
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(x)
	}
}
func menu(ctx context.Context, in io.Reader, out, errOut io.Writer, workstation bool, roots []string) int {
	input := bufio.NewReader(in)
	read := func(label string) string {
		fmt.Fprint(out, label)
		s, _ := input.ReadString(10)
		return strings.TrimSpace(s)
	}
	if workstation {
		fmt.Fprint(out, "\n  ▰  Stacksmith    /    Operator workstation\n\n  1   Inspect a host over Tailscale\n  2   Check health and access\n  3   Inspect a fleet\n  4   Browse applications\n  5   Show deployment inputs\n  6   Command reference\n\n")
		var args []string
		switch choice := read("  Choose [1]  "); choice {
		case "", "1", "2":
			host := read("  Tailscale SSH destination (user@host)  ")
			if host == "" || strings.HasPrefix(host, "-") {
				return 1
			}
			cmd := "inspect"
			if choice == "2" {
				cmd = "doctor"
			}
			args = []string{cmd, host}
		case "3":
			file := read("  Inventory path [fleet.local.yml]  ")
			if file == "" {
				file = "fleet.local.yml"
			}
			args = []string{"inspect", "--fleet", "--inventory", file}
		case "4", "5":
			if len(roots) == 0 {
				if root := read("  Absolute catalogue path [current directory]  "); root != "" {
					roots = []string{root}
				}
			}
			args = []string{"catalog", "list"}
			if choice == "5" {
				args = []string{"secrets", "list", read("  Application ID  ")}
			}
			for _, root := range roots {
				args = append(args, "--catalog", root)
			}
		case "6":
			args = []string{"help"}
		default:
			return 1
		}
		return execute(ctx, args, out, errOut)
	}
	fmt.Fprint(out, "\n  ▰  Stacksmith    /    Host toolkit\n\n")
	choices := [][]string{{"status"}, {"doctor"}, {"plan", "adopt"}, {"catalog", "list"}, {"plan", "prepare"}, {"plan", "init"}, {"plan", "join"}, {"plan", "update"}, {"help"}}
	names := []string{"Inspect this host", "Check health and access", "Adopt an installation", "Browse applications", "Prepare an app", "Set up a host", "Join a management server", "Review infrastructure updates", "Command reference"}
	for i, n := range names {
		fmt.Fprintf(out, "  %d   %s\n", i+1, n)
	}
	choice := read("\n  Choose [1]  ")
	if choice == "" {
		choice = "1"
	}
	if len(choice) != 1 || choice[0] < '1' || choice[0] > '9' {
		return 1
	}
	args := choices[choice[0]-'1']
	switch choice {
	case "3":
		if component := read("  Component (portainer, agent, traefik, maintenance, applications) [all]  "); component != "" {
			args = append(args, component)
		}
	case "5":
		args = append(args, read("  Application ID  "))
	case "6":
		args = append(args, read("  Role (server, combined, filter)  "))
	case "7":
		args = append(args, read("  Management hostname  "))
	case "8":
		switch read("  Type server for a backed-up Portainer upgrade, or press Enter for routine maintenance  ") {
		case "server":
			args = append(args, "server")
		case "":
		default:
			return 1
		}
	}
	o, e := parse(args)
	if e != nil {
		fmt.Fprintln(errOut, clean(e.Error()))
		return 1
	}
	o.roots = roots
	x, code, e := dispatch(ctx, o)
	if e != nil {
		fmt.Fprintln(errOut, clean(e.Error()))
		return 1
	}
	render(out, x)
	if p, ok := x.(plan.Plan); ok && read("  Type apply to proceed, or Enter to leave the plan for review  ") == "apply" {
		return execute(ctx, []string{"apply", "--plan", p.ID}, out, errOut)
	}
	return code
}
