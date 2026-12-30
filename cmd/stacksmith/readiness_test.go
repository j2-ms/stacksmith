package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/base"
)

func TestServerCheckIsOnlyLocalAndReadOnly(t *testing.T) {
	o, err := parse(strings.Fields("--json init server --verbose --check"))
	if err != nil || !o.check || !o.asJSON || !o.verbose || o.preview {
		t.Fatal(o, err)
	}
	for _, request := range []string{
		"--check", "doctor --check", "plan init server --check", "init server --check --plan",
		"init combined --check", "init filter --check", "join host --check",
		"init server --check --host host", "init server --check --fleet",
		"init server --check --catalog path", "init server --check --config path",
		"init server --check --check", "init server --check --inventory private",
		"init server --check --setup",
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(request+" --json"), &out, &diag)
		if code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") {
			t.Errorf("accepted %q: %d %s %s", request, code, out.String(), diag.String())
		}
	}
	if runtime.GOOS != "linux" {
		var out, diag bytes.Buffer
		code := execute(t.Context(), []string{"init", "server", "--check", "--json"}, &out, &diag)
		if code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "Linux host") {
			t.Fatal(code, out.String(), diag.String())
		}
	}
}

func TestSetupMenuStartsWithOneReadOnlyHostCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selected settings.yml")
	for _, tc := range []struct {
		name, config, input string
		blocked             bool
		want                []string
	}{
		{"Server after typo and details", "", "mistake\nd\n\ns\n", false, []string{"init", "server", "--setup"}},
		{"combined", "", "combined\n", false, []string{"init", "combined", "--setup"}},
		{"filter", "", "f\n", false, []string{"init", "filter"}},
		{"file based", path, "filter\nserver\n", false, []string{"init", "server", "--config", path}},
		{"file based combined", path, "c\n", false, []string{"init", "combined", "--config", path}},
		{"blocked", "", "s\n\n", true, nil},
		{"blocked with settings", path, "c\nfilter\n\n", true, nil},
		{"leave", "", "\n", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, diag bytes.Buffer
			g := newGuide(t.Context(), strings.NewReader(tc.input),
				printer{out: &out, width: 80, guided: true}, printer{out: &diag, width: 80}, options{config: tc.config})
			calls := 0
			g.run = func(_ context.Context, o options) (any, int, error) {
				calls++
				if !slices.Equal(o.args, []string{"init", "server"}) || !o.check || o.setup ||
					o.config != "" || o.host != "" || o.id != "" || out.Len() != 0 {
					t.Fatal("unexpected command before role selection", o)
				}
				check := base.ReadinessCheck{Status: "clear", Resource: "Docker inventory"}
				if tc.blocked {
					check.Status, check.Message = "blocked", "Keep this deployment."
				}
				return base.Readiness{Host: "lab", Address: "100.64.0.1", Checks: []base.ReadinessCheck{check}}, 0, nil
			}
			got, err := g.selectTask(false, 6)
			if calls != 1 || !slices.Equal(got, tc.want) || tc.want == nil && !errors.Is(err, back) || tc.want != nil && err != nil {
				t.Fatal(calls, got, err, out.String())
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			if !strings.Contains(text, "Server readiness") || !strings.Contains(text, "No plan saved") ||
				tc.config != "" && strings.Contains(text, "Filter only") ||
				tc.blocked && (!strings.Contains(text, "Keep this deployment") || strings.Contains(text, "Server and Traefik")) {
				t.Fatal(text)
			}
		})
	}
}

func TestSetupReadinessStaysVisibleAtTheRolePrompt(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, status := range []string{"clear", "blocked", "unchecked"} {
			var out bytes.Buffer
			g := newGuide(t.Context(), strings.NewReader("\n"),
				printer{out: &out, width: width, guided: true, ascii: true}, printer{}, options{})
			g.run = func(_ context.Context, o options) (any, int, error) {
				return base.Readiness{Host: "compute", Address: "100.64.0.1", Checks: []base.ReadinessCheck{
					{ID: "docker.inventory", Status: status, Resource: "Docker inventory", Message: "Check local access."},
				}}, 0, nil
			}
			if _, err := g.chooseSetup(); !errors.Is(err, back) {
				t.Fatal("did not return after read-only check", err)
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			wantRole := status == "clear" || status == "unchecked" && os.Geteuid() != 0
			if rowsUsed(out.String(), width) > 24 || !strings.Contains(text, "No plan saved.") ||
				!strings.Contains(text, "Enter back.") || strings.Contains(text, "Combined") != wantRole {
				t.Fatal("role prompt lost the result or offered an invalid role", width, out.String())
			}
		}
	}
}

func TestServerReadinessHelpAndReports(t *testing.T) {
	for _, request := range []string{"doctor --help", "init server --help"} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(request), &out, &diag)
		if code != 0 || diag.Len() != 0 || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "init server --check") {
			t.Fatal(request, code, out.String(), diag.String())
		}
	}
	r := base.Readiness{SchemaVersion: 1, Host: "test-host", Address: "100.64.0.1",
		Checks: []base.ReadinessCheck{{Status: "clear", Resource: "Docker container inventory"}}}
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.render(r, options{check: true}, 0)
		s := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(s, "Local checks passed") || !strings.Contains(s, r.Address) ||
			!strings.Contains(s, "80, 443 and 8082") || !strings.Contains(out.String(), "\nstacksmith init server --setup\n") ||
			strings.Contains(s, "apply") {
			t.Fatal(s)
		}
	}
	r.Checks = append(r.Checks, base.ReadinessCheck{Status: "unchecked", Resource: "Tailscale Serve", Message: "Check access"})
	for _, resource := range []string{"stacksmith_traefik-certificates", "stacksmith_portainer-data",
		"stacksmith_management", "127.0.0.2:8082", "100.64.0.1:443"} {
		r.Checks = append(r.Checks, base.ReadinessCheck{Status: "blocked", Resource: resource, Message: "Preserve existing resources"})
	}
	var out bytes.Buffer
	(printer{out: &out, width: 44, ascii: true}).render(r, options{check: true}, 2)
	s := strings.Join(strings.Fields(out.String()), " ")
	for _, check := range r.Checks[1:] {
		if !strings.Contains(s, check.Resource) {
			t.Fatal("missing", check.Resource, s)
		}
	}
	if !strings.Contains(s, "5 blocked, 1 unchecked, 1 clear") || !strings.Contains(s, "No plan saved") ||
		strings.Contains(s, "Local checks passed") || strings.Index(s, "Tailscale Serve") < strings.Index(s, "100.64.0.1:443") {
		t.Fatal(s)
	}
}
