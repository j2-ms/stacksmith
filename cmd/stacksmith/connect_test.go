package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

func TestAgentContactNeedsFreshAnswer(t *testing.T) {
	const name = "admin.mydomain.test"
	for _, tc := range []struct {
		input                  string
		forward, failed, allow bool
	}{
		{"\n", false, false, false}, {"no\n", false, false, false},
		{"b\n", false, false, false}, {"q\n", false, false, false},
		{"yes", false, false, false}, {"yes\n", true, false, false},
		{"yes\n", false, true, false}, {"wrong\ny\n", false, false, true},
		{"yes\n", false, false, true},
	} {
		var out, diag bytes.Buffer
		o := options{args: []string{"join"}, config: "/trusted/private settings.yml"}
		g := newGuide(t.Context(), strings.NewReader(tc.input), printer{width: 44, out: &out}, printer{width: 44, out: &diag}, o)
		g.direct = true
		fresh := 0
		g.fresh = func() error {
			fresh++
			review := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{name, o.config, "administer Docker on compute", "without credentials", "save a review", "separate approval", "No forwarding", "[y/N]"} {
				if !strings.Contains(review, want) {
					t.Fatal("incomplete decision", review)
				}
			}
			if tc.failed {
				return io.ErrClosedPipe
			}
			return nil
		}
		err := g.reviewJoin(&o, "compute", base.JoinSettings{Server: name, Routing: true, Forward: tc.forward})
		declined := tc.input == "\n" || tc.input == "no\n"
		if strings.Contains(out.String(), "stacksmith join") != declined || diag.Len() != 0 {
			t.Fatal("only a deliberate decline should offer a way back", tc, out.String(), diag.String())
		}
		if tc.allow {
			if err != nil || !slices.Equal(o.args, []string{"join", name}) || o.config != g.defaults.config ||
				strings.HasPrefix(tc.input, "wrong") && fresh != 2 {
				t.Fatal(err, o, fresh)
			}
		} else if err == nil || len(o.args) != 1 || tc.forward && fresh != 0 ||
			tc.input == "yes" && !errors.Is(err, io.EOF) {
			t.Fatal("unsafe confirmation accepted", tc, err)
		}
	}
}

func TestDeferredAgentContactReturnsToTheSameQuestion(t *testing.T) {
	for _, tc := range []struct {
		config, want    string
		direct, verbose bool
	}{
		{"", "stacksmith join", true, false},
		{"", "stacksmith join", true, true},
		{"/trusted/Agent settings $1.yml", "stacksmith join --config '/trusted/Agent settings $1.yml'", true, true},
		{"", "", false, false},
	} {
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			o := options{args: []string{"join"}, config: tc.config, verbose: tc.verbose}
			g := simulatedTask(t, &out, "yes\n", freshAnswer{"[y/N]", "\ny\n"})
			g.direct, g.p.guided, g.p.width = tc.direct, !tc.direct, width
			err := g.reviewJoin(&o, "cedar", base.JoinSettings{Server: "admin.mydomain.test"})
			text := strings.Join(strings.Fields(out.String()), " ")
			if !errors.Is(err, back) || !slices.Equal(o.args, []string{"join"}) ||
				!strings.Contains(text, "No Server contacted. No Agent installed.") ||
				strings.Contains(text, "stacksmith resume") || strings.Contains(text, "apply --plan") ||
				strings.Contains(text, "stacksmith join") != tc.direct ||
				tc.direct && !strings.HasSuffix(out.String(), "\n"+tc.want+"\n") {
				t.Fatal(tc, err, out.String())
			}
		}
	}
}

