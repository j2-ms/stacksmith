package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
)

func helpText(t *testing.T, width int, args ...string) string {
	t.Helper()
	o, err := parse(append(args, "-h"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (printer{out: &out, width: width, ascii: true}).commandHelp(o); err != nil {
		t.Fatal(args, err)
	}
	return out.String()
}

func TestStableUpdateHelpShowsConsequencesBeforeTheExample(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, line := range []string{"update", "update cli", "plan update cli"} {
			got := helpText(t, width, strings.Fields(line)...)
			plain := strings.Join(strings.Fields(got), " ")
			at := -1
			for _, fact := range []string{"sudo stacksmith-recover", "stacksmith -v", "v0.4.0 or earlier", "service maintenance", "v0.5.0 or v0.6.0", "prepare recovery", "v0.7.0 or later"} {
				i := strings.Index(plain, fact)
				if i <= at {
					t.Fatalf("%q at %d columns: missing or misplaced %q in %s", line, width, fact, got)
				}
				at = i
			}
			if !strings.Contains(got, "\nstacksmith -v\n") || !strings.Contains(got, "\nsudo stacksmith-recover\n") ||
				!strings.Contains(got, "\nstacksmith resume\n") || !strings.Contains(plain, "keep running") {
				t.Fatal(line, got)
			}
			if strings.HasPrefix(line, "plan ") {
				if !strings.Contains(got, "\nsudo stacksmith plan update cli\n") || strings.Contains(got, "\nstacksmith update\n") {
					t.Fatal(got)
				}
				continue
			}
			preview := strings.Index(plain, "stacksmith update cli --plan")
			notice := strings.Index(plain, "without another prompt")
			if notice <= at || preview <= notice || line == "update" && strings.Index(got, "\nstacksmith update\n") <= strings.Index(got, "\nstacksmith update cli --plan\n") {
				t.Fatal(line, got)
			}
		}
		for _, task := range []string{"work", "resume"} {
			got := helpText(t, width, task)
			check := strings.Index(got, "\nsudo stacksmith-recover\n")
			if check < 0 || check >= strings.Index(got, "stacksmith "+task+"\n") || strings.Contains(got, "stacksmith-recover restore") {
				t.Fatal(task, got)
			}
		}
		got := helpText(t, width, "upgrade")
		if !strings.Contains(got, "\nstacksmith upgrade --plan\n") || strings.Contains(got, "\nstacksmith upgrade\n") ||
			!strings.Contains(strings.Join(strings.Fields(got), " "), "less than 24 hours old") {
			t.Fatal(got)
		}
	}
}

func TestMaintenanceShowsDatedHistoryWithoutRepeatingStatus(t *testing.T) {
	const journal = "\njournalctl -u stacksmith-maintenance.service --utc\n"
	for _, task := range []string{"maintenance", "status"} {
		for _, width := range []int{44, 80} {
			short := helpText(t, width, task)
			full := helpText(t, width, task, "--verbose")
			if strings.Contains(short, journal) != (task == "maintenance") || strings.Count(full, journal) != 1 ||
				!strings.Contains(strings.Join(strings.Fields(full), " "), "Dated runs on the Linux host") {
				t.Fatal(task, short, full)
			}
		}
	}
}

func TestLocalHelpKeepsExplicitChoices(t *testing.T) {
	for _, flags := range []string{"--candidate v2.0.0 --tag v1.2.3", "--tag v1.2.3 --candidate v2.0.0"} {
		for _, line := range []string{"help update cli " + flags, "update cli " + flags + " --help"} {
			var out, diag bytes.Buffer
			if code := execute(t.Context(), strings.Fields(line), &out, &diag); code != 1 || out.Len() != 0 || diag.Len() == 0 {
				t.Fatal(line, code, out.String(), diag.String())
			}
		}
	}
	const file = "/srv/operator's files/settings.yml"
	const catalogue = "/srv/team's apps"
	const sha = "ac03a8b40560ef6838467b5db25240201deadbee"
	for _, tc := range []struct {
		args  []string
		want  string
		avoid string
	}{
		{[]string{"init", "combined", "--config", file}, "stacksmith init combined --config " + quoteArg(file, false) + " --plan", "--setup"},
		{[]string{"init", "server", "--check"}, "stacksmith init server --check", "--setup"},
		{[]string{"init", "server", "--setup"}, "stacksmith init server --setup", "--check"},
		{[]string{"join", "admin.orchard.test", "--config", file}, "stacksmith join admin.orchard.test --config " + quoteArg(file, false) + " --plan", "join SERVER"},
		{[]string{"adopt", "--component", "applications", "--plan"}, "sudo stacksmith plan adopt --component applications", "--component maintenance"},
		{[]string{"maintenance", "update-server"}, "stacksmith maintenance update-server --plan", "stacksmith update server --plan"},
		{[]string{"prepare", "ledger", "--catalog", catalogue, "--catalog", "/apps", "--plan"}, "sudo stacksmith plan prepare ledger --catalog " + quoteArg(catalogue, false) + " --catalog /apps", "paperless"},
		{[]string{"verify", "ledger", "--catalog", catalogue, "--verbose"}, "sudo stacksmith verify ledger --catalog " + quoteArg(catalogue, false), "paperless"},
		{[]string{"secrets", "list", "ledger", "--catalog", catalogue}, "stacksmith secrets list ledger --catalog " + quoteArg(catalogue, runtime.GOOS == "windows"), "paperless"},
		{[]string{"catalog", "search", "journal", "--catalog", catalogue}, "stacksmith catalog search journal --catalog " + quoteArg(catalogue, runtime.GOOS == "windows"), "paper"},
		{[]string{"backup", "ledger"}, "stacksmith backup ledger --plan", "portainer --plan"},
		{[]string{"restore", "ledger@" + strings.Repeat("a", 64)}, "stacksmith restore ledger@SNAPSHOT --plan", strings.Repeat("a", 64)},
		{[]string{"rollout", "start:cedar", "--inventory", file}, "sudo stacksmith rollout start:cedar --inventory " + quoteArg(file, false), "spark"},
		{[]string{"update", "cli", "--candidate", "v1.2.3"}, "stacksmith update cli --candidate v1.2.3 --plan", "\nstacksmith update\n"},
		{[]string{"update", "cli", "--tag", "v1.2.3", "--commit", sha, "--plan"}, "sudo stacksmith plan update cli --tag v1.2.3 --commit " + sha, "\nstacksmith update\n"},
	} {
		for _, width := range []int{20, 44, 80} {
			got := helpText(t, width, tc.args...)
			if !strings.Contains(got, "\n"+tc.want+"\n") || strings.Contains(got, tc.avoid) {
				t.Fatalf("%q at %d columns: want %q, avoid %q in %s", tc.args, width, tc.want, tc.avoid, got)
			}
		}
	}
}

func TestVerifyHelpDistinguishesExistingFilesFromHostHealth(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, flags := range [][]string{nil, {"--verbose"}} {
			got := helpText(t, width, append([]string{"verify"}, flags...)...)
			for _, want := range []string{"\nstacksmith verify\n", "\nsudo stacksmith verify APP\n"} {
				if strings.Count(got, want) != 1 {
					t.Fatalf("%d columns: missing or repeated %q in %s", width, want, got)
				}
			}
			plain := strings.Join(strings.Fields(got), " ")
			if !strings.Contains(plain, "host health") || !strings.Contains(plain, "existing files") {
				t.Fatal(got)
			}
			if len(flags) != 0 {
				local := strings.Index(plain, "sudo stacksmith verify paperless")
				if local < 0 || local >= strings.Index(plain, "From this computer over SSH") {
					t.Fatal(got)
				}
			}
			for _, args := range [][]string{{"verify", "ledger"}, {"verify", "--catalog", "/apps"}} {
				got = helpText(t, width, append(args, flags...)...)
				if !strings.Contains(got, "\nsudo stacksmith verify ") || strings.Contains(got, "paperless") ||
					strings.Contains(got, "\nstacksmith verify\n") || strings.Contains(got, "host health") {
					t.Fatal(args, got)
				}
			}
		}
	}
}

