package main

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/progress"
)

func TestOperationalFailuresPreserveSystemPaths(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true}
			for _, path := range []string{
				"/etc/stacksmith/status-url", "/etc/stacksmith/agent-secret", "/etc/stacksmith/recovery/portainer.json",
				"/etc/stacksmith/recovery/portainer.api-key", "/etc/stacksmith/recovery/portainer.password",
				"/usr/local/bin/stacksmith-recover", "/usr/local/bin/stacksmith", "/usr/bin/python3",
			} {
				out.Reset()
				p.failure(options{args: []string{"upgrade"}, verbose: verbose}, errors.New("Check the owner and permissions of "+path+"."))
				if !strings.HasSuffix(out.String(), "\n"+path+"\n") {
					t.Fatal(width, verbose, out.String())
				}
			}
		}
	}
}

func TestReviewAndProgressKeepCopyableValuesIntact(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		hash := strings.Repeat("a", 64)
		manifest := "sha256:" + strings.Repeat("b", 64)
		saved := "/private/settings for cedar."
		iron := "IRON_PROXY_CONFIG_DIR=/srv/iron-proxy"
		staging := "/var/lib/stacksmith/recovery/demo/restore-1234567890ab-example"
		name := "VENDOR_DATABASE_CREDENTIALS_PASSWORD"
		p.detail("Verified Portainer snapshot " + hash + ". Recheck before replacement.")
		p.detail("Replace image sha256:" + hash + " with platform manifest " + manifest + ".")
		p.detail("Check recovery records in /var/lib/stacksmith-maintenance.")
		p.detail("Portainer deployment stays manual. " + iron + " IRON_PROXY_UID=1000")
		p.detail("Supply privately in Portainer " + name + ", API_KEY")
		p.detail(saved)
		progress.Step(p.progress(t.Context(), false), "Staging a private plaintext archive\n"+staging)
		got := out.String()
		for _, value := range []string{hash, "sha256:" + hash, manifest, "/var/lib/stacksmith-maintenance", iron, saved, staging} {
			if !strings.Contains(got, "\n"+value+"\n") {
				t.Fatalf("%d columns lost %q in %s", width, value, got)
			}
		}
		if !strings.Contains(got, name) {
			t.Fatal("variable split across lines", got)
		}
	}
}

func TestSharedRenderingKeepsLiteralsAndWithholdsUnsafeValues(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, terminal: true, color: true}
		path := "/private/quarter one/cedar · test.yml"
		p.title("Review")
		p.field("Owner", "north · south")
		p.warn("Check the address")
		p.raw(path)
		p.raw("https://cedar.example/a/b/c/d?x=1&y=2")
		p.raw("look safe\nsudo stacksmith apply --plan fake")
		p.text("host\u202E\x1b[31m")
		p.command("stacksmith", "brief", "--inventory", "north\x1b[32m.yml")
		got := out.String()
		for _, literal := range []string{"Owner: north · south", "Warning:", "\n" + path + "\n", "\nhttps://cedar.example/a/b/c/d?x=1&y=2\n", "[unsafe value omitted]"} {
			if !strings.Contains(got, literal) {
				t.Fatalf("%d columns lost %q: %q", width, literal, got)
			}
		}
		for _, bad := range []string{"\x1b", "\u202e", "look safe", "--plan fake", "--inventory"} {
			if strings.Contains(got, bad) {
				t.Fatalf("%d columns exposed %q in %q", width, bad, got)
			}
		}
	}
}

