package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func TestCurrentUpgradeFinishesAtFirstInspection(t *testing.T) {
	// PlanUpgrade's fixture tests cover the live image identities. At the
	// terminal boundary, ensure no second call or approval is possible.
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out, diag bytes.Buffer
			ctx := progress.With(t.Context(), func(s string) { diag.WriteString(s + "\n") })
			p := printer{out: &out, width: width, ascii: true}
			o, err := parse([]string{"upgrade"})
			if err != nil {
				t.Fatal(err)
			}
			o.verbose = verbose
			g := newGuide(ctx, strings.NewReader("y\nyes\n"), p, printer{out: &diag, width: width}, o)
			g.direct = true
			g.fresh = func() error { t.Fatal("nothing to approve"); return nil }
			calls := 0
			g.run = func(ctx context.Context, got options) (any, int, error) {
				calls++
				if !got.interactive || !slices.Equal(got.args, []string{"upgrade"}) || got.id != "" {
					t.Fatal("unexpected action", got)
				}
				progress.Report(ctx, "individual image probe")
				i := plan.Impact{Preserves: []string{"No scheduled work changes."}}.WithResult("Portainer Server 2.99.1", "Traefik 3.5.1")
				return plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil, i), 0, nil
			}
			if err := g.perform(o); err != nil || calls != 1 {
				t.Fatal(err, calls)
			}
			got := strings.Join(strings.Fields(out.String()), " ")
			want := "cedar: All managed services are up to date. Portainer Server 2.99.1 Traefik 3.5.1"
			if !strings.HasPrefix(got, want) || !verbose && got != want || strings.Contains(got, "> ") ||
				strings.Contains(got, "Single-use") || strings.Contains(diag.String(), "individual image probe") != verbose ||
				strings.Count(diag.String(), "\n") != 1 {
				t.Fatal(out.String(), diag.String())
			}
		}
	}
}

func TestCurrentUpgradeExplicitPreviewStillStopsWithEvidence(t *testing.T) {
	for _, args := range [][]string{{"plan", "upgrade"}, {"upgrade", "--plan"}} {
		var out bytes.Buffer
		o, err := parse(args)
		if err != nil {
			t.Fatal(err)
		}
		g := simulatedTask(t, &out, "")
		g.direct, g.p.guided = true, false
		p := plan.New(time.Now(), plan.Request{Action: "upgrade"}, discovery.Snapshot{Host: "cedar"}, nil, plan.Impact{}.WithResult("Traefik 3.5.1"))
		g.run = func(_ context.Context, got options) (any, int, error) {
			if got.interactive || !slices.Equal(o.args, got.args) {
				t.Fatal(got)
			}
			return p, 0, nil
		}
		if err := g.perform(o); err != nil || !strings.Contains(out.String(), "All managed services are up to date.") ||
			!strings.Contains(out.String(), "Traefik 3.5.1") || strings.Contains(out.String(), "apply --plan") ||
			strings.Contains(out.String(), "resume") || strings.Contains(out.String(), "> ") {
			t.Fatal(err, out.String())
		}
	}
}

func TestRejectInvalidScopeBeforeAccess(t *testing.T) {
	for _, line := range []string{
		"verify --catalog /apps", "verify --catalog /apps --host cedar", "verify --catalog /apps --fleet",
		"status cedar --fleet", "discover cedar --fleet", "export cedar --fleet", "brief cedar --fleet",
		"version extra", "init typo", "plan apply", "plan rollout status", "rollout approve:abc",
		"rollout start", "rollout start:bad/name", "rollout next:bad", "rollout other", "catalog list --fleet",
		"secrets list demo --fleet", "prepare demo --host cedar --catalog /apps", "verify demo --host cedar --catalog C:/apps",
		"plan --fleet", "plan --host cedar", "plan maintenance --host cedar", "maintenance --plan --host cedar",
		"plan maintenance pause --fleet", "plan maintenance agent-vlatest --host cedar",
		"plan init server --host cedar --config local.yml", "plan init combined --fleet --config /srv/../server.yml",
	} {
		args := append(strings.Fields(line), "--inventory", "never-open-this-file.yml", "--json")
		o, err := parse(args)
		if err == nil || strings.Contains(err.Error(), "select --host or --fleet") {
			t.Fatal("request was not stopped at its scope error", line, o, err)
		}
		var out, diag bytes.Buffer
		if code := execute(t.Context(), args, &out, &diag); code != 1 || !json.Valid(out.Bytes()) || diag.Len() != 0 ||
			strings.Contains(out.String(), "never-open") || !strings.Contains(out.String(), "operation.failed") {
			t.Fatal(line, code, out.String(), diag.String())
		}
	}
	for _, line := range []string{"--catalog /apps verify demo --host cedar", "verify demo --host cedar --catalog /apps"} {
		o, err := parse(strings.Fields(line))
		if err != nil || !slices.Equal(o.remote, []string{"verify", "demo", "--catalog", "/apps"}) {
			t.Fatal(line, o, err)
		}
	}
}

func TestHelpFollowsTheTaskAndKeepsPreviews(t *testing.T) {
	read := func(line string, want int) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(line), &out, &diag)
		if code != want || (want == 0) != (diag.Len() == 0) || (want == 0) != (out.Len() != 0) {
			t.Fatalf("%s: exit %d, stdout %s, stderr %s", line, code, out.String(), diag.String())
		}
		return out.String() + diag.String()
	}
	for _, line := range []string{"upgrade", "update cli", "init combined", "join", "maintenance disable"} {
		want := read("plan "+line+" --help", 0)
		for _, variant := range []string{line + " --plan -h", "help " + line + " --plan", "--help " + line + " --plan", line + " -h --plan"} {
			got := read(variant, 0)
			if got != want || !strings.Contains(got, "plan "+line) || strings.Contains(got, "\nstacksmith "+line+"\n") {
				t.Errorf("%s changed the scope: %s", variant, got)
			}
		}
	}
	if got := read("update --plan --help", 0); !strings.Contains(got, "update cli --plan") ||
		!strings.Contains(got, "plan update") || strings.Contains(got, "\nstacksmith update\n") {
		t.Fatal(got)
	}
	for _, tc := range []struct{ line, same string }{
		{"--help setup", "setup -h"}, {"help join --help", "join -h"}, {"help upgrade --check", "upgrade -h"},
	} {
		if read(tc.line, 0) != read(tc.same, 0) {
			t.Error(tc)
		}
	}
	for _, tc := range []struct{ line, want string }{
		{"init typo --help", "init --help"}, {"maintenance pause -h", "maintenance --help"},
		{"help check", "--help --verbose"}, {"plan apply --help", "plan --help"},
		{"plan rollout --help", "plan --help"}, {"upgrade --check", "upgrade --plan"},
		{"update server --tag v1.0.0", "update server --plan"},
	} {
		if got := read(tc.line, 1); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s", tc.line, got)
		}
	}
}
