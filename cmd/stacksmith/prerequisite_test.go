package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/base"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestPrerequisitesOnFirstRequestAndReturn(t *testing.T) {
	s := discovery.Snapshot{Host: "cedar", OS: "linux"}
	gap := &control.InventoryError{Host: s.Host, OS: s.OS, Seen: 2,
		Issues: []string{"docker.inspect-incomplete", "docker.metadata-incomplete", "private-fixture"}, RecoveryPending: true}
	r := base.Readiness{Host: s.Host, Checks: []base.ReadinessCheck{
		{ID: "docker.inventory", Resource: "Docker list", Status: "unchecked"},
		{ID: "docker.labels", Resource: "Container labels", Status: "unchecked", Message: "Check the provider labels."},
		{ID: "host.health.8082", Resource: "Health port 8082", Status: "blocked", Message: "Address in use."},
	}}
	for _, verbose := range []bool{false, true} {
		for _, width := range []int{20, 44, 80} {
			var diag bytes.Buffer
			p := printer{out: &diag, width: width, ascii: true}
			read := func() string {
				result := strings.Join(strings.Fields(diag.String()), " ")
				diag.Reset()
				return result
			}
			o := options{args: []string{"backup", "demo"}, verbose: verbose}
			p.failure(o, gap)
			got := read()
			for _, fact := range []string{"Some container details", "metadata could not be verified", "Check that Docker is running", "Preserve the journal", "sudo stacksmith status"} {
				if strings.Count(got, fact) != 1 {
					t.Fatal(fact, got)
				}
			}
			if strings.Contains(got, "private-fixture") || strings.Contains(got, "/var/run/docker.sock") != verbose || strings.Contains(got, "2 containers") != verbose {
				t.Fatal(got)
			}

			p.failure(options{args: []string{"init", "combined"}, verbose: verbose}, r.Err())
			blocked := read()
			if !strings.Contains(blocked, "Health port 8082") || !strings.Contains(blocked, "Check that Docker is running") || strings.Contains(blocked, "Container labels") != verbose {
				t.Fatal(blocked)
			}

			x := plan.New(time.Now(), plan.Request{Action: "backup", Target: "demo"}, s, nil, plan.Impact{})
			g := guide{ctx: t.Context(), diag: p, defaults: o, recheck: func(context.Context, string, string) (plan.Plan, error) { return x, gap }}
			if err := g.recheckPlan(savedItem(x)); !errors.Is(err, applyFailed) {
				t.Fatal(err)
			}
			again := read()
			if !strings.HasSuffix(again, got) || !strings.Contains(again, "No change started") || strings.Contains(again, "inventory required") {
				t.Fatal(again)
			}
		}
	}
}

func TestEmptyRemoteImpactNeverDecidesForTheOperator(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		for _, req := range []plan.Request{{Action: "prepare", Target: "demo"}, {Action: "init", Target: "filter"}} {
			filter := req.Action == "init"
			var impact plan.Impact
			if filter {
				impact.Verification = []string{"Testing the socket may start the service."}
			}
			x := plan.New(time.Now(), req, discovery.Snapshot{Host: "cedar"}, nil, impact)
			var out bytes.Buffer
			p := printer{out: &out, width: 44, ascii: true}
			p.review(x, options{args: []string{"plan", req.Action, req.Target}, host: x.Host, inventory: "fleet.yml", verbose: verbose})
			got := strings.Join(strings.Fields(out.String()), " ")
			if strings.Contains(got, "apply --plan "+x.ID) != filter || strings.Contains(got, "work "+x.ID) == filter ||
				strings.Contains(got, "No file changes needed") || strings.Contains(got, "may start the service") != filter {
				t.Fatal(got)
			}
		}
	}
}