func TestBootstrapReceiptsGuideOnlyTheInstalledRole(t *testing.T) {
	const server = "admin.mydomain.test"
	const secret = "SyntheticCredentialNotForReceipts"
	for _, tc := range []struct {
		role, access string
		forward      bool
		want, omit   []string
	}{
		{"server", "", false,
			[]string{"https://" + server, "administrator device", "core/admin-password", "Change the password under My account"},
			[]string{"9443", "Agent environment"}},
		{"combined", base.Loopback, false,
			[]string{"https://" + server + ":9443", "restricted TCP forward", "core/admin-password", "portainer_agent:9001", "expected workloads"},
			[]string{"administrator device", "forwarding was checked"}},
		{"join", "", false,
			[]string{"127.0.0.1:9001", "100.64.0.3:9001", "No forwarding added", "cannot confirm registration", "expected workloads"},
			[]string{"core/admin-password", "portainer_agent:9001"}},
		{"join", "", true,
			[]string{"100.64.0.3:9001", "only the reviewed Server", "expected workloads"},
			[]string{"core/admin-password", "No forwarding added"}},
		{"filter", "", false,
			[]string{"/run/stacksmith/docker.sock", "original mounts", "review the handoff"},
			[]string{"core/admin-password", "Sign in"}},
	} {
		c := base.Change{Target: tc.role, Address: "100.64.0.3", Credential: secret,
			ServerConfig: base.Config{Server: server, AdminAccess: tc.access, Forward: tc.forward}}
		x := control.Receipt{Status: "applied", Host: "compute", Action: "init", Target: tc.role, Bootstrap: c.FollowUp()}
		if tc.role == "join" {
			x.Action, x.Target = "join", server
		}
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			p := printer{width: width, out: &out, ascii: true, guided: true}
			g := newGuide(t.Context(), strings.NewReader(""), p, p, options{})
			g.direct = true
			g.run = func(_ context.Context, _ options) (any, int, error) { return x, 0, nil }
			if err := g.perform(options{args: []string{"apply"}}); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Fatal("missing follow-up", want, text)
				}
			}
			for _, omit := range append(tc.omit, secret) {
				if strings.Contains(text, omit) {
					t.Fatal("unrelated or private information", tc.role, width)
				}
			}
			if strings.Contains(out.String(), "\nstacksmith doctor\n") != (tc.role == "filter") {
				t.Fatal("the first task after installation should fit the role", out.String())
			}
			if width >= 44 {
				checkReceiptRows(t, out.String(), width)
			}
			out.Reset()
			p.guided = false
			p.receipt(x, options{verbose: true})
			full := strings.Join(strings.Fields(out.String()), " ")
			register := tc.role == "join" || tc.role == "combined"
			serverSetup := tc.role == "server" || tc.role == "combined"
			if strings.Contains(full, secret) || strings.Count(out.String(), "\nstacksmith doctor\n") != 1 ||
				strings.Contains(full, "Start Wizard") != register ||
				strings.Contains(full, "Environment Wizard") != (tc.role == "server") ||
				strings.Contains(full, accessGuide) != serverSetup ||
				strings.Contains(full, "temporary password") != serverSetup {
				t.Fatal(tc.role, "unexpected details", out.String())
			}
		}
		data, err := json.Marshal(x)
		if err != nil || strings.Contains(string(data), secret) || strings.Contains(string(data), "https://") || strings.Contains(string(data), "9001") {
			t.Fatal("local advice included in machine output", err)
		}
		x.Status = "failed"
		var out bytes.Buffer
		(printer{width: 80, out: &out}).receipt(x, options{})
		if !strings.Contains(out.String(), "unconfirmed") || strings.Contains(out.String(), "Sign in") {
			t.Fatal(out.String())
		}
	}
}

