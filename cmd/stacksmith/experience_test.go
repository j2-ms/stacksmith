package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/rollout"
)

func TestOfflineCheckAfterUnconfirmedCLIUpdate(t *testing.T) {
	for _, r := range []control.Receipt{
		{Action: "update", Target: "cli"},
		{Action: "update", Target: "server"},
		{Action: "uninstall", Target: "cli"},
		{},
	} {
		var diag bytes.Buffer
		p := printer{out: &diag, width: 20, ascii: true}
		p.applyFailure(options{args: []string{"apply"}}, r, &control.ApplyError{Host: "cedar", Dispatched: true})
		want := r.Action == "update" && r.Target == "cli"
		if strings.HasSuffix(diag.String(), "\nsudo stacksmith-recover\n") != want {
			t.Errorf("after %s %s: %s", r.Action, r.Target, diag.String())
		}
	}
}

func TestHelpAndVersionShortFlags(t *testing.T) {
	run := func(command string) string {
		t.Helper()
		var out, diag bytes.Buffer
		if code := execute(t.Context(), strings.Fields(command), &out, &diag); code != 0 || diag.Len() != 0 || out.Len() == 0 {
			t.Fatalf("%q: exit %d, stdout %q, stderr %q", command, code, out.String(), diag.String())
		}
		return out.String()
	}
	for _, tc := range []struct{ short, long string }{
		{"-h", "--help"},
		{"update cli -h", "update cli --help"},
		{"-v", "--version"},
		{"-v -h", "--version --help"},
		{"status --host probe --inventory missing.yml -v", "--version"},
	} {
		for _, suffix := range []string{"", " --json"} {
			if got, want := run(tc.short+suffix), run(tc.long+suffix); got != want {
				t.Errorf("%q and %q differ: %q vs %q", tc.short+suffix, tc.long+suffix, got, want)
			}
		}
	}
	help := run("-h")
	for _, flags := range []string{"-v or --version", "-h or --help", "--verbose"} {
		if !strings.Contains(help, flags) {
			t.Errorf("missing %q in help", flags)
		}
	}
}

func TestFocusedHelp(t *testing.T) {
	for name, topic := range topics {
		args := append(strings.Fields(name), "--help")
		var out, diag bytes.Buffer
		base, _, _ := strings.Cut(topic.example, " --plan")
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 || !strings.Contains(out.String(), "stacksmith "+base) ||
			!strings.Contains(strings.Join(strings.Fields(out.String()), " "), topic.effect) {
			t.Errorf("%q: %d %s %s", name, code, out.String(), diag.String())
		}
	}
	for _, width := range []int{44, 80} {
		for _, args := range [][]string{nil, {"inspect"}, {"doctor"}} {
			var out bytes.Buffer
			if err := (printer{out: &out, width: width}).help(args, false); err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(out.String(), "\n") {
				if utf8.RuneCountInString(line) > width && !strings.HasPrefix(line, "stacksmith ") && !strings.HasPrefix(line, "https://") {
					t.Errorf("%d columns: %q", width, line)
				}
			}
		}
	}
}

func TestLinuxHelpKeepsWorkstationExecutableOutOfPrivilegedCommands(t *testing.T) {
	for name := range topics {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, executable: func() string { return "./workstation" }}
		if err := p.help(strings.Fields(name), false); err != nil {
			t.Fatal(err)
		}
		s := out.String()
		if strings.Contains(s, "/usr/local/bin/stacksmith ") || strings.Contains(s, "sudo ./workstation") {
			t.Fatal(s)
		}
		for _, line := range strings.Split(s, "\n") {
			if strings.HasPrefix(line, "sudo ") && !strings.HasPrefix(line, "sudo stacksmith ") && !strings.HasPrefix(line, "sudo stacksmith-recover") {
				t.Fatalf("%s suggested an unexpected privileged command: %s", name, line)
			}
		}
		command, _, _ := strings.Cut(name, " ")
		if slices.Contains([]string{"work", "rollout", "apply", "plan"}, command) && !strings.Contains(s, "\nsudo stacksmith "+command) {
			t.Fatalf("%s needs administrator access: %s", name, s)
		}
	}
}

