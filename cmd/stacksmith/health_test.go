package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func healthText(t *testing.T, width int, o options, result any) string {
	t.Helper()
	var out bytes.Buffer
	(printer{out: &out, width: width, ascii: true}).render(result, o, 2)
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Fatal(out.String())
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func emptyHealthHost() discovery.Snapshot {
	return discovery.Snapshot{
		Host: "cedar", OS: "linux", Docker: true, Role: "unknown",
		Tailscale:   discovery.Tailscale{Known: true, Connected: true, IPs: []string{"100.64.0.2"}, ServeKnown: true},
		Maintenance: discovery.Maintenance{TimerKnown: true, TimerState: "absent", ServiceState: "absent"},
	}
}

func TestHealthSeparatesUnknownRoleFromCheckResults(t *testing.T) {
	s := emptyHealthHost()
	r := observedReport(s, false)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			got := healthText(t, width, options{args: []string{"brief"}, verbose: verbose}, summarize(s, r.Findings))
			if !strings.Contains(got, "Portainer role unknown") || !strings.Contains(got, "2 passed") {
				t.Fatal(got)
			}
			for _, message := range []string{"", "Connected.", "Assigned an address."} {
				checks := report{Host: "cedar", Findings: []discovery.Finding{
					{ID: "inventory.docker", Status: "passed"},
					{ID: "tailscale.connected", Status: "passed", Message: message},
				}}
				got = healthText(t, width, options{args: []string{"doctor"}, verbose: verbose}, checks)
				if !strings.Contains(got, "Tailscale connection") || strings.Contains(got, "Connected.") ||
					strings.Contains(got, "Check this resource") || strings.Contains(got, "Assigned an address.") != (verbose && message == "Assigned an address.") {
					t.Fatal(got)
				}
			}
			partial := s
			partial.Issues = []string{"new.check", "maintenance.partial", "maintenance.partial"}
			for _, task := range []string{"status", "discover"} {
				got = healthText(t, width, options{args: []string{task}, verbose: verbose}, partial)
				if strings.Count(got, "new.check") != 1 || strings.Count(got, "maintenance.partial") > 1 ||
					strings.Contains(got, "maintenance.partial") != verbose {
					t.Fatal(got)
				}
			}
		}
	}
}

func TestNamedHealthChecks(t *testing.T) {
	for _, issue := range []bool{false, true} {
		s := emptyHealthHost()
		if issue {
			s.Issues = []string{"maintenance.journal-unreadable"}
		}
		r := observedReport(s, false)
		before, _ := json.Marshal(r)
		for _, width := range []int{20, 44, 80} {
			for _, request := range []string{"doctor", "doctor --verbose", "--verbose doctor", "verify", "--verbose verify"} {
				o, err := parse(strings.Fields(request))
				if err != nil {
					t.Fatal(err)
				}
				got := healthText(t, width, o, r)
				for _, part := range []string{"cedar: Health and access", "Docker inventory", "Tailscale connection", "0 containers seen"} {
					if !strings.Contains(got, part) {
						t.Fatalf("%d columns, %s missing %q: %s", width, request, part, got)
					}
				}
				if strings.Contains(got, "2 passed") != issue ||
					strings.Contains(got, "2 checks passed: Docker inventory and Tailscale connection") != (!issue && !o.verbose) ||
					strings.Contains(got, "Passed Docker inventory") != (issue || o.verbose) ||
					strings.Contains(got, "Passed Tailscale connection") != (issue || o.verbose) {
					t.Fatal(got)
				}
				if strings.Contains(got, "browser sign-in") || strings.Contains(got, "authenticated Agent connection") ||
					strings.Contains(got, "Evidence on") || strings.Contains(got, "Scope: cedar") || strings.Count(got, "cedar") != 1 {
					t.Fatalf("irrelevant or repeated context on an empty host: %s", got)
				}
				for _, part := range []string{"1 unverified", "Unverified Maintenance journal", "unfinished", "before upgrading"} {
					if strings.Contains(got, part) != issue {
						t.Fatalf("%s, issue=%t, expected presence of %q to match: %s", request, issue, part, got)
					}
				}
				for _, f := range r.Findings {
					want := 0
					if o.verbose {
						want = 1
					}
					if strings.Count(got, "Check ID: "+f.ID+" ("+f.Severity+")") != want {
						t.Fatalf("missing or unexpected evidence for %s: %s", f.ID, got)
					}
				}
				if strings.Contains(got, "Host checks only") != (o.args[0] == "verify") ||
					strings.Contains(got, "init server --check") != (!issue && o.args[0] == "doctor") {
					t.Fatal(got)
				}
			}
		}
		if after, _ := json.Marshal(r); !bytes.Equal(before, after) {
			t.Fatal("health rendering changed the machine report")
		}
	}
}