func TestGuidedFirstLoginFinishesAtTheIntendedHost(t *testing.T) {
	const host, id = "cedar", "private-plan-id"
	for _, width := range []int{44, 80} {
		var out bytes.Buffer
		p := printer{width: width, out: &out, ascii: true}
		g := newGuide(t.Context(), strings.NewReader(""), p, p, options{})
		rec := control.Receipt{ID: id, Host: host, Action: "init", Target: "server", Status: "applied",
			Bootstrap: base.FollowUp{LoginURL: "https://admin.orchard.test", Browsers: []string{"fern", "kite"}, PasswordEntered: true}}
		if err := g.afterChange(rec, options{}); err != nil {
			t.Fatal(err)
		}
		render := out.String()
		text := strings.Join(strings.Fields(render), " ")
		for _, step := range []string{"cedar: Portainer answered over HTTPS", "Open on fern or kite", "https://admin.orchard.test",
			"Sign in as admin with your temporary password.", "Environment Wizard", "Get Started", "My account", "Sign in again.", "old password",
			"On Home, open local.", "Host > Details", "Hostname must be cedar", "Containers", "If the environment is missing or the hostname differs, stop before deploying.",
			accessGuide} {
			if !strings.Contains(text, step) {
				t.Fatalf("missing %q in %s", step, render)
			}
		}
		if strings.Contains(text, id) || strings.Contains(text, "core/admin-password") || strings.Contains(text, "stacksmith doctor") || !strings.Contains(render, "\n\nWarning: If the environment") {
			t.Fatal("private setup should lead to sign-in and a separate stop condition", render)
		}
		checkReceiptRows(t, render, width)
		data, err := json.Marshal(rec)
		if err != nil || strings.Contains(string(data), "fern") || strings.Contains(string(data), "PasswordEntered") {
			t.Fatal("local follow-up escaped into the machine receipt")
		}
	}
}

// Count physical rows including wrapping of the copyable guide URL.
// Leave a row for the returning shell prompt.
func checkReceiptRows(t *testing.T, render string, width int) {
	t.Helper()
	rows := 0
	for _, line := range strings.Split(strings.TrimRight(render, "\n"), "\n") {
		rows += max(1, (len(line)+width-1)/width)
	}
	if rows > 23 {
		t.Fatalf("%d rows hide follow-up in a %dx24 window: %s", rows, width, render)
	}
}

func TestRemoteBootstrapReceiptDoesNotGuessAccess(t *testing.T) {
	const host, server = "compute", "admin.mydomain.test"
	id := strings.Repeat("b", 64)
	for _, tc := range []struct {
		role, mode string
		forward    bool
	}{
		{"server", "", false}, {"server", base.Loopback, false},
		{"combined", "", false}, {"combined", base.Loopback, false},
		{"join", "", false}, {"join", "", true}, {"filter", "", false},
	} {
		c := base.Change{Target: tc.role, Address: "100.64.0.3",
			ServerConfig: base.Config{Server: server, AdminAccess: tc.mode, Forward: tc.forward}}
		x := control.Receipt{SchemaVersion: 1, ID: id, Status: "applied", Host: host, Action: "init", Target: tc.role, Bootstrap: c.FollowUp()}
		if tc.role == "join" {
			x.Action, x.Target = "join", server
		}
		raw, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		row := fleet.Result{Name: host, Output: raw}
		o := options{args: []string{"apply"}, id: id, host: host, inventory: "selected hosts.yml"}
		var out bytes.Buffer
		(printer{width: 44, out: &out, ascii: true}).render([]fleet.Result{row}, o, 0)
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, forbidden := range []string{"No forwarding added", "forwarding was checked", "administrator device", "Login is local",
			"100.64.0.3", "https://", "Check local health"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%v inferred %q from a public receipt: %s", tc, forbidden, text)
			}
		}
		serverSetup := tc.role == "server" || tc.role == "combined"
		register := tc.role == "combined" || tc.role == "join"
		if strings.Contains(text, "access method in the approved Server plan") != serverSetup ||
			strings.Contains(text, "core/admin-password") != serverSetup ||
			strings.Contains(text, "Check forwarding on compute") != (tc.role == "join") ||
			strings.Contains(text, "port 9001") != (tc.role == "join") ||
			strings.Contains(text, "local Agent address in the approved plan") != (tc.role == "combined") ||
			strings.Contains(text, "Check Home first. If an expected environment is missing, stop") != register ||
			strings.Contains(text, "Add Environments > Docker Standalone > Start Wizard > More options > Agent") != register ||
			strings.Contains(text, "Hostname must be compute") != (register || serverSetup) ||
			strings.Contains(text, "/run/stacksmith/docker.sock") != (tc.role == "filter") ||
			!strings.Contains(text, "new SSH connection") ||
			!strings.Contains(out.String(), "\nstacksmith doctor --host compute --inventory 'selected hosts.yml'\n") {
			t.Fatal(tc, out.String())
		}
	}
}