func TestBriefHelpExplainsInventoryPrivacy(t *testing.T) {
	var out, diag bytes.Buffer
	if execute(t.Context(), []string{"brief", "--help"}, &out, &diag) != 0 || diag.Len() != 0 {
		t.Fatal(out.String(), diag.String())
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, fact := range []string{"omits resource names", "--host or --fleet still identify inventory hosts", "Keep the whole result private", "Share only reviewed counts"} {
		if !strings.Contains(help, fact) {
			t.Fatalf("missing %q in %s", fact, help)
		}
	}
}

func TestRemoteApprovalHelpUsesTheLocalClientAndNamesTheConsequence(t *testing.T) {
	for _, cmd := range []string{"plan", "apply"} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, executable: func() string { return "./workstation" }}
		if err := p.help([]string{cmd}, false); err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(plain, "./workstation "+cmd) || !strings.Contains(plain, "sudo stacksmith "+cmd) ||
			strings.Contains(plain, "sudo ./workstation") || strings.Contains(plain, "[--host NAME]") ||
			cmd == "apply" && !strings.Contains(plain, "start an approved change over SSH") {
			t.Fatal(out.String())
		}
	}
}

func TestShellArgumentQuoting(t *testing.T) {
	for _, tc := range []struct{ arg, posix, powershell string }{
		{"operator@compute", "operator@compute", "operator@compute"},
		{"@fleet", "'@fleet'", "'@fleet'"},
		{"O'Neil", `'O'\''Neil'`, "'O''Neil'"},
		{"O’Neil", "'O’Neil'", "'O’’Neil'"},
		{"my fleet.yml", "'my fleet.yml'", "'my fleet.yml'"},
	} {
		if quoteArg(tc.arg, false) != tc.posix || quoteArg(tc.arg, true) != tc.powershell {
			t.Error(tc)
		}
	}
}

func TestExecutableQuotingAndPrivilegeBoundary(t *testing.T) {
	for _, tc := range []struct {
		path, want string
		windows    bool
	}{
		{"./stacksmith", "./stacksmith", false},
		{"./O'Neil & Co/stacksmith", `'./O'\''Neil & Co/stacksmith'`, false},
		{`.\stacksmith.exe`, `& '.\stacksmith.exe'`, true},
		{`C:\O'Neil & Co\stacksmith.exe`, `& 'C:\O''Neil & Co\stacksmith.exe'`, true},
		{"", "", false},
		{"unsafe\npath", "", true},
		{"unsafe\u202epath", "", false},
		{"unsafe\xff", "", false},
	} {
		if got := shellExecutable(tc.path, tc.windows); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.path, got, tc.want)
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 44, executable: func() string { return "unsafe\npath" }}
	p.command("stacksmith", "doctor", "operator@compute")
	if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Choose the trusted Stacksmith executable") || strings.Contains(out.String(), "unsafe") ||
		strings.Contains(out.String(), "stacksmith doctor") || !strings.Contains(out.String(), "\ndoctor operator@compute\n") {
		t.Fatal(out.String())
	}
	out.Reset()
	p.executable = func() string { return "./private-copy" }
	p.command("sudo", installedCLI, "apply", "--plan", "reviewed")
	p.command("type", "-a", "stacksmith")
	if out.String() != "sudo stacksmith apply --plan reviewed\ntype -a stacksmith\n" {
		t.Fatal(out.String())
	}
}

func TestBootstrapConfigShownForReview(t *testing.T) {
	const config = "/trusted/private bootstrap.yml"
	for _, command := range []string{"init server", "join admin.mydomain.test"} {
		var out bytes.Buffer
		g := guide{ctx: t.Context(), defaults: options{config: config}, input: bufio.NewReader(strings.NewReader("\n\n")), p: printer{out: &out, width: 44}, diag: printer{out: io.Discard}, fresh: func() error { return nil }}
		g.run = func(_ context.Context, o options) (any, int, error) {
			if o.config != config {
				t.Fatal("lost selected settings", o)
			}
			x := plan.New(time.Now(), plan.Request{Action: o.args[1], Target: o.args[2], Config: o.config}, discovery.Snapshot{Host: "test-host"}, nil, plan.Impact{})
			return x, 0, nil
		}
		if err := g.task(strings.Fields("plan " + command)); err != nil && !errors.Is(err, back) {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "\n"+config+"\n") {
			t.Fatal(out.String())
		}
	}
}

func TestJSONAnywhereAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		args string
		code int
	}{
		{"--version --json", 0}, {"status --host probe --inventory missing-fleet.yml --version --json", 0}, {"inspect --help --json", 0}, {"--json --help", 0},
		{"--host invalid --inventory missing status --json", 1}, {"inspect --json", 1},
		{"--bad --json", 1}, {"apply --plan bad --json", 1}, {"uninstall --json", 1},
		{"uninstall cli --host spark --json", 1}, {"plan uninstall cli --fleet --json", 1},
		{"uninstall cli --catalog /tmp --json", 1}, {"uninstall cli --tag v1.2.3 --json", 1},
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(tc.args), &out, &diag)
		var failure struct {
			SchemaVersion int
			Error         struct{ Code string }
		}
		if code != tc.code || !json.Valid(out.Bytes()) || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 || diag.Len() != 0 ||
			(code == 1 && (json.Unmarshal(out.Bytes(), &failure) != nil || failure.SchemaVersion != 1 || failure.Error.Code != "operation.failed")) {
			t.Errorf("%q: %d %q %q", tc.args, code, out.String(), diag.String())
		}
	}
	var out, diag bytes.Buffer
	if code := execute(t.Context(), []string{"inspect", "--help"}, &out, &diag); code != 0 || diag.Len() != 0 ||
		strings.ContainsAny(out.String(), "\x1b·") || strings.Contains(out.String(), "Choose [1]") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestObservationCoverage(t *testing.T) {
	for _, tc := range []struct {
		complete    bool
		count       int
		want, avoid string
	}{
		{false, 0, "Docker inventory unavailable", "0 containers"},
		{false, 2, "Docker inventory incomplete", "0 containers"},
		{true, 0, "0 containers seen", "unavailable"},
		{true, 12, "12 containers seen", "unavailable"},
	} {
		var out bytes.Buffer
		o := options{args: []string{"status"}, host: "compute", inventory: "fleet.yml"}
		s := discovery.Snapshot{Host: "compute", OS: "linux", Docker: tc.complete, Containers: make([]discovery.Container, tc.count)}
		(printer{out: &out, width: 44}).render(s, o, 2)
		for _, want := range []string{tc.want, "compute: Partial inspection (exit 2)", "Tailscale status unknown", "\nstacksmith doctor --host compute --inventory fleet.yml\n"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in %s", want, out.String())
			}
		}
		if strings.Contains(out.String(), tc.avoid) || strings.Contains(out.String(), "disconnected") {
			t.Fatal(out.String())
		}
	}
}

func TestFleetPrioritizesFailuresAndKeepsReadableHosts(t *testing.T) {
	r := report{1, "compute", []discovery.Finding{
		{Status: "passed", ID: "pass", Message: "All good"},
		{Status: "unverified", ID: "gap", Message: "No access"},
		{Status: "failed", ID: "urgent", Resource: "host\x1b\r\n\u202e", Message: "Review listeners."},
	}, nil}
	partial, _ := json.Marshal(r)
	good, _ := json.Marshal(report{1, "server", r.Findings[:1], nil})
	rows := []fleet.Result{{Name: "server", Output: good}, {Name: "compute", Code: 2, Output: partial}, {Name: "lost", Code: 1, Error: "SSH failed"}}
	o := options{args: []string{"doctor"}, verbose: true, inventory: "private fleet.yml", all: true}
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	p.render(rows, o, 1)
	s := out.String()
	prev := -1
	for _, want := range []string{"1 failed, 1 partial, 1 succeeded", "lost: Failed", "compute: Health", "urgent", "gap", "All good", "server: Health"} {
		if i := strings.Index(s, want); i <= prev {
			t.Fatalf("missing or unordered %q: %s", want, s)
		} else {
			prev = i
		}
	}
	if strings.ContainsAny(s, "{}\x1b\r\u202e") || rows[0].Name != "server" {
		t.Fatal(s, rows)
	}
	out.Reset()
	o.verbose = false
	p.render(rows[:2], o, 2)
	if !strings.Contains(out.String(), "\nstacksmith doctor --verbose --fleet --inventory 'private fleet.yml'\n") ||
		strings.Contains(out.String(), "All good") {
		t.Fatal(out.String())
	}
}

