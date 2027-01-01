package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestInvalidCommandsFailClosed(t *testing.T) {
	for _, args := range []string{"apply", "apply --plan bad", "plan apply", "--host a --fleet status", "plan", "adopt --yes", "init --dryrun", "catalog bad", "--component", "plan rollout approve:a", "rollout approve:a --plan", "rollout --component approve:a", "--host a --host b status", "--inventory fleet.yml apply", "--plan status", "doctor op@target --fleet"} {
		var out, stderr bytes.Buffer
		if code := execute(context.Background(), append(strings.Fields(args), "--json"), &out, &stderr); code != 1 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") || stderr.Len() != 0 {
			t.Errorf("%q code=%d out=%s", args, code, out.String())
		}
	}
}

func TestReconciledIDsAreOnlyForLocalRemovalPreview(t *testing.T) {
	first, second := strings.Repeat("1", 64), strings.Repeat("2", 64)
	valid := []string{"uninstall", "cli", "--reconciled", first}
	o, err := parse(append(valid, "--reconciled", second))
	if err != nil || len(o.reconciled) != 2 || o.reconciled[0] != first || o.reconciled[1] != second {
		t.Fatal(o, err)
	}
	for _, args := range [][]string{
		{"--reconciled", first}, {"status", "--reconciled", first}, {"plan", "adopt", "--reconciled", first},
		{"apply", "--plan", second, "--reconciled", first},
		{"uninstall", "cli", "--reconciled"}, {"uninstall", "cli", "--reconciled", "short"},
		append(valid, "--host", "compute"), append(valid, "--fleet"), append(valid, "--reconciled", first),
	} {
		if _, err := parse(args); err == nil {
			t.Error("accepted", args)
		}
	}
}
func TestNoImplicitApply(t *testing.T) {
	x, e := parse([]string{"plan", "adopt", "--component", "maintenance", "--json"})
	if e != nil || !x.asJSON || x.id != "" || strings.Join(x.args, " ") != "plan adopt maintenance" {
		t.Fatal(x, e)
	}
}