func TestWorkHelpSeparatesInspectionFromChanges(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, tc := range []struct{ task, need, avoid string }{
			{"resume", "view NUMBER", "work discard"},
			{"resume --verbose", "Local checks start when you choose a task", "work discard"},
			{"work", "sudo stacksmith work ID", "work discard"},
			{"work ID", "sudo stacksmith work ID", "work discard"},
			{"work --verbose", "Never replay an uncertain change", "apply --plan"},
			{"work discard", "discards the unused review immediately", "apply --plan"},
			{"work removal", "saves no plan and removes nothing", "uninstall cli"},
		} {
			got := helpText(t, width, strings.Fields(tc.task)...)
			plain := strings.Join(strings.Fields(got), " ")
			if strings.Count(plain, tc.need) != 1 || strings.Contains(plain, tc.avoid) {
				t.Fatalf("%q at %d columns: need %q once, avoid %q in %s", tc.task, width, tc.need, tc.avoid, got)
			}
		}
	}
}

func TestHelpNeverCopiesAnApproval(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, line := range []string{
		"apply --plan " + id, "apply --plan " + id + " --host cedar",
		"apply --plan " + id + " --erase private-host", "rollout approve:" + id,
		"rollout discard:" + id, "work discard " + id, "work " + id, "uninstall cli --reconciled " + id,
	} {
		for _, args := range [][]string{strings.Fields(line + " -h"), strings.Fields("help " + line)} {
			var out, diag bytes.Buffer
			code := execute(t.Context(), args, &out, &diag)
			got := out.String()
			if code != 0 || diag.Len() != 0 || strings.Contains(got, id) || strings.Contains(got, "private-host") || !strings.Contains(got, "ID") {
				t.Fatalf("%s: exit %d, stdout %s, stderr %s", line, code, got, diag.String())
			}
			if strings.Contains(line, "--erase") {
				warning, example := strings.Index(got, "Permanent data loss"), strings.Index(got, "\nsudo stacksmith apply --plan ID --erase HOST\n")
				if warning < 0 || example <= warning || strings.Contains(got, "--host") {
					t.Fatal(got)
				}
			}
		}
	}
}

