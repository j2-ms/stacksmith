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
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestServerSettingsWithoutAPlanRequireAFreshDockerChoice(t *testing.T) {
	for _, tc := range []struct {
		input, role string
		err         error
	}{
		{"1\n", "server", nil}, {"s\n", "server", nil}, {"Server\n", "server", nil},
		{"2\n", "combined", nil}, {"c\n", "combined", nil}, {"combined\n", "combined", nil},
		{"\n", "", back}, {"q\n", "", quit}, {"2", "", io.EOF},
	} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "1\n", freshAnswer{"Docker on cedar?", "join\n2\n"}, freshAnswer{"Choose 1 for Server", tc.input})
		g.p.width = 44
		role, err := g.savedServerRole("cedar")
		text := strings.Join(strings.Fields(out.String()), " ")
		if !errors.Is(err, tc.err) || role != tc.role || !strings.Contains(text, "Portainer gets direct Docker access") ||
			strings.Count(text, "A local Agent gets Docker access") != 1 || !strings.Contains(text, "Enter keeps the settings") {
			t.Fatal(tc, role, err, text)
		}
	}
}

func TestSettingsCorrectionKeepsTheReviewAndDiscardsPastedApproval(t *testing.T) {
	s := &base.Setup{Host: "cedar", Address: "100.64.0.1", Config: base.Config{Server: "admin.orchard.test", Email: "ops@orchard.test"}}
	for _, verbose := range []bool{false, true} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "yes\n",
			freshAnswer{"Save private settings", "details\nyes\n"},
			freshAnswer{base.TokenFile, "typo\nyes\n"},
			freshAnswer{"Save private settings", "email\n"})
		g.defaults.verbose = verbose
		g.p.width = 44
		choice, err := g.settingsChoice(s, false, []string{"email", "access", "token"})
		text := strings.Join(strings.Fields(out.String()), " ")
		files := 1
		if verbose {
			files++ // one verbose display and one explicit request
		}
		if choice != "email" || err != nil || strings.Count(text, s.Config.Email) != 1 ||
			strings.Count(text, "To edit,") != 1 || strings.Count(text, "Save private settings") != 3 ||
			strings.Count(text, base.TokenFile) != files || strings.Contains(text, "Type details for file paths") == verbose {
			t.Fatal(choice, err, out.String())
		}
	}
}

func TestSingleCustomSetupShowsItsPathBeforeRechecking(t *testing.T) {
	for _, r := range []plan.Request{
		{Action: "init", Target: "combined", Config: "/private/my server.yml"},
		{Action: "join", Target: "admin.orchard.test", Config: "/private/my agent.yml"},
	} {
		x := plan.New(time.Now(), r, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{})
		item := savedItem(x)
		item.Config = r.Config
		var out bytes.Buffer
		g := simulatedTask(t, &out, "y\n", freshAnswer{r.Config, "\n"})
		g.run = func(_ context.Context, o options) (any, int, error) {
			if !slices.Equal(o.args, []string{"work", x.ID}) {
				t.Fatal(o)
			}
			return savedList(item), 0, nil
		}
		if err := g.resumeSetup(item); err != nil || !strings.Contains(out.String(), "No recheck or change started.") {
			t.Fatal(err, out.String())
		}
	}
}