func TestEveryHelpTopicStaysOfflineAtAllWidths(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{20, 44, 80} {
		for name := range topics {
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				p := printer{out: &out, width: width, terminal: true}
				if err := p.help(strings.Fields(name), verbose); err != nil {
					t.Fatalf("%q: %v", name, err)
				}
				got := out.String()
				if !strings.Contains(got, "stacksmith ") || strings.ContainsAny(got, "\x1b·") || strings.Contains(got, "[unsafe value omitted]") {
					t.Fatalf("%q at %d columns: %s", name, width, got)
				}
				commands := map[string]bool{}
				for line := range strings.SplitSeq(got, "\n") {
					if !strings.HasPrefix(line, "stacksmith ") && !strings.HasPrefix(line, "sudo stacksmith ") {
						continue
					}
					if commands[line] {
						t.Fatalf("%q repeated %q at %d columns: %s", name, line, width, got)
					}
					commands[line] = true
				}
				if len(commands) == 0 {
					t.Fatalf("%q has no example at %d columns: %s", name, width, got)
				}
			}
		}
	}
}

func TestNamedServicePreviewAndCorrectionsKeepSelection(t *testing.T) {
	const inventory = "operator's files/these hosts.yml"
	scope := []string{"--host", "compute", "--inventory", inventory}
	path := "./test tools/stacksmith"
	if runtime.GOOS == "windows" {
		path = "C:\\Program Files\\Private tools\\stacksmith.exe"
	}
	windows := runtime.GOOS == "windows"
	client := shellExecutable(path, windows)
	for _, tc := range []struct {
		args, want string
		fail       bool
	}{
		{"help update --plan", "plan update", false}, {"help plan update", "plan update", false},
		{"plan updat --help", "plan update --help", true}, {"updat --plan", "plan update --help", true},
		{"help updat --plan", "plan update --help", true}, {"plan maintenanc update", "plan maintenance update --help", true},
		{"plan update serve", "plan update server --help", true},
	} {
		args := append(strings.Fields(tc.args), scope...)
		for _, width := range []int{20, 44, 80} {
			o, err := parse(args)
			var out bytes.Buffer
			p := printer{out: &out, width: width, ascii: true, executable: func() string { return path }}
			if err == nil && o.args[0] == "help" {
				err = p.commandHelp(o)
			}
			if tc.fail {
				if err == nil {
					t.Fatalf("accepted a misspelled command before SSH: %s", tc.args)
				}
				p.failure(o, err)
			} else if err != nil {
				t.Fatal(err)
			}
			want := "\n" + client + " " + tc.want + " --host compute --inventory " + quoteArg(inventory, windows) + "\n"
			if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "sudo ") {
				t.Errorf("%s at %d columns: want %q in %s", tc.args, width, want, out.String())
			}
		}
	}
}

func TestSuggestionsDoNotExecuteCorrections(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"license", "licenses --help"}, {"help license", "licenses --help"},
		{"socket-filter", "sudo stacksmith init filter --plan"},
		{"docotr", "doctor --help"}, {"init sever --help", "init server --help"},
		{"maintenanc disable", "maintenance disable --help"},
		{"help uninstall servics", "uninstall services --help"},
		{"work dicard --help", "work discard --help"},
		{"secrets lits --help", "secrets list --help"},
		{"rollout statu --help", "rollout status --help"},
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(tc.args), &out, &diag)
		if code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), tc.want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", tc.args, code, out.String(), diag.String())
		}
	}
}