func TestBriefAndRolloutStayReadable(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 44, ascii: true}
	o := options{args: []string{"brief"}, verbose: true}
	s := discovery.Snapshot{Host: "private-host", Role: "agent"}
	b := summarize(s, []discovery.Finding{{ID: "inventory.docker", Status: "unverified", Resource: "private-name", Message: "private-text"}})
	p.render(b, o, 2)
	if strings.Contains(out.String(), "private") || !strings.Contains(out.String(), "inventory.docker") || strings.Contains(out.String(), "0 containers") {
		t.Fatal(out.String())
	}
	o = options{args: []string{"rollout", "status"}, inventory: "operators.yml"}
	out.Reset()
	p.render(rollout.Progress{Status: "verification-required", Canary: "spark", Pending: "spark", Version: "1.2.3", Next: "rollout approve:forged"}, o, 0)
	if !strings.Contains(out.String(), "Pending host and batch disagree") || strings.Contains(out.String(), "stacksmith rollout") || strings.Contains(out.String(), "forged") {
		t.Fatal(out.String())
	}
}

func testPlan() plan.Plan {
	return plan.New(time.Now(), plan.Request{Action: "adopt", Target: "maintenance"}, discovery.Snapshot{Host: "test-host"}, nil,
		plan.Impact{Changes: []string{"Record baseline"}, Preserves: []string{"Credentials"}, Restarts: []string{"None"},
			Downtime: "None", Recovery: "Retain journal", BackupRequired: true, Verification: []string{"Check baseline"}})
}

func TestReviewAndFreshDecision(t *testing.T) {
	x := testPlan()
	for _, tc := range []struct {
		input   string
		applied bool
		code    int
	}{
		{"", false, 1}, {"y", false, 1}, {"\nq\n", false, 0}, {"apply\nq\n", false, 0}, {"b\nq\n", false, 0},
		{"n\nq\n", false, 0}, {"No\nq\n", false, 0}, {"record\nq\n", false, 0}, {"yesterday\nq\n", false, 0},
		{"apply " + x.ID + "\nq\n", false, 0}, {"sudo stacksmith apply --plan " + x.ID + "\nq\n", false, 0},
		{"apply " + strings.Repeat("a", 64) + "\nq\n", false, 0}, {"y\n1\nq\n", true, 1}, {"YeS\nq\n", true, 1},
	} {
		var out, diag bytes.Buffer
		g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader("mistake\nmaintenance\n" + tc.input)), p: printer{out: &out, width: 44, color: true}, diag: printer{out: &diag, width: 44}}
		stage, apply, prompts := 0, 0, 0
		g.fresh = func() error {
			prompts++
			if !strings.Contains(out.String(), "\n"+x.ID+"\n") {
				t.Fatal("asked before showing the review")
			}
			return nil
		}
		g.run = func(ctx context.Context, o options) (any, int, error) {
			if slices.Equal(o.args, []string{"status"}) {
				return discovery.Snapshot{Host: "test-host", Docker: true, Containers: []discovery.Container{{Kind: "agent"}}, Maintenance: discovery.Maintenance{
					Installed: true, TimerKnown: true, ConfigKnown: true, ScriptSHA256: strings.Repeat("a", 64),
				}}, 0, nil
			}
			if o.id != "" {
				apply++
				if o.id != x.ID || !strings.Contains(out.String(), "\n"+x.ID+"\n") {
					t.Fatal(o, out.String())
				}
				return nil, 1, &control.ApplyError{Host: x.Host, Dispatched: true}
			}
			if !slices.Equal(o.args, []string{"plan", "adopt", "maintenance"}) {
				t.Fatal(o.args)
			}
			stage++
			return x, 0, nil
		}
		if code := g.startTask(options{args: []string{"adopt"}}, false); code != tc.code || stage != 1 || apply != 0 && !tc.applied || tc.applied && apply != 1 {
			t.Fatal(tc, code, stage, apply, out.String(), diag.String())
		}
		if prompts == 0 || strings.Contains(out.String(), "apply --plan") {
			t.Fatal(out.String())
		}
		for _, want := range []string{"test-host", "Changes", "Preserved", "Credentials", "Restarts", "Downtime", "Recovery", "Verified backup required", "Verification", "\n" + x.ID + "\n", "[y/N]"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s missing %q", out.String(), want)
			}
		}
		if !strings.Contains(diag.String(), "Choose ") || strings.Contains(diag.String(), "Try again") ||
			tc.applied && (!strings.Contains(diag.String(), sudoCLI+"work "+x.ID) || !strings.Contains(diag.String(), "Do not replay")) ||
			!tc.applied && !strings.Contains(out.String(), "Saved the review") {
			t.Fatal(out.String(), diag.String())
		}
	}
}