func TestReturningHostEvidence(t *testing.T) {
	s := emptyHealthHost()
	// A retained baseline is relevant even when Docker has no containers.
	// Supply the findings directly without touching the private store.
	r := observedReport(s, false)
	r.Findings = append(r.Findings, discovery.Finding{ID: "adoption.baseline", Status: "passed", Resource: "applications", Message: "Baseline matches this host."})
	o := options{args: []string{"doctor"}}
	got := healthText(t, 44, o, r)
	if !strings.Contains(got, "Passed Recorded baseline: applications") || strings.Contains(got, "init server") {
		t.Fatal(got)
	}
	s.Tailscale.IPs = nil
	s.Containers = []discovery.Container{{Name: "proxy", DashboardRoute: true, DashboardGuardUnknown: true}}
	r = observedReport(s, false)
	r.Findings = append(r.Findings, discovery.Finding{ID: "adoption.baseline", Status: "unverified", Resource: "applications"})
	for _, verbose := range []bool{false, true} {
		o.verbose = verbose
		got = healthText(t, 44, o, r)
		for _, part := range []string{"no assigned address", "Check the Tailscale service", "Recorded baseline: applications", "Ask the administrator", "Traefik dashboard access: proxy", "Check the middleware"} {
			if !strings.Contains(got, part) {
				t.Fatalf("missing %q: %s", part, got)
			}
		}
	}
}

func TestRepeatedHealthEvidence(t *testing.T) {
	s := discovery.Snapshot{
		Host: "cedar", OS: "linux", Role: "unknown", Issues: []string{"docker.inspect-incomplete"},
		Containers: []discovery.Container{
			{Name: "api", Health: "unhealthy", State: "running", Privileged: true, DockerSocket: true},
			{Name: "db", State: "dead", Privileged: true, DockerSocket: true},
			{Name: "web", Health: "unhealthy", State: "running", Privileged: true, DockerSocket: true},
		},
	}
	r := observedReport(s, false)
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			o := options{args: []string{"doctor"}, verbose: verbose}
			got := healthText(t, width, o, r)
			for _, part := range []string{"6 failed", "2 unverified", "3 recommendations", "api: unhealthy", "db: dead", "web: unhealthy", "3 containers seen", "Docker inventory incomplete"} {
				if !strings.Contains(got, part) {
					t.Fatalf("missing %q: %s", part, got)
				}
			}
			for _, c := range s.Containers {
				for _, name := range []string{"Container health", "Privileged container", "Docker socket access"} {
					if !strings.Contains(got, name+": "+c.Name) {
						t.Fatal(got)
					}
				}
			}
			if strings.Contains(got, "Same advice") || strings.Count(got, "Docker socket access detected") != 1 ||
				strings.Count(got, "Privileged mode is configured") != 1 || strings.Count(got, "Check its logs.") != 1 {
				t.Fatal(got)
			}
			for _, id := range []string{"container.privileged", "container.docker-socket", "container.health"} {
				n := 0
				if verbose {
					n = len(s.Containers)
				}
				if strings.Count(got, "Check ID: "+id+" (high)") != n {
					t.Fatalf("lost per-container severity or ID at %d columns: %s", width, got)
				}
			}
			// Installed v1 CLIs send findings alone. The second unhealthy
			// container must not inherit the intervening dead state.
			remote := r
			remote.snapshot = nil
			o.host, o.inventory = s.Host, "selected hosts.yml"
			got = healthText(t, width, o, remote)
			if strings.Count(got, "Container is unhealthy") != 2 || strings.Count(got, "Container is dead") != 1 ||
				strings.Contains(got, "0 containers") || !strings.Contains(got, "Docker inventory incomplete. The number of containers is unknown") {
				t.Fatal(got)
			}
		}
	}
}

func TestRepeatedHealthRecoveryNamesEachComponent(t *testing.T) {
	s := emptyHealthHost()
	// One of the interrupted components happens to share the host name.
	s.Host = "agent"
	s.Maintenance.Pending = []string{"agent", "traefik"}
	for _, verbose := range []bool{false, true} {
		got := healthText(t, 20, options{args: []string{"doctor"}, verbose: verbose}, observedReport(s, false))
		for _, part := range []string{"Interrupted maintenance: agent", "Interrupted maintenance: traefik",
			"Preserve the journal and rollback containers", "Resolve recovery first."} {
			if strings.Count(got, part) != 1 {
				t.Fatal(part, got)
			}
		}
	}
}

