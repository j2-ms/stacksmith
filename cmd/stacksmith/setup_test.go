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
	for _, args := range []string{"--setup", "status --setup", "init combined --setup", "plan init server --setup",
		"init server --setup --config /tmp/test", "init server --setup --host x", "init server --setup --fleet",
		"init server --setup --check", "init server --setup --plan", "init server --setup --setup"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	for _, flags := range []string{"", " --json"} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields("init server --setup"+flags), &out, &diag)
		if code != 1 || strings.Contains(out.String()+diag.String(), "> ") ||
			flags == "" && (out.Len() != 0 || !strings.Contains(diag.String(), "terminal")) ||
			flags != "" && (diag.Len() != 0 || !json.Valid(out.Bytes())) {
			t.Fatal(code, out.String(), diag.String())
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, width: 20}
	p.failure(options{args: []string{"plan", "init", "server"}}, base.ErrServerInputs)
	if !strings.Contains(out.String(), "\n"+sudoCLI+"init server --setup\n") {
		t.Fatal(out.String())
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
}
