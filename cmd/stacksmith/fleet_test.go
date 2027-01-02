package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/fleet"
)

// The test binary doubles as a synthetic SSH client. No shell, SSH client,
// network, login or production-only test switch is needed on either OS.
func TestMain(m *testing.M) {
	if os.Getenv("STACKSMITH_TEST_SSH") == "1" && strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "ssh" {
		last := len(os.Args) - 1
		if last < 2 || !strings.HasPrefix(os.Args[last], "/usr/local/bin/stacksmith ") || !strings.HasSuffix(os.Args[last], " --json") {
			os.Exit(1)
		}
		if expected := os.Getenv("STACKSMITH_TEST_SSH_COMMAND"); expected != "" && os.Args[last] != expected {
			os.Exit(1)
		}
		result := os.Getenv("STACKSMITH_TEST_ROW_" + os.Args[last-1])
		if len(result) < 2 {
			os.Exit(1)
		}
		os.Stdout.WriteString(result[1:])
		os.Exit(int(result[0] - '0'))
	}
	os.Exit(m.Run())
}

func useSyntheticSSH(t *testing.T) {
	t.Helper()
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	ssh := filepath.Join(bin, "ssh")
	if runtime.GOOS == "windows" {
		ssh += ".exe"
	}
	if err := os.WriteFile(ssh, data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("PATH", bin)
	t.Setenv("STACKSMITH_TEST_SSH", "1")
	// Avoid a one-second race detector exit delay on each fake client.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	if path, err := exec.LookPath("ssh"); err != nil || path != ssh {
		t.Fatalf("synthetic SSH unavailable: %s %v", path, err)
	}
}

