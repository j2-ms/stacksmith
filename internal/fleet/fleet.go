// Package fleet uses an existing SSH identity and a fixed remote executable.
// Inventory data cannot supply arbitrary commands or SSH options.
package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

type Host struct {
	Address      string   `json:"address" yaml:"address"`
	Role         string   `json:"role" yaml:"role"`
	Applications []string `json:"applications,omitempty" yaml:"applications"`
	// Local evidence about this export only. Never load it from an
	// inventory or remote response, or write it into a proposal.
	partialExport        bool
	exportIssue          string
	retainedApplications []string
}
type Inventory struct {
	SchemaVersion int             `json:"schemaVersion" yaml:"schemaVersion"`
	Hosts         map[string]Host `json:"hosts" yaml:"hosts"`
}

var sshName = regexp.MustCompile(`^([a-z_][a-z0-9_-]*@)?[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)
var word = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}$`)
var argument = regexp.MustCompile(`^[a-zA-Z0-9@/._=-]{1,1000}$`)

func ValidName(name string) bool { return word.MatchString(name) }

func ValidArgument(value string) bool { return argument.MatchString(value) }

func Read(path string) (Inventory, error) {
	var inv Inventory
	f, e := os.Open(path)
	if e != nil {
		return inv, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1048577))
	if e != nil {
		return inv, e
	}
	if len(b) > 1048576 {
		return inv, errors.New("invalid fleet file size")
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if d.Decode(&inv) != nil || d.Decode(&struct{}{}) != io.EOF {
		return inv, errors.New("invalid v1 fleet inventory")
	}
	return inv, inv.Validate()
}

// Validate checks both parsed inventories and proposals before an operator
// saves one. An observed unknown role cannot select a fleet destination.
func (inv Inventory) Validate() error {
	if inv.SchemaVersion != 1 || len(inv.Hosts) == 0 {
		return errors.New("invalid v1 fleet inventory")
	}
	seen := map[string]bool{}
	for n, h := range inv.Hosts {
		if !ValidName(n) || !sshName.MatchString(h.Address) || seen[h.Address] || !knownRole(h.Role) {
			return errors.New("invalid or duplicate fleet host")
		}
		seen[h.Address] = true
		for _, app := range h.Applications {
			if !ValidName(app) {
				return errors.New("invalid application ID")
			}
		}
	}
	return nil
}

func knownRole(role string) bool {
	return slices.Contains([]string{"agent", "server", "combined"}, role)
}

type Result struct {
	Name   string          `json:"name"`
	Role   string          `json:"expectedRole"`
	Code   int             `json:"exitCode"`
	Output json.RawMessage `json:"output,omitempty"`
	Error  string          `json:"error,omitempty"`
	// A locally recognized preview error is for human advice only. Never
	// relay the peer's message or change the established machine response.
	PreviewFailure error `json:"-"`
}

const NotStarted = "Interrupted before this host was checked. No connection requested."

// Keep the original selection with interrupted reads. Never re-read a file
// that could now name different hosts to find out which ones remain.
func (inv Inventory) Unchecked(names []string) []Result {
	rows := make([]Result, 0, len(names))
	for _, name := range names {
		rows = append(rows, Result{Name: name, Role: inv.Hosts[name].Role, Code: 1, Error: NotStarted})
	}
	return rows
}

func Run(ctx context.Context, inv Inventory, name string, args []string) ([]Result, error) {
	return RunWithDiagnostics(ctx, inv, name, args, nil)
}