func TestHelpCorrectionsGiveUsableOfflineCommands(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct{ request, hint string }{
		{"help upgrade --host cedar", "stacksmith upgrade --help"},
		{"help update cli --fleet", "stacksmith update cli --help"},
		{"help apply --fleet", "stacksmith apply --help"},
		{"help rollout statu --inventory selected.yml", "stacksmith rollout status --help --inventory selected.yml"},
		{"help maintenance updat --host cedar --inventory selected.yml", "stacksmith plan maintenance update --help --host cedar --inventory selected.yml"},
		{"help plan uninstal --host cedar", "stacksmith plan uninstall --help"},
		{"help plan adpot --component agent --host cedar --inventory selected.yml", "stacksmith plan adopt --component agent --help --host cedar --inventory selected.yml"},
		{"rollout strat:oak --inventory selected.yml --help", "stacksmith rollout start:oak --help --inventory selected.yml"},
		{"rollout strat:" + strings.Repeat("a", 64) + " --help", "stacksmith rollout start --help"},
		{"status --host cedar --bad --inventory selected.yml", "stacksmith status --help --host cedar --inventory selected.yml"},
		{"status --bad --fleet --inventory selected.yml", "stacksmith status --help --fleet --inventory selected.yml"},
	} {
		var out, diag bytes.Buffer
		if code := execute(t.Context(), strings.Fields(tc.request), &out, &diag); code != 1 || out.Len() != 0 ||
			!strings.Contains(diag.String(), "\n"+tc.hint+"\n") || strings.Contains(diag.String(), "sudo stacksmith") {
			t.Fatal(tc.request, code, out.String(), diag.String())
		}
		diag.Reset()
		if code := execute(t.Context(), strings.Fields(tc.hint)[1:], &out, &diag); code != 0 || diag.Len() != 0 || out.Len() == 0 {
			t.Fatal("the suggested help failed", tc.hint, code, out.String(), diag.String())
		}
	}
	for _, scope := range []string{"--host cedar", "--fleet"} {
		var out, diag bytes.Buffer
		cmd := "maintenance update --help " + scope + " --inventory selected.yml"
		if code := execute(t.Context(), strings.Fields(cmd), &out, &diag); code != 0 || diag.Len() != 0 ||
			!strings.Contains(out.String(), "\nstacksmith plan maintenance update "+scope+" --inventory selected.yml\n") {
			t.Fatal(cmd, code, out.String(), diag.String())
		}
	}
}

func TestLongWorkstationPathAndLinuxExamples(t *testing.T) {
	const client = "C:\\Program Files\\Operations\\Workstation copies\\Stacksmith releases\\Current build\\Operator tools\\stacksmith.exe"
	for _, w := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: w, ascii: true, executable: func() string { return client }}
		p.version()
		p.gettingStarted(true)
		invocation := shellExecutable(client, runtime.GOOS == "windows")
		if !strings.Contains(out.String(), invocation+" --help --verbose\n") ||
			!strings.Contains(strings.Join(strings.Fields(out.String()), " "), setupTask) ||
			strings.Contains(out.String(), client+" setup") ||
			w >= 44 && rowsUsed(out.String(), w) > 23 {
			t.Errorf("workstation at %d columns (%d rows): %s", w, rowsUsed(out.String(), w), out.String())
		}
		if runtime.GOOS == "linux" {
			continue
		}
		for _, name := range []string{"update cli", "maintenance", "upgrade", "recover", "restore", "brief", "discover"} {
			out.Reset()
			if err := p.help(strings.Fields(name), true); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			switch name {
			case "brief", "discover":
				if !strings.Contains(got, invocation+" "+name) || !strings.Contains(got, "--host compute --inventory fleet.yml") {
					t.Fatal(got)
				}
			default:
				if strings.Contains(got, client) || !strings.Contains(strings.Join(strings.Fields(got), " "), "on the Linux host") ||
					(name == "update cli" || name == "recover" || name == "restore") && !strings.Contains(got, "\nsudo stacksmith-recover\n") {
					t.Fatal(name, got)
				}
			}
		}
	}
}

func TestFirstUpdateHelpFollowsTheInstalledVersion(t *testing.T) {
	for _, w := range []int{20, 44, 80} {
		for _, topic := range []string{"update", "update cli", "plan update cli"} {
			var out bytes.Buffer
			if err := (printer{out: &out, width: w, ascii: true}).help(strings.Fields(topic), true); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{
				"v0.5.0 or v0.6.0", "docs/release.md#prepare-the-first-update",
				"saves a private review on the host", "even if the recovery tool is missing or outdated",
				"current tool installed", "sudo stacksmith-recover export",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("%s at %d columns lacks %q: %s", topic, w, want, got)
				}
			}
		}
	}
}