func TestFleetHealthRanksObservedFailuresAheadOfGaps(t *testing.T) {
	rows := []fleet.Result{{Name: "offline", Code: 1, Error: "Unable to connect."}}
	for _, name := range []string{"healthy", "busy", "omitted", "unknown", "interrupted", "exposed"} {
		s := discovery.Snapshot{Host: name, Docker: true}
		code := 2
		switch name {
		case "healthy", "omitted":
			code = 0
		case "busy":
			s.Issues = []string{"maintenance.lock-unavailable"}
		case "unknown":
			s.Docker = false
		case "interrupted":
			s.Maintenance.Pending = []string{"agent"}
		case "exposed":
			s.Tailscale.AgentFunnel = true
			s.Containers = []discovery.Container{{Name: "api", Health: "unhealthy"}}
		}
		r := observedReport(s, false)
		if name == "omitted" {
			r.Findings = []discovery.Finding{{ID: "tailscale.connected", Status: "passed"}}
		}
		raw, _ := json.Marshal(r)
		rows = append(rows, fleet.Result{Name: name, Code: code, Output: raw})
	}
	for _, cmd := range []string{"doctor", "verify"} {
		o := options{args: []string{cmd}, all: true, inventory: defaultInventory}
		got := healthText(t, 44, o, rows)
		for _, part := range []string{"browser sign-in", "authenticated Agent connection"} {
			if strings.Count(got, part) != 1 {
				t.Fatalf("expected one coverage reminder for the fleet: %s", got)
			}
		}
		rest := got
		for _, part := range []string{"1 failed, 4 partial, 2 succeeded", "Needs attention: interrupted, exposed", "offline: Failed", "interrupted: Health", "exposed: Health", "Public Agent access", "Container health: api", "omitted: Health", "No Docker inventory evidence", "unknown: Health", "busy: Health", "healthy: Health"} {
			var ok bool
			if _, rest, ok = strings.Cut(rest, part); !ok {
				t.Fatalf("%s missing or misplaced %q: %s", cmd, part, got)
			}
		}
	}
}

func TestFleetHealthKeepsAccessGapsWithoutRepeatingAgentAdvice(t *testing.T) {
	s := emptyHealthHost()
	s.Role = "agent"
	s.Containers = []discovery.Container{{Name: "worker", Kind: "agent", State: "running", AgentSecret: true}}
	data, err := json.Marshal(observedReport(s, false))
	if err != nil {
		t.Fatal(err)
	}
	only := fleet.Result{Name: s.Host, Role: "agent", Code: 2, Output: data}
	combined := fleet.Result{Name: s.Host, Role: "combined", Code: 2, Output: data}
	older := fleet.Result{Name: "elm", Role: "agent", Output: json.RawMessage(`{"schemaVersion":1,"host":"elm","findings":[{"id":"inventory.docker","resource":"elm","status":"passed"}]}`)}
	failed := fleet.Result{Name: "lost", Role: "server", Code: 1, Error: "Unable to connect.", Output: data}
	for _, tc := range []struct {
		host             string
		rows             []fleet.Result
		browser, generic bool
	}{
		{s.Host, []fleet.Result{only}, false, false},
		{"", []fleet.Result{only}, false, false},
		{s.Host, []fleet.Result{combined}, true, false},
		{"", []fleet.Result{only, older}, true, true},
		{"", []fleet.Result{only, failed}, false, false},
	} {
		before, _ := json.Marshal(tc.rows)
		for _, task := range []string{"doctor", "verify"} {
			for _, width := range []int{20, 44, 80} {
				for _, verbose := range []bool{false, true} {
					o := options{args: []string{task}, verbose: verbose, host: tc.host, all: tc.host == "", inventory: defaultInventory}
					got := healthText(t, width, o, tc.rows)
					if strings.Contains(got, "browser sign-in") != tc.browser ||
						strings.Contains(got, "any authenticated Agent connection") != tc.generic ||
						strings.Contains(got, "Host checks only") != (task == "verify") ||
						strings.Contains(got, "Check ID: agent.management-connectivity (high)") != verbose ||
						strings.Count(got, "Verify the authenticated Portainer connection and confirm ordinary clients are denied.") != 1 {
						t.Fatal(task, width, got)
					}
				}
			}
		}
		if after, _ := json.Marshal(tc.rows); !bytes.Equal(before, after) {
			t.Fatal("health rendering changed the fleet rows")
		}
	}
}