func TestWorkstationCorrectionsAndDuplicateSource(t *testing.T) {
	roots := []string{t.TempDir(), t.TempDir()}
	for _, root := range roots {
		dir := filepath.Join(root, "app")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, contents := range map[string]string{"stacksmith.yml": "schemaVersion: 1\nname: App\naccess: private\nbackup: app\n", ".env.example": "", "docker-compose.yml": "services: {}\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	var out, diag bytes.Buffer
	o := options{args: []string{"catalog"}, roots: roots}
	g := newGuide(t.Context(), strings.NewReader("typo\n*\n0\n9\n2\n\n"), printer{out: &out, width: 96}, printer{out: &diag, width: 96}, o)
	code := g.startTask(o, true)
	if code != 0 || !strings.Contains(out.String(), roots[1]) || !strings.Contains(out.String(), "Source and Compose file") || strings.Count(diag.String(), "Choose a listed") != 2 {
		t.Fatal(code, out.String(), diag.String())
	}
	out.Reset()
	diag.Reset()
	code = execute(t.Context(), []string{"secrets", "list", "app", "--catalog", roots[0], "--catalog", roots[1]}, &out, &diag)
	if code != 1 || !strings.Contains(diag.String(), "stacksmith catalog search app --catalog") || !strings.Contains(diag.String(), roots[1]) {
		t.Fatal(code, diag.String())
	}
	if _, err := catalog.Describe(roots, "app", "/srv"); !errors.Is(err, catalog.ErrAmbiguous) {
		t.Fatal(err)
	}
}

func TestCommandsHonorScope(t *testing.T) {
	x := testPlan()
	var out bytes.Buffer
	p := printer{out: &out, width: 44, color: true}
	o := options{args: []string{"plan", "adopt", "maintenance"}, host: x.Host, inventory: "fleet.local.yml"}
	data, _ := json.Marshal(x)
	p.render([]fleet.Result{{Name: x.Host, Output: data}}, o, 0)
	if !strings.Contains(out.String(), "\nstacksmith apply --plan "+x.ID+" --host test-host --inventory fleet.local.yml\n") {
		t.Fatal(out.String())
	}
	out.Reset()
	p.receipt(control.Receipt{Action: "prepare", Target: "app", Status: "applied", Catalogs: []string{"/catalogue one", "/srv/other"}}, options{})
	if !strings.Contains(out.String(), "\nsudo stacksmith verify app --catalog '/catalogue one' --catalog /srv/other\n") {
		t.Fatal(out.String())
	}
	out.Reset()
	p.command("stacksmith", "doctor", "host\nother")
	if strings.Contains(out.String(), "stacksmith doctor") {
		t.Fatal("printed a modified target")
	}
}

// Run the real workstation guide in the Linux PTY fixture without a runtime
// platform override or a test mode in the shipping binary.
func TestWorkstationPTY(t *testing.T) {
	if os.Getenv("STACKSMITH_TEST_WORKSTATION") != "1" {
		t.Skip("run via tests/terminal.py")
	}
	ctx, cancel := signal.NotifyContext(t.Context(), os.Interrupt)
	defer cancel()
	end := slices.Index(os.Args, "--")
	if end < 0 {
		t.Fatal("missing task")
	}
	o, err := parse(os.Args[end+1:])
	if err != nil {
		t.Fatal(err)
	}
	o.ascii = o.ascii || os.Getenv("STACKSMITH_TEST_ASCII") == "1"
	p, interactive := console(os.Stdout, os.Stderr, o)
	if !interactive {
		t.Fatal("expected a terminal")
	}
	diag := p
	diag.out = os.Stderr
	ctx = progress.With(ctx, func(s string) { diag.text("Working" + diag.sep() + s) })
	g := newGuide(ctx, os.Stdin, p, diag, o)
	if code := g.startTask(o, true); code != 0 {
		t.Fatalf("guide exited %d", code)
	}
}

func TestUrgentHealthCheckPrecedesRepetitiveFailures(t *testing.T) {
	r := report{SchemaVersion: 1, Host: "compute"}
	for range 5 {
		r.Findings = append(r.Findings, discovery.Finding{ID: "container.health", Status: "failed", Severity: "high"})
	}
	r.Findings = append(r.Findings, discovery.Finding{ID: "network.agent.funnel", Status: "failed", Severity: "critical"})
	var out bytes.Buffer
	(printer{out: &out, width: 44}).findings(r, options{})
	if !strings.Contains(out.String(), "6 failed") || strings.Index(out.String(), "Public Agent access") < 0 ||
		strings.Index(out.String(), "Public Agent access") > strings.Index(out.String(), "Container health") || r.Findings[0].ID != "container.health" {
		t.Fatal(out.String(), r.Findings)
	}
}

func TestPartialFleetExport(t *testing.T) {
	rows := []fleet.Result{
		{Name: "compute", Role: "agent", Output: json.RawMessage(`{"schemaVersion":1,"hosts":{"compute":{"address":"compute","role":"agent","applications":["app"]}}}`)},
		{Name: "other", Role: "server", Code: 1, Error: "SSH failed"},
	}
	var out bytes.Buffer
	(printer{out: &out, width: 44, ascii: true}).fleet(rows, options{args: []string{"export"}, inventory: "work.yml", all: true, verbose: true})
	for _, want := range []string{"Export incomplete", "other: Failed", "compute: agent", "\napp\n", "stacksmith status --fleet --inventory work.yml"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
}

func TestFirstSignInHelpExplainsDnsAccessAndScriptAlternatives(t *testing.T) {
	for _, flags := range []string{"setup --help", "setup --help --verbose", "setup --verbose -h"} {
		var out, diag bytes.Buffer
		if code := execute(t.Context(), strings.Fields(flags), &out, &diag); code != 0 || diag.Len() != 0 {
			t.Fatal(flags, code, diag.String())
		}
		got := strings.Join(strings.Fields(out.String()), " ")
		for _, part := range []string{"Docker with Compose", "systemd", "Tailscale", "Cloudflare DNS token", "sudo stacksmith init server --plan --json"} {
			if !strings.Contains(got, part) {
				t.Errorf("%s missing %s", flags, part)
			}
		}
		if strings.Contains(got, "setup --json") || strings.Contains(got, "setup --plan") {
			t.Fatal(got)
		}
		if !strings.Contains(flags, "--verbose") {
			if rowsUsed(out.String(), 80) > 23 || !strings.Contains(got, "Point your hostname at the address setup shows") ||
				!strings.Contains(out.String(), "\nstacksmith setup --help --verbose\n") {
				t.Fatal(got)
			}
			continue
		}
		if strings.Contains(got, "Point your hostname at the address setup shows") {
			t.Fatal("repeated DNS instruction", got)
		}
		for _, part := range []string{"Run Portainer here", "Portainer hostname", "A record or a CNAME", "DNS only", "Zone / DNS / Edit", "hidden prompt", "stacksmith init server --check --verbose", "Sign in as admin", "/etc/stacksmith/core/admin-password", "Change the password",
			"Connect this host to an existing Server", "AGENT_SECRET", "register it once", bootstrapGuide + "join-an-agent"} {
			if !strings.Contains(got, part) {
				t.Errorf("%s missing %s", flags, part)
			}
		}
	}
}

func TestUnexpectedExecutableOffersAnIndependentCheck(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true, executable: func() string { return "/private/other-cli" }}
		p.failure(options{args: []string{"upgrade"}}, cliupdate.ErrInstallation)
		got := out.String()
		if strings.Count(strings.Join(strings.Fields(got), " "), "Check which copy runs") != 1 ||
			!strings.Contains(got, "\ntype -a stacksmith\nls -ld / /usr /usr/local /usr/local/bin /usr/local/bin/stacksmith\n") ||
			strings.Contains(got, "/private/") || strings.Contains(got, "--help") {
			t.Errorf("unexpected copy at %d columns: %s", width, got)
		}
	}
}
