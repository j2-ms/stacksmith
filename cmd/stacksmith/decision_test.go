package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestDirectConfirmationScope(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"update cli", true}, {"uninstall cli", true}, {"init server --setup", true},
		{"maintenance disable", true}, {"plan update cli", false}, {"update cli --plan", false},
		{"update cli --json", false}, {"update --host compute --plan", false},
		{"update --fleet", false}, {"apply --plan " + strings.Repeat("a", 64), false},
		{"init server --check", false}, {"work", false}, {"update cli --help", false},
	} {
		o, err := parse(strings.Fields(tc.command))
		if err != nil || o.offerDecision() != tc.want {
			t.Errorf("%q: offer decision %v, error %v", tc.command, o.offerDecision(), err)
		}
	}
}

type disconnectedDisplay struct{}

func (disconnectedDisplay) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestReviewStopsBeforeApproval(t *testing.T) {
	valid := testPlan()
	changed := valid
	changed.Host = "elsewhere"
	expired := plan.New(time.Now().Add(-2*plan.Lifetime), valid.Request, discovery.Snapshot{Host: valid.Host}, nil, valid.Impact)
	unsafe := func(request plan.Request) plan.Plan {
		return plan.New(time.Now(), request, discovery.Snapshot{Host: valid.Host}, nil, valid.Impact)
	}
	for _, tc := range []struct {
		name string
		x    plan.Plan
		out  io.Writer
	}{
		{"expired", expired, io.Discard},
		{"wrong host", changed, io.Discard},
		{"hidden config", unsafe(plan.Request{Action: "init", Config: "/settings\tfile"}), io.Discard},
		{"hidden catalogue", unsafe(plan.Request{Action: "prepare", Catalogs: []string{"/a\u202eb"}}), io.Discard},
		{"unreadable terminal", valid, io.Discard},
		{"disconnected display", valid, disconnectedDisplay{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGuide(t.Context(), strings.NewReader("record\n"), printer{out: tc.out, width: 44}, printer{out: io.Discard}, options{})
			g.fresh = func() error {
				if tc.name != "unreadable terminal" {
					t.Fatal("asked for a decision on an invalid or undisplayed review")
				}
				return errors.New("no fresh input")
			}
			g.run = func(context.Context, options) (any, int, error) {
				t.Fatal("unexpected dispatch")
				return nil, 1, nil
			}
			if g.directReview(tc.x) != 1 {
				t.Fatal("expected the review to stop")
			}
		})
	}
}

func TestExplicitPlanHelpKeepsPreviewScope(t *testing.T) {
	for _, action := range []string{"update cli", "uninstall cli", "init server", "maintenance disable"} {
		var out, diag bytes.Buffer
		args := strings.Fields("plan " + action + " --help")
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 {
			t.Fatal(code, diag.String())
		}
		if strings.Count(out.String(), "\nsudo stacksmith plan "+action) != 2 ||
			strings.Contains(out.String(), "\nsudo stacksmith "+action) ||
			!strings.Contains(out.String(), "and stops.") {
			t.Fatal(out.String())
		}
	}
}

func TestLostReceiptStopsWithoutOfferingAnotherAction(t *testing.T) {
	var diag bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader("c\n"), printer{out: disconnectedDisplay{}, width: 44}, printer{out: &diag, width: 80}, options{})
	g.run = func(context.Context, options) (any, int, error) {
		t.Fatal("a display failure must stop the session")
		return nil, 1, nil
	}
	if err := g.afterChange(control.Receipt{Status: "applied"}, options{}); !errors.Is(err, applyFailed) ||
		!strings.Contains(diag.String(), "operation journal") {
		t.Fatal(err, diag.String())
	}
}

func TestPostChangeCheckUsesTheSelectedAppAndSource(t *testing.T) {
	var out bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader("c\nq\n"), printer{out: &out, width: 44, guided: true}, printer{out: io.Discard}, options{})
	x := control.Receipt{Action: "prepare", Target: "app", Host: "compute", Status: "applied", Catalogs: []string{"/catalogue one"}}
	checked := 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		checked++
		if !slices.Equal(o.args, []string{"verify", "app"}) || !slices.Equal(o.roots, x.Catalogs) || o.id != "" {
			t.Fatal(o)
		}
		return "Checked", 0, nil
	}
	if err := g.afterChange(x, options{}); !errors.Is(err, quit) || checked != 1 || strings.Contains(out.String(), "sudo ") {
		t.Fatal(err, checked, out.String())
	}
}

func TestMenuHelpNeverRunsTheExample(t *testing.T) {
	var out bytes.Buffer
	g := newGuide(t.Context(), strings.NewReader("9\nwrong\nupdate cli\n\n11\n\nh\nq\n"), printer{out: &out, width: 80}, printer{out: io.Discard}, options{})
	calls := 0
	g.run = func(_ context.Context, o options) (any, int, error) {
		calls++
		if !slices.Equal(o.args, []string{"update", "cli"}) {
			t.Fatal(o)
		}
		return nil, 1, errors.New("unavailable")
	}
	if code := g.home(false); code != 0 || calls != 1 || strings.Count(out.String(), "Stacksmith · update cli\n") != 2 {
		t.Fatal(code, calls, out.String())
	}
}