func TestStatusAccessComesBeforeTheAgentSecret(t *testing.T) {
	var out bytes.Buffer
	g := simulatedTask(t, &out, "buffered-value\n")
	if _, err := g.input.Peek(1); err != nil {
		t.Fatal(err)
	}
	s := &base.Setup{Address: "100.64.0.2", Config: base.Config{Server: "admin.orchard.test"}}
	if err := g.setupField(s, "secret"); !errors.Is(err, applyFailed) {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{s.Address, s.Config.Server, "GET /api/status", "status access only", "TCP 9001", "AGENT_SECRET"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	if strings.Contains(text, "buffered-value") || strings.Index(text, "GET /api/status") > strings.Index(text, "AGENT_SECRET") {
		t.Fatal("unsafe or late Agent guidance", text)
	}
}

func TestGuidedJoinRefusesForwardingBeforeContact(t *testing.T) {
	var out bytes.Buffer
	g := simulatedTask(t, &out, "yes\n")
	o := options{args: []string{"join"}, config: "/private/agent settings.yml"}
	s := base.JoinSettings{Server: "admin.orchard.test", Forward: true}
	err := g.reviewJoin(&o, "cedar", s)
	if !errors.Is(err, base.ErrAgentForwarding) || !slices.Equal(o.args, []string{"join"}) ||
		!strings.Contains(out.String(), s.Server) || !strings.Contains(out.String(), o.config) {
		t.Fatal(o, err, out.String())
	}
	for _, want := range []string{"No Server contacted", "forwardAgent", "TCP 9001", "--plan"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal(want, err)
		}
	}
}

func TestFirstHostAsksBeforeAnyServerChecks(t *testing.T) {
	o, err := parse([]string{"setup", "--ascii"})
	if err != nil || !o.firstHost || !o.setup || !o.offerDecision() || !slices.Equal(o.args, []string{"init", "server"}) {
		t.Fatal(o, err)
	}
	args, err := o.operatorArgs(false)
	if err != nil || !slices.Equal(args, []string{"setup", "--ascii"}) {
		t.Fatal(args, err)
	}
	for _, flags := range []string{"", "--json", "--config /tmp/settings", "--host remote", "--fleet", "--inventory hosts.yml",
		"--catalog /tmp/apps", "--plan", "--setup", "--check", "--tag v1.0.0", "--reconciled bad", "agent"} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields("setup "+flags), &out, &diag)
		if code != 1 || strings.Contains(out.String()+diag.String(), "> ") ||
			flags == "" && !strings.Contains(diag.String(), "terminal") ||
			flags == "--json" && (!json.Valid(out.Bytes()) || diag.Len() > 0) {
			t.Fatal(flags, code, out.String(), diag.String())
		}
	}
	for _, width := range []int{20, 44, 80} {
		var out, diag bytes.Buffer
		g := simulatedTask(t, &out, "2\n", freshAnswer{"Enter", "1\n"})
		g.defaults, g.direct, g.p.width = o, true, width
		g.diag = printer{out: &diag, width: width}
		checked := false
		g.run = func(_ context.Context, op options) (any, int, error) {
			if checked || !op.check || op.setup || !slices.Equal(op.args, []string{"init", "server"}) {
				t.Fatal("unexpected task", op)
			}
			checked = true
			return base.Readiness{Host: "compute", Checks: []base.ReadinessCheck{
				{ID: "docker.volume.data", Status: "blocked", Resource: "Portainer data", Message: "Keep the existing volume."},
			}}, 2, nil
		}
		err := g.perform(o)
		if !errors.Is(err, applyFailed) || !checked || !strings.Contains(strings.Join(strings.Fields(diag.String()), " "), "Keep the existing volume.") ||
			strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Checking this host") ||
			!strings.Contains(diag.String(), "\nstacksmith status\n") || !strings.Contains(diag.String(), "\nstacksmith init server --setup\n") ||
			strings.Contains(diag.String(), "\nstacksmith setup\n") || !strings.Contains(out.String(), "> ") {
			t.Fatal(err, out.String(), diag.String())
		}
	}
}

func TestGuidedSetupRequiresExplicitLocalTerminal(t *testing.T) {
	for _, args := range []string{"--setup", "status --setup", "init filter --setup", "plan init server --setup",
		"init server --setup --config /tmp/test", "init server --setup --host x", "init server --setup --fleet",
		"init server --setup --check", "init server --setup --plan", "init server --setup --setup",
		"plan init combined --setup", "init combined --setup --config /tmp/test", "init combined --setup --host x",
		"init combined --setup --fleet", "init combined --setup --check", "init combined --setup --plan",
		"init combined --setup --setup", "init combined --setup --catalog /srv/apps", "join --setup"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	for _, role := range []string{"server", "combined"} {
		args := []string{"init", role, "--setup"}
		if o, err := parse(args); err != nil || !o.setup || !o.offerDecision() {
			t.Fatal(role, o, err)
		}
		for _, flags := range [][]string{nil, {"--json"}} {
			var out, diag bytes.Buffer
			code := execute(t.Context(), append(args, flags...), &out, &diag)
			if code != 1 || strings.Contains(out.String()+diag.String(), "> ") ||
				len(flags) == 0 && (out.Len() != 0 || !strings.Contains(diag.String(), "terminal")) ||
				len(flags) != 0 && (diag.Len() != 0 || !json.Valid(out.Bytes())) {
				t.Fatal(code, out.String(), diag.String())
			}
		}
	}
	for _, role := range []string{"server", "combined"} {
		var out bytes.Buffer
		p := printer{out: &out, width: 20}
		p.failure(options{args: []string{"plan", "init", role}}, base.ErrServerInputs)
		if !strings.Contains(out.String(), "\nstacksmith init "+role+" --setup\n") {
			t.Fatal(out.String())
		}
	}
}

func TestBlockedAgentSetupDoesNotOfferAServerOnlyCheck(t *testing.T) {
	r := base.Readiness{Host: "cedar", Checks: []base.ReadinessCheck{
		{ID: "docker.inventory", Status: "unchecked", Resource: "Docker inventory"},
		{ID: "docker.labels", Status: "unchecked", Resource: "Traefik provider"},
	}}
	for role, retry := range map[string]string{"combined": "init combined --setup", "join": "join"} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			g := guide{diag: printer{out: &out, width: 44}, defaults: options{firstHost: true, verbose: verbose}}
			if !g.setupBlocked(r.Err(), role) || !strings.HasSuffix(out.String(), "\nstacksmith "+retry+"\n") ||
				strings.Contains(out.String(), "init server") || strings.Contains(out.String(), "stacksmith setup") ||
				strings.Contains(out.String(), "Traefik provider") != verbose {
				t.Fatal(role, verbose, out.String())
			}
		}
	}
}

