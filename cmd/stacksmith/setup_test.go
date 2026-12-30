package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/base"
)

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

func TestDeviceCorrectionRetainsOtherAnswers(t *testing.T) {
	s := &base.ServerSetup{Address: "100.64.0.1"}
	if err := setDevices(s, "100.64.0.2, 100.64.0.3", true); err != nil {
		t.Fatal(err)
	}
	if err := setDevices(s, "100.64.0.4", false); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"100.64.0.1", "100.64.0.4", "100.64.0.0/10", "100.64.0.5,", "none"} {
		if err := setDevices(s, value, true); err == nil || !slices.Equal(s.Config.AdminIPs, []string{"100.64.0.2", "100.64.0.3"}) {
			t.Fatal("unsafe correction or lost answers", value)
		}
	}
	if err := setDevices(s, "none", false); err != nil || len(s.Config.AgentIPs) != 0 {
		t.Fatal(err, s.Config.AgentIPs)
	}
	if setDevices(s, "local", true) == nil || setDevices(s, "local", false) == nil {
		t.Fatal("local needs an explicit browser device and administrator scope")
	}
	if err := setDevices(s, "100.64.0.2, local", true); err != nil ||
		!slices.Equal(s.Config.AdminIPs, []string{"100.64.0.2", s.Address}) {
		t.Fatal(err, s.Config.AdminIPs)
	}
	if err := setDevices(s, "100.64.0.2", true); err != nil || slices.Contains(s.Config.AdminIPs, s.Address) {
		t.Fatal("keeping the Server in the administrator list must be explicit")
	}
}