func TestInvalidHelpSelectionFailsPrivately(t *testing.T) {
	for _, args := range [][]string{
		{"help", "rollout start"},
		{"rollout start", "--help"},
		{"help", "rollout start", "action:sensitive-marker"},
		{"help", "rollout", "start:sensitive-marker:ID"},
		{"help", "verify", ""},
		{"help", "status", "sensitive-marker@node", "--fleet"},
		{"help", "status", "--host", "sensitive-marker@node"},
		{"help", "status", "--host", "sensitive-marker", "--fleet"},
		{"help", "inventory", "--inventory", "https://sensitive-marker/path"},
		{"help", "catalog", "search", "sensitive-marker\nterm"},
		{"help", "prepare", "sensitive-marker\nname"},
		{"help", "upgrade", "--config", "sensitive-marker.yml"},
		{"help", "init", "server", "--config", "/srv/sensitive-marker\nfile"},
		{"help", "join", "sensitive-marker@node"},
		{"help", "apply", "--erase", "sensitive-marker\nhost"},
		{"help", "uninstall", "services", "--purge"},
		{"help", "init", "server", "--setup", "--host", "cedar"},
		{"help", "update", "cli", "--candidate", "sensitive-marker-token"},
		{"help", "update", "cli", "--tag", "sensitive-marker-release"},
	} {
		for _, machine := range []bool{false, true} {
			var out, diag bytes.Buffer
			cmd := args
			if machine {
				cmd = append(cmd, "--json")
			}
			code := execute(t.Context(), cmd, &out, &diag)
			if code != 1 || machine && (diag.Len() != 0 || !json.Valid(out.Bytes()) || bytes.Count(out.Bytes(), []byte{'\n'}) != 1) ||
				!machine && (out.Len() != 0 || diag.Len() == 0) || strings.Contains(out.String()+diag.String(), "sensitive-marker") {
				t.Fatalf("%q: exit %d, stdout %s, stderr %s", args, code, out.String(), diag.String())
			}
		}
	}
}

