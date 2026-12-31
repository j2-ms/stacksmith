package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestRemotePlanShorthand(t *testing.T) {
	const scope = " --host spark --inventory private.yml --json"
	for _, change := range []string{
		"adopt --component maintenance",
		"init server --config /etc/approved.yml",
		"prepare app --catalog /a --catalog /b",
	} {
		want, err := parse(strings.Fields("plan " + change + scope))
		if err != nil {
			t.Fatal(err)
		}
		for _, args := range []string{change + " --plan" + scope, "--plan " + change + scope} {
			got, err := parse(strings.Fields(args))
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %+v, %v; want %+v", args, got, err, want)
			}
		}
	}
}

func TestRemoteCatalogOrderSurvivesLeadingOptions(t *testing.T) {
	for _, task := range []string{"prepare demo --plan", "catalog search demo", "verify demo", "secrets list demo"} {
		want, err := parse(strings.Fields(task + " --host spark --catalog /a --catalog /b"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := parse(strings.Fields("--catalog /a " + task + " --catalog /b --host spark"))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %v, %v, want %v", task, got.remote, err, want.remote)
		}
	}
}

func TestRemotePlanScope(t *testing.T) {
	for _, tc := range []struct {
		args string
		req  plan.Request
		ok   bool
	}{
		{"adopt --component maintenance", plan.Request{Action: "adopt", Target: "maintenance"}, true},
		{"adopt", plan.Request{Action: "adopt", Target: "maintenance"}, false},
		{"adopt", plan.Request{Action: "update"}, false},
		{"adopt", plan.Request{Action: "adopt", Tag: "v1.2.3"}, false},
		{"adopt", plan.Request{Action: "adopt", Commit: "unexpected"}, false},
		{"adopt", plan.Request{Action: "adopt", PublishedStable: true}, false},
		{"adopt", plan.Request{Action: "adopt", Candidate: true}, false},
		{"adopt", plan.Request{Action: "adopt", Reconciled: []string{"unexpected"}}, false},
		{"adopt", plan.Request{Action: "adopt", Catalogs: []string{"/other"}}, false},
		{"init server --config /a", plan.Request{Action: "init", Target: "server", Config: "/a"}, true},
		{"init server --config /a", plan.Request{Action: "init", Target: "server", Config: "/b"}, false},
		{"prepare app", plan.Request{Action: "prepare", Target: "app", Catalogs: []string{"/remote"}}, true},
		{"prepare app --catalog /a --catalog /b", plan.Request{Action: "prepare", Target: "app", Catalogs: []string{"/a", "/b"}}, true},
		{"--catalog /a prepare app --catalog /b", plan.Request{Action: "prepare", Target: "app", Catalogs: []string{"/a", "/b"}}, true},
		{"prepare app --catalog /a --catalog /b", plan.Request{Action: "prepare", Target: "app", Catalogs: []string{"/b", "/a"}}, false},
	} {
		o, err := parse(strings.Fields(tc.args + " --plan --host spark --inventory private.yml"))
		if err != nil {
			t.Fatal(err)
		}
		x := plan.New(time.Now(), tc.req, discovery.Snapshot{Host: "spark"}, nil, testPlan().Impact)
		data, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		r := fleet.Result{Name: "spark", Output: data}
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true}
		ok := p.remoteResult(r, o)
		cmd := "\nstacksmith apply --plan " + x.ID + " --host spark --inventory private.yml\n"
		if ok != tc.ok || strings.Contains(out.String(), cmd) != tc.ok {
			t.Errorf("%s %+v: %v %q", tc.args, tc.req, ok, out.String())
		}
	}
}

// Let the Linux SSH fixture return a real, unexpired document without
// duplicating the plan ID calculation in Python or staging a host change.
func TestSavedPlanFixture(t *testing.T) {
	if os.Getenv("STACKSMITH_TEST_PLAN") != "1" {
		t.Skip("run via tests/terminal.py")
	}
	x := plan.New(time.Now(), plan.Request{Action: "adopt", Target: "maintenance"},
		discovery.Snapshot{Host: "compute"}, nil, testPlan().Impact)
	if err := json.NewEncoder(os.Stdout).Encode(x); err != nil {
		t.Fatal(err)
	}
}
