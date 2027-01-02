package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
)

func TestUpdateRoutingKeepsExplicitServicesAndAutomationSeparate(t *testing.T) {
	for _, tc := range []struct {
		request     string
		interactive bool
		want        string
	}{
		{"update", true, "update cli"},
		{"update", false, ""},
		{"update --plan", true, ""},
		{"update --json", true, ""},
		{"update --host first", true, ""},
		{"update --fleet", true, ""},
		{"update --host first --plan", true, "plan update"},
		{"plan update --host first", false, "plan update"},
		{"plan update", true, "plan update"},
		{"update server", true, "update server"},
		{"update cli --plan", false, "update cli"},
		{"maintenance update", true, "maintenance update"},
		{"upgrade --plan", true, "upgrade"},
		{"plan upgrade", false, "plan upgrade"},
	} {
		o, err := parse(strings.Fields(tc.request))
		if err != nil {
			t.Fatal(err)
		}
		err = o.routeUpdate(tc.interactive)
		if tc.want == "" {
			if !errors.Is(err, errAmbiguousUpdate) {
				t.Fatalf("%s: %v", tc.request, err)
			}
			continue
		}
		if err != nil || strings.Join(o.args, " ") != tc.want || o.host != "" && !slices.Equal(o.remote, o.args) {
			t.Fatalf("%s: %v, %+v", tc.request, err, o)
		}
	}
	for _, cmd := range []string{"upgrade agent", "upgrade --host first --plan", "plan upgrade --fleet", "upgrade --inventory hosts", "upgrade --config settings", "upgrade --catalog /apps"} {
		if _, err := parse(strings.Fields(cmd)); err == nil {
			t.Errorf("accepted %q", cmd)
		}
	}
}

func TestUpdateDiagnosticsUseAnExplicitTarget(t *testing.T) {
	for _, cmd := range []string{"update cli v0.5.0", "update v0.5.0", "update cli --tag", "update cli --commit " + strings.Repeat("a", 40), "update cli --tag v0.5.0"} {
		var out, diag bytes.Buffer
		args := strings.Fields(cmd)
		tag := "vX.Y.Z"
		if cmd == "update cli --tag v0.5.0" {
			tag = "v0.5.0"
		}
		if code := execute(t.Context(), args, &out, &diag); code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), "\nstacksmith update cli --tag "+tag+" --commit SHA --plan\n") || !strings.Contains(strings.Join(strings.Fields(diag.String()), " "), "independently approved 40-character commit") {
			t.Fatalf("%s: %d %s %s", cmd, code, out.String(), diag.String())
		}
	}
	for _, cmd := range []string{"update", "update --plan", "update --fleet", "update --host atlas"} {
		var out, diag bytes.Buffer
		if code := execute(t.Context(), append(strings.Fields(cmd), "--json"), &out, &diag); code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "plan update") || bytes.Contains(out.Bytes(), []byte("> ")) {
			t.Fatalf("%s: %d %s %s", cmd, code, out.String(), diag.String())
		}
	}
	for _, scope := range []string{"--host compute", "--fleet"} {
		for _, mode := range []string{"", "--verbose"} {
			var out, diag bytes.Buffer
			args := append(strings.Fields("update "+scope+" "+mode), "--inventory", "my hosts.yml")
			if code := execute(t.Context(), args, &out, &diag); code != 1 || out.Len() != 0 ||
				!strings.Contains(diag.String(), "\nstacksmith plan update "+scope+" --inventory 'my hosts.yml'\n") ||
				strings.Contains(diag.String(), "sudo stacksmith") || strings.Contains(diag.String(), "Choose one inventory host") {
				t.Fatalf("lost the selected destination: %s", diag.String())
			}
		}
	}
}

func TestOperatorHandoffForwardsOnlyOneCanonicalTask(t *testing.T) {
	tag, sha := "v0.5.0", strings.Repeat("c", 40)
	config := filepath.Join(t.TempDir(), "private settings")
	roots := []string{filepath.Join(t.TempDir(), "O'Neil & Co")}
	for _, input := range [][]string{
		{"plan", "update"},
		{"update", "cli", "--tag", tag, "--commit", sha, "--plan", "--ascii", "--verbose"},
		{"update", "cli", "--candidate", "v0.7.0", "--plan", "--ascii"},
		{"upgrade", "--plan"},
		{"join", "admin.mydomain.test", "--config", config},
		{"prepare", "demo", "--catalog", roots[0]},
		{"init", "combined", "--setup"},
		{"work"}, {"uninstall"}, {"uninstall", "cli"},
	} {
		o, err := parse(input)
		if err != nil {
			t.Fatal(err)
		}
		argv, err := o.operatorArgs(true)
		if err != nil || !slices.Equal(argv, input) {
			t.Fatalf("bad handoff for %v: %v %v", input, argv, err)
		}
	}
	for _, input := range [][]string{
		{"apply", "--plan", strings.Repeat("a", 64)},
		{"update"}, {"version"}, {"status"}, {"doctor"}, {"work"},
		{"upgrade", "--json"}, {"prepare", "demo", "--catalog", "relative"},
		{"prepare", "bad;task", "--catalog", roots[0]},
		{"join", "bad/name"}, {"join", "admin.mydomain.test", "--config", config + "\n"},
		{"init", "server", "--check"}, {"plan", "adopt", "--host", "elsewhere"},
		{"maintenance", "agent-v2.10.1"}, {"plan", "plan", "update"},
		{"update", "cli", "--tag", tag}, {"uninstall", "cli", "--verbose", "extra"},
	} {
		o, err := parse(input)
		if err != nil {
			continue
		}
		if argv, err := o.operatorArgs(false); err == nil || len(argv) != 0 {
			t.Fatalf("accepted a non-local or unsafe task %v as %v", input, argv)
		}
	}
	if _, err := (options{args: []string{"update", "cli"}, tag: tag}).operatorArgs(false); !errors.Is(err, cliupdate.ErrReleaseSyntax) {
		t.Fatal("incomplete selection could reach sudo", err)
	}
}