func TestCommandHelpAliasesAndMachineOutput(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for name := range topics {
		for _, flags := range []string{"", " --verbose"} {
			read := func(line string) string {
				t.Helper()
				var out, diag bytes.Buffer
				if code := execute(t.Context(), strings.Fields(line+flags+" --ascii"), &out, &diag); code != 0 || diag.Len() != 0 || out.Len() == 0 {
					t.Fatalf("%s: exit %d, stdout %q, stderr %q", line, code, out.String(), diag.String())
				}
				return out.String()
			}
			want := read(name + " --help")
			if read(name+" -h") != want || read("help "+name) != want || read("-h "+name) != want {
				t.Errorf("help aliases disagree for %q", name+flags)
			}
			var got string
			doc := read(name + " --help --json")
			if json.Unmarshal([]byte(doc), &got) != nil || strings.Count(doc, "\n") != 1 || got != want {
				t.Errorf("%s: want the same offline help in one JSON string, got %s", name, doc)
			}
		}
	}
}

func TestCorrectionKeepsSafeChoicesAndOnlySuggestsHelp(t *testing.T) {
	for _, tc := range []struct{ line, suggestion string }{
		{"help --invalid", "stacksmith --help --verbose"},
		{"-h --invalid", "stacksmith --help --verbose"},
		{"--invalid --help", "stacksmith --help --verbose"},
		{"updat --host cedar --bad --inventory hosts.yml", "stacksmith plan update --help --host cedar --inventory hosts.yml"},
		{"plan adpot --host cedar --bad --inventory hosts.yml", "stacksmith plan adopt --help --host cedar --inventory hosts.yml"},
		{"upgarde --help", "stacksmith upgrade --help"},
		{"help updat --plan", "stacksmith update --help --plan"},
		{"update clii --candidate v2.1.0", "stacksmith update cli --help --candidate v2.1.0"},
		{"help update clii --tag v2.1.0 --commit " + strings.Repeat("b", 40), "stacksmith update cli --help --tag v2.1.0 --commit " + strings.Repeat("b", 40)},
		{"help init sever --setup", "stacksmith init server --help --setup"},
		{"help init sever --check", "stacksmith init server --help --check"},
		{"help jon admin.orchard.test", "stacksmith join admin.orchard.test --help"},
		{"help plan prepare ledger --catalog /apps --host cedar --inventory hosts.yml --bad", "stacksmith plan prepare ledger --help --catalog /apps --host cedar --inventory hosts.yml"},
		{"verify ledger --catalog /apps --bad", "stacksmith verify ledger --help --catalog /apps"},
		{"secrets lits ledger --catalog /apps", "stacksmith secrets list ledger --help --catalog /apps"},
		{"help adopt --component applications --plan --bad", "stacksmith plan adopt --component applications --help"},
		{"help restore ledger@" + strings.Repeat("a", 64) + " --bad", "stacksmith restore ledger@SNAPSHOT --help"},
		{"help rollout start:cedar --host wrong --inventory hosts.yml", "stacksmith rollout start:cedar --help --inventory hosts.yml"},
		{"help init sever --config /etc/review.yml", "stacksmith init server --help --config /etc/review.yml"},
		{"help catalgo list --catalog /apps --host cedar --inventory private.yml", "stacksmith catalog list --help --catalog /apps --host cedar --inventory private.yml"},
		{"help exprot --coverage --host cedar", "stacksmith export --help --coverage --host cedar --inventory fleet.yml"},
		{"help statuz --inventory selected.yml", "stacksmith status --help --inventory selected.yml"},
		{"help uninstall alll --purge", "stacksmith uninstall all --help --purge"},
		{"help rollout aprove:" + strings.Repeat("a", 64), "stacksmith rollout approve --help"},
	} {
		var out, diag bytes.Buffer
		if code := execute(t.Context(), strings.Fields(tc.line), &out, &diag); code != 1 || out.Len() != 0 ||
			!strings.Contains(diag.String(), "\n"+tc.suggestion+"\n") || strings.Contains(diag.String(), strings.Repeat("a", 64)) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.line, code, out.String(), diag.String())
			continue
		}
		diag.Reset()
		if code := execute(t.Context(), strings.Fields(tc.suggestion)[1:], &out, &diag); code != 0 || diag.Len() != 0 || out.Len() == 0 {
			t.Errorf("invalid correction: %s, exit %d, stdout %q, stderr %q", tc.suggestion, code, out.String(), diag.String())
		}
	}
}