func TestLicenses(t *testing.T) {
	license, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	notice, err := os.ReadFile("../../NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	var out, stderr bytes.Buffer
	if code := execute(t.Context(), []string{"licenses"}, &out, &stderr); code != 0 || stderr.Len() != 0 || out.String() != string(license)+"\n"+string(notice) {
		t.Fatalf("licenses exit %d, stderr %q, output length %d", code, stderr.String(), out.Len())
	}
	out.Reset()
	if code := execute(t.Context(), []string{"licenses", "--json"}, &out, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("licenses --json exit %d, stderr %q", code, stderr.String())
	}
	var result struct {
		SchemaVersion         int
		SPDX, License, Notice string
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.SchemaVersion != 1 || result.SPDX != "Apache-2.0" || result.License != string(license) || result.Notice != string(notice) {
		t.Error("JSON is missing license information")
	}
	for _, command := range []string{
		"licenses extra", "licenses --host server", "licenses --fleet", "plan licenses --fleet",
		"licenses --plan", "licenses --config settings", "licenses --catalog path", "licenses --inventory fleet.yml",
	} {
		if _, err := parse(strings.Fields(command)); err == nil {
			t.Errorf("accepted %q", command)
		}
	}
}

func TestCLIReleaseRequiresLocalApproval(t *testing.T) {
	const sha = "0123456789012345678901234567890123456789"
	const pins = " --tag v1.2.3 --commit " + sha
	for _, command := range []string{"update cli", "plan update cli", "update cli --plan"} {
		stable, err := parse(strings.Fields(command + " --json"))
		if err != nil || stable.tag != "" || stable.commit != "" || stable.id != "" || !stable.asJSON {
			t.Fatal(stable, err)
		}
		o, err := parse(strings.Fields(command + pins + " --json"))
		if err != nil || o.tag != "v1.2.3" || o.commit != sha || o.id != "" || !o.asJSON {
			t.Fatal(o, err)
		}
	}
	for _, command := range []string{
		"update cli --host host", "update cli --fleet", "update cli --tag v1.2.3", "update cli --commit " + sha,
		"update cli --tag latest --commit " + sha, "update cli --tag v1.2.3 --commit main",
		"update cli --tag v01.2.3 --commit " + sha, "update cli --tag v1.2.3-rc.1 --commit " + sha,
		"update cli" + pins + "0", "update cli" + pins + " --tag v1.2.4",
		"update cli" + pins + " --commit " + sha, "update cli" + pins + " extra",
		"update cli --host host" + pins, "plan update cli --fleet" + pins,
		"update cli --catalog /tmp" + pins, "update cli --config /tmp/settings" + pins,
		"update" + pins, "plan update server" + pins, "maintenance install" + pins, "status" + pins,
	} {
		if _, err := parse(strings.Fields(command)); err == nil {
			t.Errorf("accepted %q", command)
		}
	}
	for _, command := range []string{"update", "plan update server", "maintenance install --plan"} {
		o, err := parse(strings.Fields(command))
		if err != nil || o.tag != "" || o.commit != "" {
			t.Fatal(o, err)
		}
	}
}
func TestEscapeControl(t *testing.T) {
	if clean("a\x1bb\rc\nd\u009b") != "abcd" {
		t.Fatal("terminal control characters")
	}
}

func TestBareCommandPrintsVersionAndHelpWithoutInspecting(t *testing.T) {
	run := func(args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() > 0 || strings.Contains(out.String(), "> ") {
			t.Fatal(code, args, out.String(), diag.String())
		}
		return out.String()
	}
	if got, want := run(), run("--version")+run("--help"); got != want {
		t.Fatal(got, want)
	}
	for _, width := range []int{20, 44, 80} {
		var b bytes.Buffer
		p := printer{width: width, out: &b, ascii: true}
		p.version()
		p.gettingStarted(false)
		if rowsUsed(b.String(), width) > 23 {
			t.Fatalf("first screen overflows at %d: %s", width, b.String())
		}
		commands := []string{"setup", "status", "doctor", "uninstall", "--help --verbose"}
		if width >= 44 {
			commands = append(commands, "update", "upgrade --plan", "resume")
		}
		for _, command := range commands {
			if !strings.Contains(b.String(), "\n  stacksmith "+command) {
				t.Fatal(command, b.String())
			}
		}
	}
}

func TestWorkstationHelpSeparatesLocalChecksFromLinuxSetup(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{width: width, out: &out, ascii: true, executable: func() string { return "./probe" }}
		p.version()
		p.gettingStarted(true)
		text := out.String()
		if rowsUsed(text, width) > 23 || strings.Contains(text, "./probe setup") {
			t.Fatalf("workstation help at %d: %s", width, text)
		}
		if width >= 44 && (!strings.Contains(text, "stacksmith upgrade --plan") || !strings.Contains(text, "./probe update --help")) {
			t.Fatal(text)
		}
		for _, example := range []string{"stacksmith status", "stacksmith doctor", "stacksmith setup", "./probe --help --verbose"} {
			if !strings.Contains(text, "\n  "+example) {
				t.Fatalf("missing %s at %d: %s", example, width, text)
			}
		}
	}
}

func TestVerboseHelpShowsEffectsAndRecognizedCommands(t *testing.T) {
	var full bytes.Buffer
	if code := execute(t.Context(), []string{"--help", "--verbose"}, &full, &bytes.Buffer{}); code != 0 {
		t.Fatal(code)
	}
	for _, args := range [][]string{{"--verbose", "-h"}, {"help", "--verbose"}, {"--verbose"}} {
		var out, header bytes.Buffer
		if len(args) == 1 {
			(printer{out: &header, width: 80}).version()
		}
		if code := execute(t.Context(), args, &out, &bytes.Buffer{}); code != 0 || out.String() != header.String()+full.String() {
			t.Fatal(args, code, out.String())
		}
	}
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		(printer{width: width, out: &out, ascii: true}).commandIndex(true)
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, fact := range []string{
			"setup Start or continue setup on this host", "adopt Record a baseline",
			"upgrade --plan Preview service restarts and downtime", "maintenance Check, pause or resume",
			"update Install the latest signed stable CLI", "sudo stacksmith apply --plan ID Start the change without another prompt",
			"sudo stacksmith work Read private reviews", "sudo stacksmith rollout status", "sudo stacksmith-recover",
			"--inventory FILE Use this inventory instead of " + defaultInventory, "--verbose Show checks and troubleshooting details",
		} {
			if !strings.Contains(text, fact) {
				t.Fatalf("%d columns: missing %q", width, fact)
			}
		}
		for name := range topics {
			command, _, _ := strings.Cut(name, " ")
			if command != "inspect" && command != "socket-filter" && command != "version" && !strings.Contains(text, " "+command+" ") {
				t.Errorf("missing command %q at %d columns", command, width)
			}
		}
	}
}
