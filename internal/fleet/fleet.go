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

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

type Host struct {
	Address      string   `json:"address" yaml:"address"`
	Role         string   `json:"role" yaml:"role"`
	Applications []string `json:"applications,omitempty" yaml:"applications"`
}
type Inventory struct {
	SchemaVersion int             `json:"schemaVersion" yaml:"schemaVersion"`
	Hosts         map[string]Host `json:"hosts" yaml:"hosts"`
}

var word = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}$`)
var argument = regexp.MustCompile(`^[a-zA-Z0-9@/._=-]{1,1000}$`)

func Read(path string) (Inventory, error) {
	var inv Inventory
	f, e := os.Open(path)
	if e != nil {
		return inv, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1048577))
	if e != nil || len(b) > 1048576 {
		return inv, errors.New("invalid fleet file size")
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if d.Decode(&inv) != nil || d.Decode(&struct{}{}) != io.EOF || inv.SchemaVersion != 1 || len(inv.Hosts) == 0 {
		return inv, errors.New("invalid v1 fleet inventory")
	}
	seen := map[string]bool{}
	for n, h := range inv.Hosts {
		if !word.MatchString(n) || !discovery.ValidDestination(h.Address) || seen[h.Address] || !slices.Contains([]string{"agent", "server", "combined"}, h.Role) {
			return inv, errors.New("invalid or duplicate fleet host")
		}
		seen[h.Address] = true
		for _, app := range h.Applications {
			if !word.MatchString(app) {
				return inv, errors.New("invalid application ID")
			}
		}
	}
	return inv, nil
}

type Result struct {
	Name   string          `json:"name"`
	Role   string          `json:"expectedRole"`
	Code   int             `json:"exitCode"`
	Output json.RawMessage `json:"output,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func Run(ctx context.Context, inv Inventory, name string, args []string) ([]Result, error) {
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
		if !argument.MatchString(arg) || slices.Contains([]string{"--host", "--fleet", "--inventory"}, arg) {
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
	for _, n := range names {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		h := inv.Hosts[n]
		progress.Report(ctx, "Running "+args[0]+" over SSH on "+n)
		r := Result{Name: n, Role: h.Role, Code: 1}
		t, cancel := context.WithTimeout(ctx, 30*time.Minute)
		cmd := exec.CommandContext(t, "ssh", "-T", "-oBatchMode=yes", "-oConnectTimeout=10", "-oClearAllForwardings=yes", "-oForwardAgent=no", "-oStrictHostKeyChecking=yes", "--", h.Address, "/usr/local/bin/stacksmith "+strings.Join(args, " ")+" --json")
		cmd.WaitDelay = time.Second
		var buf capped
		cmd.Stdout = &buf
		e := cmd.Run()
		cancel()
		if cmd.ProcessState != nil {
			r.Code = cmd.ProcessState.ExitCode()
		}
		if e != nil && r.Code != 2 || !json.Valid(buf.Bytes()) ||
			args[0] == "apply" && (r.Code != 0 || !confirmedReceipt(buf.Bytes(), n, args[2])) {
			r.Error = "remote command failed or returned invalid data"
			if args[0] == "apply" {
				r.Error = "apply outcome uncertain. Check the host and /var/lib/stacksmith/operations.jsonl before acting. Do not replay"
			}
			r.Code = 1
		} else if !matchesObservation(buf.Bytes(), r, args) {
			r.Error = "unexpected response. Check the inventory, host identity and installed version"
			r.Code = 1
		} else {
			r.Output = buf.Bytes()
		}
		out = append(out, r)
	}
	return out, nil
}

// Validate observations before counting successes or handing the rows to
// automation. An unreachable Docker daemon leaves the role unknown.
func matchesObservation(data []byte, r Result, args []string) bool {
	switch args[0] {
	case "discover", "status":
		var s discovery.Snapshot
		if json.Unmarshal(data, &s) != nil || s.SchemaVersion != 1 || s.Host != r.Name || s.Containers == nil {
			return false
		}
		if !s.Docker {
			return r.Code == 2 && (s.Role == "unknown" || s.Role == r.Role)
		}
		return s.Role == r.Role
	case "verify":
		if len(args) > 1 { // Application verification returns a preparation, not a host report.
			return true
		}
		fallthrough
	case "doctor":
		var report struct {
			SchemaVersion int
			Host          string
			Findings      []discovery.Finding
		}
		return json.Unmarshal(data, &report) == nil && report.SchemaVersion == 1 && report.Host == r.Name && report.Findings != nil
	}
	return true
}

func confirmedReceipt(data []byte, host, id string) bool {
	var receipt struct {
		SchemaVersion            int
		Host, ID, Status, Action string
	}
	return json.Unmarshal(data, &receipt) == nil && receipt.SchemaVersion == 1 && receipt.Host == host &&
		receipt.ID == id && receipt.Status == "applied" && receipt.Action != ""
}

type capped struct{ bytes.Buffer }

func (b *capped) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		return 0, errors.New("remote output too large")
	}
	return b.Buffer.Write(p)
}
func (b *capped) ReadFrom(r io.Reader) (int64, error) { return io.Copy(struct{ io.Writer }{b}, r) }