func TestEarlyOptionErrorKeepsTheWholeSelection(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	const host = " --host cedar --inventory selected.yml"
	const pin = " --tag v2.1.0 --commit 0123456789abcdef0123456789abcdef01234567"
	id := strings.Repeat("a", 64)
	for _, tc := range []struct{ request, hint, example string }{
		{"adopt --bad --component agent --plan" + host,
			"plan adopt --component agent --help" + host, "plan adopt --component agent" + host},
		{"help adopt --bad --component maintenance --plan",
			"plan adopt --component maintenance --help", "plan adopt --component maintenance"},
		{"prepare notes --catalog /one --bad --catalog /two" + host,
			"plan prepare notes --help --catalog /one --catalog /two" + host, "plan prepare notes --catalog /one --catalog /two" + host},
		{"verify notes --bad --catalog /apps",
			"verify notes --help --catalog /apps", "verify notes --catalog /apps"},
		{"init combined --bad --config /etc/selected.yml --plan",
			"plan init combined --help --config /etc/selected.yml", "plan init combined --config /etc/selected.yml"},
		{"update cli --bad --candidate v2.1.0 --plan",
			"plan update cli --help --candidate v2.1.0", "plan update cli --candidate v2.1.0"},
		{"update cli --bad" + pin,
			"update cli --help" + pin, "update cli" + pin + " --plan"},
		{"uninstall all --bad --purge",
			"uninstall all --help --purge", "uninstall all --purge --plan"},
		{"init server --bad --check",
			"init server --help --check", "init server --check"},
		{"init combined --bad --setup",
			"init combined --help --setup", "init combined --setup"},
		{"export --bad --coverage" + host,
			"export --help --coverage" + host, "export --coverage" + host},
		{"apply --bad --plan " + id + " --erase private-marker",
			"apply --help", "apply --plan ID"},
		{"uninstall cli --bad --reconciled " + id,
			"uninstall cli --help", "uninstall cli --plan"},
		{"recover notes@" + id + " --bad --plan",
			"plan recover notes@SNAPSHOT --help", "plan recover notes@SNAPSHOT"},
	} {
		for _, mode := range []string{"", " --verbose"} {
			var out, diag bytes.Buffer
			cmd := strings.Fields(tc.request + mode)
			if code := execute(t.Context(), cmd, &out, &diag); code != 1 || out.Len() != 0 ||
				!strings.Contains(diag.String(), "\nstacksmith "+tc.hint+"\n") ||
				strings.Contains(diag.String(), id) || strings.Contains(diag.String(), "private-marker") {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", cmd, code, out.String(), diag.String())
				continue
			}
			diag.Reset()
			if code := execute(t.Context(), strings.Fields(tc.hint+mode), &out, &diag); code != 0 || diag.Len() != 0 ||
				!strings.Contains(out.String(), "stacksmith "+tc.example+"\n") {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", tc.hint, code, out.String(), diag.String())
			}
		}
	}
}

