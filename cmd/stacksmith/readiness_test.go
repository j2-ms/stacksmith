package main

import (
	"bytes"
	"encoding/json"
	"runtime"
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
			!strings.Contains(s, "80, 443 and 8082") || !strings.Contains(out.String(), "\n"+sudoCLI+"init server --setup\n") ||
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
