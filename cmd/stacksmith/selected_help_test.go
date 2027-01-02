package main

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestSelectedHelpKeepsTheTaskAndInventory(t *testing.T) {
	const file = "team's inventories/my hosts.yml"
	const client = "./workstation tools/stacksmith"
	windows := runtime.GOOS == "windows"
	for _, tc := range []struct{ request, example string }{
		{"--host cedar --help", "status --host cedar"},
		{"--plan --host cedar --help", "plan adopt --component maintenance --host cedar"},
		{"help --fleet --plan", "plan adopt --component maintenance --fleet"},
		{"help inspect --host cedar", "status --host cedar"},
		{"inspect --fleet --help", "status --fleet"},
		{"help export --coverage --host cedar", "export --coverage --host cedar"},
		{"help verify --host cedar", "verify --host cedar"},
		{"verify paperless --host cedar --help", "verify paperless --host cedar"},
		{"help verify paperless --catalog /apps --fleet", "verify paperless --catalog /apps --fleet"},
		{"help secrets list paperless --host cedar", "secrets list paperless --host cedar"},
		{"prepare paperless --plan --catalog /apps --host cedar --help", "plan prepare paperless --catalog /apps --host cedar"},
		{"help plan adopt --host cedar", "plan adopt --host cedar"},
		{"help plan adopt --component applications --host cedar", "plan adopt --component applications --host cedar"},
		{"adopt --component traefik --plan --fleet --help", "plan adopt --component traefik --fleet"},
		{"help plan restore paperless@SNAPSHOT --host cedar", "plan restore paperless@SNAPSHOT --host cedar"},
	} {
		o, err := parse(append(strings.Fields(tc.request), "--inventory", file))
		if err != nil {
			t.Fatal(tc.request, err)
		}
		for _, width := range []int{20, 44, 80} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true, executable: func() string { return client }}
			if err := p.commandHelp(o); err != nil {
				t.Fatal(tc.request, err)
			}
			want := "\n" + shellExecutable(client, windows) + " " + tc.example + " --inventory " + quoteArg(file, windows) + "\n"
			got := out.String()
			if !strings.Contains(got, want) || strings.Contains(got, "sudo ") || strings.Contains(got, "--inventory fleet.yml") {
				t.Errorf("%s at %d columns: want %q in %s", tc.request, width, want, got)
			}
			if o.coverage && !strings.Contains(strings.Join(strings.Fields(got), " "), "Never redirect into the file you are reading.") {
				t.Error(got)
			}
		}
	}
}

func TestSelectedHelpDoesNotOfferRejectedRemotePaths(t *testing.T) {
	for _, bad := range [][]string{
		{"verify", "demo", "--catalog", "C:\\Reviewed Apps"},
		{"init", "server", "--config", "relative.yml"},
		{"plan", "join", "admin.example", "--config", "/etc/../agent.yml"},
	} {
		var out, diag bytes.Buffer
		args := append(bad, "--host", "cedar", "--help")
		if code := execute(t.Context(), args, &out, &diag); code != 1 || out.Len() != 0 ||
			!strings.Contains(diag.String(), "absolute Linux path") || strings.Contains(diag.String(), bad[len(bad)-1]) {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}

func TestInventoryHelpDoesNotChooseAnotherFileOrHost(t *testing.T) {
	const file = "my hosts.yml"
	for _, command := range []string{"--help", "help status", "help doctor", "help brief", "help export", "inventory check --help", "help update --plan", "help apply", "help secrets list notes"} {
		var out, diag bytes.Buffer
		args := append(strings.Fields(command), "--inventory", file)
		fleet := command != "inventory check --help" && command != "help apply" && command != "help secrets list notes"
		if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 ||
			!strings.Contains(out.String(), "\nstacksmith inventory check --inventory 'my hosts.yml'\n") ||
			strings.Contains(out.String(), "--inventory fleet.yml") || strings.Contains(out.String(), "--fleet") != fleet ||
			strings.Contains(out.String(), "--fleet --inventory") {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}

func TestHealthHelpConnectsCountsAndPrivateDetails(t *testing.T) {
	for cmd, advice := range map[string]string{
		"doctor": "For counts without resource names, use brief.",
		"brief":  "Use doctor privately for names.",
	} {
		for _, scope := range []string{"", "--host cedar", "--fleet"} {
			var out, diag bytes.Buffer
			args := append([]string{cmd, "--help"}, strings.Fields(scope)...)
			if code := execute(t.Context(), args, &out, &diag); code != 0 || diag.Len() != 0 ||
				!strings.Contains(strings.Join(strings.Fields(out.String()), " "), advice) {
				t.Fatal(args, code, out.String(), diag.String())
			}
		}
	}
}

func TestRetiredHelpNeverInfersADestination(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	for _, args := range [][]string{
		{"inspect"}, {"inspect", "private@node"}, {"doctor", "private@node"},
		{"inspect", "private@node", "--host", "cedar"}, {"doctor", "private@node", "--fleet"},
		{"inspect", "--host", "private@node"}, {"inspect", "--host", "cedar", "--fleet"},
		{"inspect", "--fleet", "--inventory", "private\nfile"},
	} {
		for _, asJSON := range []bool{false, true} {
			request := append([]string{"help"}, args...)
			if asJSON {
				request = append(request, "--json")
			}
			var out, diag bytes.Buffer
			if code := execute(t.Context(), request, &out, &diag); code != 0 || diag.Len() != 0 {
				t.Fatal(request, code, out.String(), diag.String())
			}
			got := out.String()
			if asJSON && (json.Unmarshal(out.Bytes(), &got) != nil || bytes.Count(out.Bytes(), []byte{'\n'}) != 1) {
				t.Fatal(request, out.String())
			}
			if !strings.Contains(got, "Remote inspection has retired") || !strings.Contains(got, "\nstacksmith status\n") ||
				!strings.Contains(got, "\nstacksmith inventory --help\n") || strings.Contains(got, "private@") ||
				strings.Contains(got, "--inventory") || strings.Contains(got, "--host") || strings.Contains(got, "--fleet") ||
				args[0] == "doctor" && !strings.Contains(got, "\nstacksmith doctor\n") {
				t.Fatal(request, got)
			}
		}
	}
}