func TestEarlyOptionErrorNeverSuggestsAPartialSelection(t *testing.T) {
	for _, request := range []string{
		"adopt --bad --component private-marker --host cedar",
		"adopt --component private-marker --bad --host cedar",
		"adopt --component agent --bad --component maintenance",
		"adopt --bad --component",
		"prepare notes --catalog /one --bad --catalog ../private-marker --host cedar",
		"verify --bad private-marker --catalog /apps",
		"init combined --config /one --bad --config /two",
		"init server --check --bad --setup",
		"update cli --bad --candidate private-marker",
		"update cli --tag v1.2.3 --bad --commit private-marker",
		"update cli --bad --tag v1.2.3",
		"update cli --candidate v1.2.3 --bad --tag v2.0.0",
		"adopt --bad --host",
		"adopt --bad --host private-marker@node",
		"adopt --bad --host cedar --host oak",
		"adopt --bad --host cedar --fleet",
	} {
		for _, mode := range []string{"", " --verbose", " --json", " --json --verbose"} {
			var out, diag bytes.Buffer
			cmd := strings.Fields(request + mode)
			code := execute(t.Context(), cmd, &out, &diag)
			if strings.Contains(mode, "--json") {
				if code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) ||
					!strings.Contains(out.String(), "unknown option; see --help") || strings.Contains(out.String(), "private-marker") {
					t.Errorf("%q: exit %d, stdout %q, stderr %q", cmd, code, out.String(), diag.String())
				}
			} else if code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), "Unknown option") ||
				strings.Contains(diag.String(), "stacksmith ") || strings.Contains(diag.String(), "private-marker") {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", cmd, code, out.String(), diag.String())
			}
		}
	}
}

func TestUsageErrorsKeepOneRelevantNextStep(t *testing.T) {
	for _, tc := range []struct{ line, want, avoid string }{
		{"status --bad", "stacksmith status --help", "see --help"},
		{"plan apply --help", "stacksmith plan --help", "See stacksmith"},
		{"help update server --tag v1.0.0 --inventory selected.yml", "stacksmith inventory check --inventory selected.yml", "stacksmith update server"},
		{"update server --tag v1.0.0 --inventory fleet.yml", "stacksmith inventory check --inventory fleet.yml", "stacksmith update server"},
		{"help update server --tag v1.0.0 --host cedar --inventory hosts.yml", "stacksmith plan update server --host cedar --inventory hosts.yml", "stacksmith update server"},
		{"status --host first --host second", "Use --host only once.", "first"},
		{"status --verbose --verbose", "Use --verbose only once.", "--catalog"},
		{"update cli --candidate v1.2.3 --candidate v2.0.0", "Use --candidate only once.", "v1.2.3"},
		{"help update clii --candidate v2.0.0 --tag v1.2.3", "stacksmith update cli --help", "v1.2.3"},
		{"status --tag v1.2.3", "Only update cli accepts", "stacksmith update cli"},
		{"update services", "stacksmith upgrade --plan", "--tag"},
		{"update unknown", "update server for Portainer Server", "stacksmith upgrade --plan"},
		{"help plan update services --host cedar", "update server for Portainer Server", "stacksmith upgrade --plan"},
	} {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(tc.line), &out, &diag)
		if code != 1 || out.Len() != 0 || strings.Count(diag.String(), tc.want) != 1 ||
			strings.Contains(diag.String(), tc.avoid) || strings.Count(diag.String(), "--help") > 1 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.line, code, out.String(), diag.String())
		}
	}
	var out, diag bytes.Buffer
	code := execute(t.Context(), []string{"status", "--bad", "--json"}, &out, &diag)
	if code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "unknown option; see --help") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestUsageHintsWithholdPrivatePathsAndOperationalErrors(t *testing.T) {
	var out bytes.Buffer
	p := printer{out: &out, width: 20, ascii: true, executable: func() string { return "/private/client" }}
	o, err := parse(strings.Fields("brief --host cedar --inventory private.yml --bad"))
	if err == nil {
		t.Fatal("accepted unknown flag")
	}
	p.failure(o, err)
	if strings.Contains(out.String(), "private") || !strings.Contains(out.String(), "\nbrief --help\n") {
		t.Fatal(out.String())
	}
	for _, tc := range []struct{ task, message string }{
		{"rollout status", "expected a private root-owned /etc/stacksmith/rollout.json"},
		{"backup ledger", "use a dedicated local restic repository or mounted backup volume"},
		{"init server", "unexpected management socket mount"},
	} {
		out.Reset()
		p.failure(options{args: strings.Fields(tc.task)}, errors.New(tc.message))
		if out.Len() == 0 || strings.Contains(out.String(), "--help") {
			t.Error(tc.task, out.String())
		}
	}
}