func TestFleetHealthDoesNotRelyOnTheExpectedRole(t *testing.T) {
	inventory := discovery.Finding{ID: "inventory.docker", Status: "passed", Resource: "cedar"}
	check := discovery.Finding{ID: "agent.management-connectivity", Status: "unverified", Resource: "worker", Message: "Check in Portainer."}
	for _, findings := range [][]discovery.Finding{
		{inventory}, {check},
		{{ID: inventory.ID, Status: "unverified", Resource: "cedar"}, check},
		{{ID: inventory.ID, Status: "passed", Resource: "elm"}, check},
		{inventory, check, {ID: "docker.metadata-incomplete", Status: "unverified"}},
		{inventory, {ID: check.ID, Status: "passed", Resource: "worker", Message: "OK"}},
		{inventory, {ID: check.ID, Status: "unverified", Resource: "worker"}},
		{inventory, {ID: check.ID, Status: "unverified", Resource: "worker", Message: "PRIVATE\x1b[0m"}},
	} {
		data, _ := json.Marshal(report{SchemaVersion: 1, Host: "cedar", Findings: findings})
		rows := []fleet.Result{{Name: "cedar", Role: "agent", Code: 2, Output: data}}
		for _, verbose := range []bool{false, true} {
			got := healthText(t, 44, options{args: []string{"doctor"}, host: "cedar", verbose: verbose}, rows)
			if !strings.Contains(got, "Also check browser sign-in and any authenticated Agent connection in Portainer.") || strings.Contains(got, "PRIVATE") {
				t.Fatal(findings, got)
			}
		}
	}
}

func TestBriefPrivacyAndInvestigation(t *testing.T) {
	useSyntheticSSH(t)
	const path = "PRIVATE inventory.yml"
	if err := os.WriteFile(path, []byte("schemaVersion: 1\nhosts:\n  cedar: {role: agent, address: cedar}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := discovery.Snapshot{Host: "PRIVATE-host", Role: "agent", Docker: true, Containers: []discovery.Container{{Name: "PRIVATE-app", Health: "unhealthy", HostNetwork: true}}}
	b := summarize(s, discovery.Diagnose(s))
	for _, verbose := range []bool{false, true} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, executable: func() string { return `C:\PRIVATE user\stacksmith.exe` }}
		p.render(b, options{args: []string{"brief"}, verbose: verbose}, 2)
		task := "brief"
		if verbose {
			task = "doctor"
		}
		if strings.Contains(out.String(), "PRIVATE") || !strings.Contains(out.String(), "\n"+task+" --verbose\n") ||
			strings.Contains(out.String(), "Doctor names resources") != verbose ||
			!strings.Contains(strings.Join(strings.Fields(out.String()), " "), "same Stacksmith executable") {
			t.Fatal(out.String())
		}
	}
	data, _ := json.Marshal(b)
	t.Setenv("STACKSMITH_TEST_ROW_cedar", "2"+string(data))
	t.Setenv("STACKSMITH_TEST_SSH_COMMAND", "/usr/local/bin/stacksmith brief --json")
	for _, scope := range []string{"--host cedar", "--fleet"} {
		for _, tc := range []struct {
			command, file string
			exit          int
		}{{"--verbose brief", path, 2}, {"brief --verbose", "PRIVATE missing.yml", 1}} {
			for _, asJSON := range []bool{false, true} {
				args := append(strings.Fields(tc.command+" "+scope), "--inventory", tc.file)
				if asJSON {
					args = append(args, "--json")
				}
				var out, diag bytes.Buffer
				var phases []string
				ctx := progress.With(t.Context(), func(phase string) { phases = append(phases, phase) })
				code := execute(ctx, args, &out, &diag)
				if code != tc.exit || strings.Contains(out.String()+diag.String()+strings.Join(phases, ""), "PRIVATE") {
					t.Fatal(code, out.String(), diag.String(), phases)
				}
				switch {
				case asJSON:
					if !json.Valid(out.Bytes()) || diag.Len() != 0 || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
						t.Fatal(out.String(), diag.String())
					}
				case code == 1:
					if out.Len() != 0 || !strings.Contains(diag.String(), "Inventory file not found") {
						t.Fatal(out.String(), diag.String())
					}
				default:
					want := fmt.Sprintf("\nstacksmith doctor --verbose %s --inventory FILE\n", scope)
					if !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "new SSH connection") ||
						!strings.Contains(out.String(), "failed 1 container.health") || !strings.Contains(out.String(), "unverified 1 network.host") ||
						!slices.Equal(phases, []string{"Running brief over SSH on cedar"}) || diag.Len() != 0 {
						t.Fatal(out.String(), diag.String(), phases)
					}
				}
			}
		}
	}
}