func TestFleetOutputAgreesWithExit(t *testing.T) {
	useSyntheticSSH(t)
	const inventory = "schemaVersion: 1\nhosts:\n  alpha: {role: agent, address: alpha}\n  beta: {role: agent, address: beta}\n  gamma: {role: agent, address: gamma}\n"
	if err := os.WriteFile("fleet.yml", []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args string, code int, wantCodes []int, texts ...string) {
		t.Helper()
		for _, asJSON := range []bool{false, true} {
			cmd := strings.Fields(args)
			if asJSON {
				cmd = append(cmd, "--json")
			}
			var out, diag bytes.Buffer
			if exit := execute(t.Context(), cmd, &out, &diag); exit != code || diag.Len() != 0 ||
				strings.Contains(out.String(), "PRIVATE") || strings.Contains(out.String(), "Cannot confirm this response") {
				t.Fatalf("%v exited %d: %s %s", cmd, exit, out.String(), diag.String())
			}
			if !asJSON {
				if strings.Contains(args, "--host ") && (strings.Contains(out.String(), "Requests:") || strings.Contains(out.String(), "Fleet:")) {
					t.Fatalf("fleet totals obscured the single host result: %s", out.String())
				}
				for _, want := range texts {
					if !strings.Contains(out.String(), want) {
						t.Fatalf("%v missing %q: %s", cmd, want, out.String())
					}
				}
				continue
			}
			var rows []fleet.Result
			if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != len(wantCodes) || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
				t.Fatal(cmd, out.String())
			}
			for i, r := range rows {
				if r.Code != wantCodes[i] || (r.Error != "") != (r.Code == 1) || (r.Output == nil) != (r.Code == 1) {
					t.Fatal(cmd, out.String())
				}
			}
		}
	}
	t.Run("installed identity and implicit status", func(t *testing.T) {
		for _, name := range []string{"alpha", "beta", "gamma"} {
			host := name
			if host == "gamma" {
				host = "wrong"
			}
			t.Setenv("STACKSMITH_TEST_ROW_"+name, `0{"schemaVersion":1,"host":"`+host+`","os":"linux","role":"agent","docker":true,"containers":[]}`)
		}
		run("--host alpha", 0, []int{0}, "alpha", "Inventory read")
		run("--fleet", 1, []int{0, 0, 1}, "gamma", "Failed", "2 succeeded")
		run("status --host gamma", 1, []int{1}, "gamma", "Failed")
	})

	t.Run("distinguish a refusal from a lost reply without forwarding private text", func(t *testing.T) {
		refused := `1{"schemaVersion":1,"error":{"code":"operation.failed","message":"PRIVATE"}}`
		t.Setenv("STACKSMITH_TEST_ROW_alpha", strings.Replace(refused, "PRIVATE", control.ErrAdministrator.Error(), 1))
		t.Setenv("STACKSMITH_TEST_ROW_beta", refused)
		t.Setenv("STACKSMITH_TEST_ROW_gamma", "1PRIVATE")
		for _, mode := range []string{"", " --verbose"} {
			run("init server --plan --host alpha"+mode, 1, []int{1}, "Preview blocked on alpha", "authorized administrator")
			run("plan init server --fleet"+mode, 1, []int{1, 1, 1}, "Preview blocked on alpha", "authorized administrator",
				"Preview blocked on beta", "sudo stacksmith init server --check", "gamma: Failed", "SSH response")
		}
	})

	const good = `0{"schemaVersion":1,"observedAt":"2026-01-01T01:00:00Z","role":"agent","completeDockerInventory":true,"containers":2,"checks":{"passed":{"inventory.docker":1}}}`
	t.Setenv("STACKSMITH_TEST_ROW_alpha", good)
	t.Setenv("STACKSMITH_TEST_ROW_beta", `2{"schemaVersion":1,"observedAt":"2026-01-01T01:00:00Z","role":"unknown","completeDockerInventory":false,"containers":0,"checks":{"unverified":{"inventory.docker":1}}}`)
	t.Setenv("STACKSMITH_TEST_ROW_gamma", strings.Replace(good, "agent", "PRIVATE", 1))
	run("brief --fleet", 1, []int{0, 2, 1}, "1 failed, 1 partial, 1 succeeded", "2 containers seen", "Docker inventory unavailable", "Incompatible health summary")
	run("brief --host beta", 2, []int{2}, "beta: Health summary: Portainer role unknown", "1 unverified", "Docker inventory unavailable")
	run("brief --host gamma", 1, []int{1}, "gamma: Failed", "Incompatible health summary")

	t.Run("partial exports identify hosts only in human diagnostics", func(t *testing.T) {
		for name, code := range map[string]string{"alpha": "0", "beta": "2", "gamma": "2"} {
			// A remote field cannot set the flag on the successful host.
			row := `{"schemaVersion":1,"hosts":{"NAME":{"role":"agent","address":"NAME","partialExport":true}}}`
			t.Setenv("STACKSMITH_TEST_ROW_"+name, code+strings.ReplaceAll(row, "NAME", name))
		}
		for _, asJSON := range []bool{false, true} {
			args := []string{"export", "--fleet"}
			if asJSON {
				args = append(args, "--json")
			}
			var out, diag bytes.Buffer
			if exit := execute(t.Context(), args, &out, &diag); exit != 2 || !json.Valid(out.Bytes()) ||
				strings.Contains(out.String(), "partial") || strings.Contains(diag.String(), "alpha") ||
				(asJSON && diag.Len() != 0) || (!asJSON && !strings.Contains(diag.String(), "Check coverage on beta, gamma")) {
				t.Fatal(args, exit, out.String(), diag.String())
			}
			if err := os.WriteFile("proposal.json", out.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			inv, err := fleet.Read("proposal.json")
			if err != nil || len(inv.Hosts) != 3 || len(inv.PartialExports()) != 0 {
				t.Fatal(inv, err)
			}
		}
		t.Setenv("STACKSMITH_TEST_ROW_gamma", "1PRIVATE")
		run("export --fleet", 1, []int{0, 2, 1}, "Export incomplete", "beta: agent", "Partial report.")
	})

	p, err := catalog.Describe([]string{appCatalogue(t, demoDirectory)}, "demo", "/var/lib/stacksmith/services")
	if err != nil {
		t.Fatal(err)
	}
	p.Entry.Root = "/srv/catalogue"
	p.FileStatus, p.Unchecked, p.Digest = catalog.FilesVerified, []string{"deployment", "runtimeHealth"}, strings.Repeat("b", 64)
	app, _ := json.Marshal(p)
	t.Setenv("STACKSMITH_TEST_ROW_alpha", "0"+string(app))
	t.Setenv("STACKSMITH_TEST_ROW_beta", "0"+strings.Replace(string(app), "demo", "PRIVATE", 1))
	t.Setenv("STACKSMITH_TEST_ROW_gamma", "0"+strings.Replace(string(app), "/srv/catalogue", "/PRIVATE", 1))
	run("verify demo --catalog /srv/catalogue --fleet", 1, []int{0, 1, 1}, "2 failed, 0 partial, 1 succeeded", "Verified private settings file", "DEMO_DIR", "Deployment and runtime health unchecked")
	run("verify --catalog /srv/catalogue demo --host alpha", 0, []int{0}, "alpha", "Verified private settings file", "owner 1000:1001")
	t.Setenv("STACKSMITH_TEST_ROW_beta", `1{"schemaVersion":1,"error":{"code":"operation.failed","message":"PRIVATE"}}`)
	run("verify demo --host beta", 1, []int{1}, "Application files unverified", "Deployment and runtime health unchecked.")
	empty, err := catalog.Describe([]string{appCatalogue(t, demoInputs)}, "demo", "/var/lib/stacksmith/services")
	if err != nil {
		t.Fatal(err)
	}
	empty.Entry.Root = "/srv/catalogue"
	app, _ = json.Marshal(empty)
	t.Setenv("STACKSMITH_TEST_ROW_alpha", "0"+string(app))
	run("verify demo --host alpha", 0, []int{0}, "No managed files declared", "Supply privately in Portainer", "Deployment and runtime health unchecked.")
}