func TestErasureReturnsToTheSeparateReceipt(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, args := range []string{"uninstall all --purge", "uninstall all --purge --plan", "apply --erase cedar"} {
			for _, mode := range []string{"", " --verbose"} {
				got := helpText(t, width, strings.Fields(args+mode)...)
				plain := strings.Join(strings.Fields(got), " ")
				for _, want := range []string{"review.json", "receipt.json", "/root/stacksmith-removal-*", "missing receipt", removalCheckGuide} {
					if !strings.Contains(plain, want) {
						t.Fatalf("%s missing %q in %s", args, want, got)
					}
				}
				if strings.Contains(plain, "host and journal") || strings.Contains(plain, "started.json") != (mode != "") {
					t.Fatal(got)
				}
			}
		}
	}
}

// Exercise every selector against every topic offline. Both accepted and
// rejected combinations are user paths. A rejection must never produce a
// partial command on stdout or echo a private approval token.
func TestHelpSelectionMatrix(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const sha = "0123456789abcdef0123456789abcdef01234567"
	id := strings.Repeat("de", 32)
	selectors := []string{
		"--ascii", "--verbose", "--plan", "--check", "--setup", "--coverage", "--purge",
		"--inventory choices.yml", "--host cedar", "--fleet", "--host cedar --inventory choices.yml",
		"--catalog /reviewed", "--config /etc/private.yml", "--component agent",
		"--tag v1.2.3 --commit " + sha, "--tag v1.2.3", "--commit " + sha, "--candidate v1.2.3",
		"--reconciled " + id, "--erase cedar", "--host cedar --fleet", "--invalid",
	}
	type response struct {
		code     int
		out, err string
	}
	read := func(line string) response {
		var out, diag bytes.Buffer
		code := execute(t.Context(), strings.Fields(line), &out, &diag)
		return response{code, out.String(), diag.String()}
	}
	accepted, rejected := 0, 0
	for _, selection := range selectors {
		for name := range topics {
			task := name + " " + selection
			suffix := read(task + " --help")
			prefix := read("help " + task)
			machine := read(task + " -h --json")
			if prefix.code != suffix.code || suffix.code != machine.code || prefix.out != suffix.out ||
				strings.Contains(suffix.out+suffix.err+prefix.err+machine.out, id) ||
				machine.err != "" || !json.Valid([]byte(machine.out)) || strings.Count(machine.out, "\n") != 1 {
				t.Fatalf("inconsistent help for %s: prefix %+v, suffix %+v, JSON %+v", task, prefix, suffix, machine)
			}
			switch suffix.code {
			case 0:
				var doc string
				if suffix.out == "" || suffix.err != "" || prefix.err != "" ||
					json.Unmarshal([]byte(machine.out), &doc) != nil || doc != suffix.out {
					t.Fatalf("unexpected help for %s: %+v, JSON %+v", task, suffix, machine)
				}
				accepted++
			case 1:
				if suffix.out != "" || prefix.err == "" || suffix.err == "" || !strings.Contains(machine.out, `"error"`) {
					t.Fatalf("missing explanation for %s: %+v, JSON %+v", task, suffix, machine)
				}
				rejected++
			default:
				t.Fatalf("help unexpectedly attempted an inspection for %s", task)
			}
		}
	}
	t.Logf("%d topics, %d selections: %d answers, %d rejections", len(topics), len(selectors), accepted, rejected)
}

