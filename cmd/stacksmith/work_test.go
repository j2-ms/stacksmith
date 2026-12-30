package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestWorkRejectsRemoteAndChangeOptions(t *testing.T) {
	cases := []string{
		"work --host probe --inventory should-not-open.yml", "work --fleet", "work removal --host probe",
		"work --catalog /private", "work --config /private", "work --plan", "work short",
		"work removal extra", "work --reconciled " + strings.Repeat("b", 64),
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		cases = append(cases, "work", "work removal")
	}
	for _, tc := range cases {
		var out, diag bytes.Buffer
		code := execute(t.Context(), append(strings.Fields(tc), "--json"), &out, &diag)
		var failure struct {
			SchemaVersion int
			Error         struct{ Code string }
		}
		if code != 1 || json.Unmarshal(out.Bytes(), &failure) != nil || failure.SchemaVersion != 1 ||
			failure.Error.Code != "operation.failed" || diag.Len() != 0 || strings.Contains(out.String(), "should-not-open") {
			t.Fatalf("%s: %d %q %q", tc, code, out.String(), diag.String())
		}
	}
}

func TestDeferralNamesSavedWorkMenuEntry(t *testing.T) {
	for _, tc := range []struct {
		direct bool
		answer string
	}{{false, "\n\n"}, {true, "No\n"}} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true, guided: !tc.direct}
		g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.answer)), p: p, diag: p, fresh: func() error { return nil }}
		if tc.direct {
			if code := g.directReview(testPlan()); code != 0 {
				t.Fatal(code, out.String())
			}
		} else if err := g.review(testPlan()); err != nil {
			t.Fatal(err, out.String())
		}
		_, hint, ok := strings.Cut(out.String(), "Plan saved.")
		if !ok || !strings.Contains(strings.Join(strings.Fields(hint), " "), `choose "`+savedWorkLabel+`"`) {
			t.Fatalf("direct=%t: %s", tc.direct, out.String())
		}
	}
}

func TestSavedWorkMenuUsesListedIDAndCannotApply(t *testing.T) {
	id := strings.Repeat("a", 64)
	item := control.WorkItem{ID: id, Host: "compute", Action: "update", Target: "cli", Status: "unused", Marker: "absent", Journal: "absent",
		Created: time.Now(), Expires: time.Now().Add(time.Minute)}
	for _, width := range []int{44, 80} {
		for _, tc := range []struct {
			input string
			want  []string
			code  int
		}{
			{"13\n99\n1\nq\n", []string{"work", "work " + id}, 0},
			{"13\nr\nq\n", []string{"work", "work removal"}, 0},
			{"13\nb\nq\n", []string{"work"}, 0},
			{"13\n\nq\n", []string{"work"}, 0},
			{"13\nq\n", []string{"work"}, 0},
			{"13\n1", []string{"work"}, 1},
		} {
			var out, diag bytes.Buffer
			var calls []string
			g := guide{ctx: t.Context(), input: bufio.NewReader(strings.NewReader(tc.input)), p: printer{out: &out, width: width, ascii: true}, diag: printer{out: &diag, width: width}}
			g.run = func(_ context.Context, o options) (any, int, error) {
				call := strings.Join(o.args, " ")
				calls = append(calls, call)
				x := item
				switch call {
				case "work":
				case "work " + id:
					x.Impact = &plan.Impact{Changes: []string{"Original impact"}, Recovery: "Preserve the original files"}
				case "work removal":
					return control.RemovalReport{SchemaVersion: 1, Host: "compute", State: "present",
						RemovalChecks:  cliupdate.RemovalChecks{Blockers: []string{"filter socket"}, Unavailable: []string{"unreadable maintenance journal"}},
						ExternalReview: []string{"fleet callers"}}, 2, nil
				default:
					t.Fatalf("unexpected action from a read-only menu: %v", o)
				}
				return control.WorkReport{SchemaVersion: 1, Host: "compute", State: "present", Items: []control.WorkItem{x}}, 0, nil
			}
			if code := g.home(false); code != tc.code || !slices.Equal(calls, tc.want) {
				t.Fatalf("%q: exit %d calls %v, wanted %v, %s", tc.input, code, calls, tc.want, out.String())
			}
			text := out.String()
			selection, _, _ := strings.Cut(tc.input, "\n")
			if !strings.Contains(text, "\n"+selection+" "+savedWorkLabel+"\n") {
				t.Fatal("the saved-work hint must name the menu entry that opens work", text)
			}
			if !strings.Contains(text, "\n"+id+"\n") || strings.Contains(text, "apply --plan") || strings.Contains(text, "Decision") ||
				strings.Contains(text, "Original impact") != slices.Contains(tc.want, "work "+id) {
				t.Fatal(text)
			}
			if slices.Contains(tc.want, "work removal") {
				for _, want := range []string{"Confirmed blockers", "filter socket", "Unavailable evidence", "unreadable maintenance journal", "Owner review", "fleet callers"} {
					if !strings.Contains(text, want) {
						t.Errorf("missing %q in %s", want, text)
					}
				}
			}
		}
	}
}
