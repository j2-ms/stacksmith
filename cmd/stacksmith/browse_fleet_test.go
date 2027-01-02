package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/progress"
)

func writeInventoryFixture(t *testing.T, path string, names ...string) {
	t.Helper()
	var data strings.Builder
	data.WriteString("schemaVersion: 1\nhosts:\n")
	for _, n := range names {
		fmt.Fprintf(&data, "  %s: {role: server, address: ops@%s}\n", n, n)
	}
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestFleetRequiresExplicitValidInventoryScope(t *testing.T) {
	t.Chdir(t.TempDir())
	writeInventoryFixture(t, "fleet.yml", "alpha")
	writeInventoryFixture(t, "fleet.local.yml", "fallback")
	if err := os.WriteFile("bad.yml", []byte("private: PRIVATE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, host, want string }{
		{"fleet.yml", "", "Select --host or --fleet"},
		{"fleet.yml", "missing", "Unknown inventory host"},
		{"missing.yml", "alpha", "Inventory file not found"},
		{"bad.yml", "alpha", "Invalid v1 fleet inventory"},
	} {
		o := options{args: []string{"status"}, host: tc.host, inventory: tc.path}
		inv, err := o.selectedInventory(t.Context())
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.path) ||
			strings.Contains(err.Error(), "PRIVATE") || len(inv.Hosts) != 0 {
			t.Fatal(tc, err, inv)
		}
	}
}

func TestFleetChangedBeforeConnectionOrAfterObservation(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeInventoryFixture(t, "fleet.yml", "fallback")
	const path = "checked file.yml"
	o := options{args: []string{"status"}, all: true, inventory: path, verbose: true}
	for _, remove := range []bool{false, true} {
		writeInventoryFixture(t, path, "alpha", "beta")
		ctx := progress.With(t.Context(), func(message string) {
			if message != "Checking inventory for all 2 hosts" {
				t.Fatal(message)
			}
			if remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				writeInventoryFixture(t, path, "injected")
			}
		})
		inv, err := o.selectedInventory(ctx)
		if err == nil || len(inv.Hosts) != 0 || !strings.Contains(err.Error(), path) ||
			!remove && !strings.Contains(err.Error(), "No connection started") {
			t.Fatal(err, inv)
		}
		for _, machine := range []bool{false, true} {
			writeInventoryFixture(t, path, "alpha", "beta")
			args := []string{"status", "--fleet", "--verbose", "--inventory", path}
			if machine {
				args = append(args, "--json")
			}
			var out, diag bytes.Buffer
			if code := execute(ctx, args, &out, &diag); code != 1 {
				t.Fatal(code, out.String(), diag.String())
			}
			if machine {
				if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), err.Error()) || diag.Len() != 0 {
					t.Fatal(out.String(), diag.String())
				}
			} else if out.Len() != 0 || !strings.Contains(diag.String(), "\n"+path+"\n") {
				t.Fatal(out.String(), diag.String())
			}
		}
	}
	// Once selected, a later file edit cannot redirect the in-memory mapping.
	writeInventoryFixture(t, path, "alpha", "beta")
	inv, err := o.selectedInventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	writeInventoryFixture(t, path, "injected")
	if len(inv.Hosts) != 2 || inv.Hosts["beta"].Address != "ops@beta" || inv.Hosts["alpha"].Address != "ops@alpha" {
		t.Fatal(inv)
	}
}

func TestFleetInventoryProgressAndResults(t *testing.T) {
	useSyntheticSSH(t)
	const path = "private list.yml"
	x := testPlan()
	writeInventoryFixture(t, path, x.Host)
	s := emptyHealthHost()
	s.Host, s.Role, s.SchemaVersion, s.Containers = x.Host, "server", 1, []discovery.Container{}
	for _, tc := range []struct {
		command string
		reply   any
		want    string
	}{
		{"plan adopt --component maintenance --fleet", x, "stacksmith apply --plan " + x.ID + " --host " + x.Host + " --inventory 'private list.yml'"},
		{"status --fleet", s, x.Host + ": Inventory read"},
		{"status --host " + x.Host, s, x.Host + ": Inventory read"},
		{"doctor --host " + x.Host, observedReport(s, false), x.Host + ": Health and access"},
	} {
		data, err := json.Marshal(tc.reply)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("STACKSMITH_TEST_ROW_ops@"+x.Host, "0"+string(data))
		o, err := parse(append(strings.Fields(tc.command), "--inventory", path))
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				o.verbose = verbose
				var diag bytes.Buffer
				ctx := (printer{out: &diag, width: width, ascii: true}).progress(t.Context(), verbose)
				result, code, err := dispatch(ctx, o)
				if err != nil || code != 0 {
					t.Fatal(tc.command, code, err)
				}
				out := inspectionScreen(t, width, o, result, code)
				if !strings.Contains(strings.Join(strings.Fields(out), " "), tc.want) ||
					strings.Contains(out, "Requests:") || strings.Contains(out, "Inventory: "+path) != (o.all || verbose && o.args[0] == "doctor") ||
					strings.Contains(diag.String(), path) != (verbose && o.args[0] == "status" && !o.all) ||
					strings.Contains(diag.String(), "Checking inventory") != verbose || !verbose && diag.Len() != 0 {
					t.Fatal(tc.command, out, diag.String())
				}
			}
		}
	}
}

func TestFleetDirectFollowUpPreservesScopeAndAgentOutput(t *testing.T) {
	const path = "an inventory.yml"
	for _, name := range []string{"", "beta"} {
		var rows []fleet.Result
		for _, host := range []string{"alpha", "beta"} {
			if name == "" || name == host {
				data, _ := json.Marshal(discovery.Snapshot{SchemaVersion: 1, Host: host, Role: "server", Docker: true, OS: "linux", Containers: []discovery.Container{}})
				rows = append(rows, fleet.Result{Name: host, Role: "server", Output: data})
			}
		}
		scope := "--fleet"
		if name != "" {
			scope = "--host " + name
		}
		jsonBefore, _ := json.Marshal(rows)
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			o := options{args: []string{"status"}, all: name == "", host: name, inventory: path, verbose: verbose}
			(printer{out: &out, width: 44, ascii: true}).fleet(rows, o)
			want := "\nstacksmith doctor " + scope + " --inventory 'an inventory.yml'\n"
			if strings.Contains(strings.Join(strings.Fields(out.String()), " "), "replace --fleet with --host NAME") != o.all ||
				!strings.Contains(out.String(), want) || strings.Contains(out.String(), "--host alpha") ||
				strings.Contains(out.String(), "> ") || strings.Contains(out.String(), "sudo ") {
				t.Fatal(out.String())
			}
		}
		jsonAfter, _ := json.Marshal(rows)
		if !bytes.Equal(jsonBefore, jsonAfter) {
			t.Fatal(string(jsonAfter))
		}
	}
}