func TestCombinedExplainsWhoGetsDockerAccess(t *testing.T) {
	for _, cmd := range []string{"init combined", "init combined --setup", "init combined --plan", "plan init combined --host cedar"} {
		got := strings.Join(strings.Fields(helpText(t, 44, strings.Fields(cmd)...)), " ")
		if !strings.Contains(got, "Only the local Agent") || !strings.Contains(got, "No forwarding") ||
			strings.Contains(got, "Server and Agent get Docker access") {
			t.Fatal(cmd, got)
		}
	}
}

func TestOfflineHelpKeepsWorkstationTasksOnThisComputer(t *testing.T) {
	for _, cmd := range []string{"inventory", "inventory check", "licenses", "version"} {
		for _, scope := range []string{"--host cedar", "--fleet"} {
			request := strings.Fields(cmd + " " + scope + " --inventory selected.yml --help")
			var out, diag bytes.Buffer
			code := execute(t.Context(), request, &out, &diag)
			want := "stacksmith " + cmd + " --help"
			if strings.HasPrefix(cmd, "inventory") {
				want += " --inventory selected.yml"
			}
			got := diag.String()
			if code != 1 || out.Len() != 0 || !strings.Contains(got, "offline on this computer") ||
				!strings.Contains(got, "\n"+want+"\n") || strings.Contains(got, "Linux") || strings.Contains(got, "cedar") {
				t.Fatalf("%q: exit %d, stdout %q, stderr %q", request, code, out.String(), got)
			}
		}
	}
}

func TestHelpKeepsFilePathsCopyable(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, flags := range []string{"", " --verbose"} {
			for cmd, path := range map[string]string{
				"backup":        "/etc/stacksmith/recovery",
				"uninstall cli": "/usr/local/bin/stacksmith",
			} {
				got := helpText(t, width, strings.Fields(cmd+flags)...)
				if strings.Count(got, "\n"+path+"\n") != 1 {
					t.Fatalf("%q at %d columns: %s", cmd+flags, width, got)
				}
			}
		}
		for _, cmd := range []string{"catalog", "catalog list", "catalog search", "secrets list"} {
			got := helpText(t, width, strings.Fields(cmd+" --verbose")...)
			for _, path := range []string{"APP/stacksmith.yml", "APP/docker-compose.yml", "APP/.env.example"} {
				if strings.Count(got, "\n"+path+"\n") != 1 {
					t.Fatalf("%q at %d columns: %s", cmd, width, got)
				}
			}
		}
	}
}

func TestHelpDistinguishesAlternativeAndSelectedOptions(t *testing.T) {
	for _, width := range []int{20, 44, 80} {
		for _, role := range []string{"server", "combined"} {
			got := helpText(t, width, "init", role)
			if !strings.Contains(strings.Join(strings.Fields(got), " "), "replace --setup with --config PATH") {
				t.Fatal(got)
			}
		}
		for _, scope := range []string{"", " --host cedar", " --fleet"} {
			got := helpText(t, width, strings.Fields("export --coverage"+scope)...)
			plain := strings.Join(strings.Fields(got), " ")
			if !strings.Contains(got, "\nstacksmith export --coverage"+scope) ||
				strings.Contains(plain, "Add --coverage") || !strings.Contains(plain, "null inventory") {
				t.Fatal(got)
			}
		}
	}
}