func TestDeviceCorrectionRetainsOtherAnswers(t *testing.T) {
	s := &base.Setup{Address: "100.64.0.1"}
	if err := chooseDevices(s, nil, "100.64.0.2, 100.64.0.3"); err != nil {
		t.Fatal(err)
	}
	if err := setStatusPeers(s, "100.64.0.4"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"100.64.0.1", "100.64.0.4", "100.64.0.0/10", "100.64.0.5,", "none"} {
		if err := chooseDevices(s, nil, value); err == nil || !slices.Equal(s.Config.AdminIPs, []string{"100.64.0.2", "100.64.0.3"}) {
			t.Fatal("unsafe correction or lost answers", value)
		}
	}
	if err := setStatusPeers(s, "none"); err != nil || len(s.Config.AgentIPs) != 0 {
		t.Fatal(err, s.Config.AgentIPs)
	}
	if chooseDevices(s, nil, "local") == nil || setStatusPeers(s, "local") == nil {
		t.Fatal("Local access requires a separate choice")
	}
	var out bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader("y\nn\n"), printer{out: &out, width: 44}, printer{}, options{})
	g.fresh = func() error { return nil }
	if err := g.backupAccess(s); err != nil || !slices.Contains(s.Config.AdminIPs, s.Address) {
		t.Fatal(err, s.Config)
	}
	if err := g.backupAccess(s); err != nil || slices.Contains(s.Config.AdminIPs, s.Address) {
		t.Fatal(err, s.Config)
	}
}

func TestServerReviewExplainsOptionalAgentAccess(t *testing.T) {
	for _, mode := range []string{"", base.Loopback} {
		s := &base.Setup{Address: "100.64.0.1", Config: base.Config{Server: "admin.mydomain.test", AdminAccess: mode}}
		if mode == "" {
			s.Config.AdminIPs = []string{"100.64.0.2"}
		}
		admins := slices.Clone(s.Config.AdminIPs)
		var out bytes.Buffer
		p := printer{out: &out, width: 44}
		p.reviewServer(s)
		review := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(review, "GET /api/status needs no sign-in.") ||
			!strings.Contains(review, "Administration requires authentication.") ||
			!strings.Contains(review, "Type peers") || len(s.Config.AgentIPs) != 0 {
			t.Fatal(out.String())
		}
		out.Reset()
		g := newGuide(t.Context(), strings.NewReader("100.64.0.3\n"), p, p, options{})
		if err := g.setupField(s, "peers"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "joining Agent needs GET /api/status") ||
			!slices.Equal(s.Config.AgentIPs, []string{"100.64.0.3"}) || s.Config.AdminAccess != mode || !slices.Equal(s.Config.AdminIPs, admins) {
			t.Fatal(out.String(), s.Config)
		}
	}
}

func TestHiddenInputFailureOffersOnlyTheProtectedCredentialPath(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 44}
	g := newGuide(t.Context(), strings.NewReader("private-input\n"), p, p, options{})
	// Buffered input must stop the prompt before any terminal access.
	if _, err := g.input.Peek(1); err != nil {
		t.Fatal(err)
	}
	err := g.setupField(&base.Setup{}, "token")
	text := strings.Join(strings.Fields(out.String()), " ")
	if !errors.Is(err, applyFailed) || strings.Contains(text, "private-input") || strings.Contains(text, "(hidden)") ||
		!strings.Contains(text, "private Linux terminal") || !strings.Contains(text, "root-owned file with mode 0600") ||
		!strings.Contains(out.String(), "\n"+base.TokenFile+"\n") {
		t.Fatal(err, out.String())
	}
}