func TestCandidateOnlyNamesOneLocalCLIRelease(t *testing.T) {
	for _, args := range []string{"update cli --candidate v0.7.0", "plan update cli --candidate v0.7.0", "update cli --candidate v0.7.0 --plan"} {
		o, err := parse(strings.Fields(args))
		if err != nil || !o.candidate || o.tag != "v0.7.0" || o.commit != "" || o.id != "" {
			t.Fatal(args, o, err)
		}
	}
	for _, args := range []string{
		"update --candidate v0.7.0", "update server --candidate v0.7.0",
		"plan upgrade --candidate v0.7.0", "status --candidate v0.7.0",
		"update cli --candidate", "update cli --candidate latest", "update cli --candidate v0.7.0-rc.1",
		"update cli --candidate v0.07.0", "update cli --candidate v0.7.0 --candidate v0.8.0",
		"update cli --candidate v0.7.0 --fleet", "update cli --candidate v0.7.0 --host atlas",
		"update cli --candidate v0.7.0 --tag v0.7.0", "update cli --candidate v0.7.0 --commit " + strings.Repeat("c", 40),
		"update cli --tag v0.7.0 --candidate v0.7.0", "apply --plan " + strings.Repeat("c", 64) + " --candidate v0.7.0",
	} {
		var out, diag bytes.Buffer
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Fatalf("accepted %s", args)
		}
		if code := execute(t.Context(), append(strings.Fields(args), "--json"), &out, &diag); code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}

func TestUnconfirmedReceiptNeverClaimsSuccess(t *testing.T) {
	for _, task := range []string{"backup", "uninstall", "init", "prepare", "upgrade"} {
		var out bytes.Buffer
		(printer{out: &out, width: 44, ascii: true}).receipt(control.Receipt{Host: "compute", Action: task, Status: "failed"}, options{})
		s := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(s, "compute") || !strings.Contains(s, "Do not replay") || strings.Contains(s, "Backup verified") || strings.Contains(s, "Removed the CLI") || strings.Contains(s, "Preparation complete") {
			t.Error(task, s)
		}
	}
}

func TestExplicitPreviewsCannotStartAChangeEvenWhenInterrupted(t *testing.T) {
	for _, task := range []string{"update cli", "uninstall cli", "uninstall all --purge", "backup notes", "adopt agent"} {
		for _, request := range []string{"plan " + task, task + " --plan"} {
			for _, verbose := range []bool{false, true} {
				o, err := parse(strings.Fields(request))
				if err != nil || !o.localPreview() || o.offerDecision() {
					t.Fatal(request, err)
				}
				o.verbose = verbose
				for _, width := range []int{20, 44, 80} {
					var out bytes.Buffer
					p := printer{out: &out, width: width, ascii: true}
					for _, report := range []func(){
						func() { p.interruptedSession("cedar", o) },
						func() { p.failure(o, context.Canceled) },
						func() { p.accessUnconfirmed(o) },
					} {
						out.Reset()
						report()
						got := strings.Join(strings.Fields(out.String()), " ")
						if !strings.Contains(got, "No change started.") || strings.Contains(got, "recover") ||
							strings.Contains(got, "Do not replay") || strings.Contains(got, removalCheckGuide) ||
							strings.Contains(got, "interrupted") != strings.Contains(out.String(), "\nsudo stacksmith work\n") {
							t.Fatal(request, out.String())
						}
					}
				}
			}
		}
	}
	for _, request := range []string{"update cli", "uninstall all --purge", "apply --plan " + strings.Repeat("a", 64), "plan adopt agent"} {
		o, err := parse(strings.Fields(request))
		o.interactive = request == "plan adopt agent" // Guided selection can reach approval.
		if err != nil || o.localPreview() {
			t.Fatal(request, err)
		}
	}
}

func TestInterruptedResumeDoesNotAssumeCLIStillUsable(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.interruptedSession("cedar", options{args: []string{"work"}})
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, step := range []string{"cedar", "Do not replay", "CLI update", "sudo stacksmith-recover", "removal", removalCheckGuide, "other work", "sudo stacksmith work"} {
			var found bool
			if _, text, found = strings.Cut(text, step); !found {
				t.Fatal(step, out.String())
			}
		}
	}
}