// RunWithDiagnostics accepts only caller-supplied local errors as reasons
// for a failed preview. A response can never supply text or a command.
func RunWithDiagnostics(ctx context.Context, inv Inventory, name string, args []string, known []error) ([]Result, error) {
	if len(args) == 0 {
		return nil, errors.New("supply a fleet command")
	}
	if name == "" && !slices.Contains([]string{"status", "discover", "doctor", "brief", "export", "verify", "plan"}, args[0]) {
		return nil, errors.New("use an explicit host for changes")
	}
	if !slices.Contains([]string{"status", "discover", "doctor", "brief", "export", "verify", "plan", "apply", "catalog", "secrets"}, args[0]) {
		return nil, errors.New("unsupported remote operation")
	}
	for _, arg := range args {
		if !ValidArgument(arg) || slices.Contains([]string{"--host", "--fleet", "--inventory"}, arg) {
			return nil, errors.New("unsupported remote argument")
		}
	}
	if args[0] == "apply" && (len(args) != 3 || args[1] != "--plan" || !plan.ValidID.MatchString(args[2])) {
		return nil, errors.New("apply requires one reviewed full plan ID")
	}
	names := []string{}
	for n := range inv.Hosts {
		if name == "" || n == name {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("unknown inventory host")
	}
	sort.Strings(names)
	out := []Result{}
	for i, n := range names {
		if ctx.Err() != nil {
			if name == "" {
				out = append(out, inv.Unchecked(names[i:])...)
			}
			return out, ctx.Err()
		}
		h := inv.Hosts[n]
		r := Result{Name: n, Role: h.Role, Code: 1}
		t, cancel := context.WithTimeout(ctx, 30*time.Minute)
		cmd := exec.CommandContext(t, "ssh", "-T", "-oBatchMode=yes", "-oConnectTimeout=10", "-oClearAllForwardings=yes", "-oForwardAgent=no", "-oStrictHostKeyChecking=yes", "--", h.Address, "/usr/local/bin/stacksmith "+strings.Join(args, " ")+" --json")
		cmd.WaitDelay = time.Second
		var buf capped
		cmd.Stdout = &buf
		if cmd.Start() != nil {
			r.Error = "Could not start local ssh. No remote request sent. Check that the SSH client is installed and on PATH."
			if t.Err() != nil {
				r.Error = "Interrupted before SSH started. No remote request sent."
			}
			cancel()
			out = append(out, r)
			continue
		}
		// Apply can change the host as soon as SSH starts. Inspections
		// and previews need a progress line only when a host is slow.
		phase := "Running " + args[0] + " over SSH on " + n
		var e error
		if args[0] == "apply" {
			progress.Step(ctx, phase)
			e = cmd.Wait()
		} else {
			progress.Report(ctx, phase)
			done := progress.Wait(ctx, phase)
			e = cmd.Wait()
			done()
		}
		cause := t.Err()
		cancel()
		if cmd.ProcessState != nil {
			r.Code = cmd.ProcessState.ExitCode()
		}
		if e != nil && r.Code != 2 || buf.overflow || !json.Valid(buf.Bytes()) ||
			args[0] == "apply" && (r.Code != 0 || !confirmedReceipt(buf.Bytes(), n, args[2])) {
			switch {
			case args[0] == "apply":
				r.Error = "apply outcome uncertain. Check the host and /var/lib/stacksmith/operations.jsonl before acting. Do not replay"
			case cause == context.Canceled:
				r.Error = "Interrupted during SSH. No result confirmed."
			case cause == context.DeadlineExceeded:
				r.Error = "SSH timed out. Check connectivity to the selected host."
			case r.Code == 1 && !buf.overflow && appCheckFailed(buf.Bytes(), args):
				r.Error = "Application files unverified. Check the catalogue and any managed files on this host. Deployment and runtime health unchecked."
			default:
				r.Error = "Could not confirm the SSH response. Check access and the installed CLI on this host."
				if len(known) > 0 && args[0] == "plan" && r.Code == 1 && !buf.overflow {
					r.PreviewFailure = previewFailure(buf.Bytes(), known)
				}
			}
			r.Code = 1
		} else {
			r.Output = buf.Bytes()
			r.validateObservation(args)
		}
		out = append(out, r)
	}
	return out, nil
}

func confirmedReceipt(data []byte, host, id string) bool {
	var receipt struct {
		SchemaVersion            int
		Host, ID, Status, Action string
	}
	return json.Unmarshal(data, &receipt) == nil && receipt.SchemaVersion == 1 && receipt.Host == host &&
		receipt.ID == id && receipt.Status == "applied" && receipt.Action != ""
}

type capped struct {
	bytes.Buffer
	overflow bool
}

func (b *capped) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		b.overflow = true
		return 0, errors.New("remote output too large")
	}
	return b.Buffer.Write(p)
}
func (b *capped) ReadFrom(r io.Reader) (int64, error) { return io.Copy(struct{ io.Writer }{b}, r) }
