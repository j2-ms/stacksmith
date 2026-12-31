package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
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

func fixtureObservation(address string) (discovery.Snapshot, error) {
	s := discovery.Snapshot{
		SchemaVersion: 1, Host: strings.TrimPrefix(address, "ops@"), Role: "server", OS: "linux", Arch: "amd64",
		Docker: true, Issues: []string{"remote.credentials-unverified", "remote.journals-unverified"},
	}
	switch s.Host {
	case "lost":
		return discovery.Snapshot{}, errors.New("untrusted SSH stderr\nPRIVATE")
	case "alias":
		s.Host = "untrusted"
	case "sick":
		s.Containers = []discovery.Container{{Name: "web", Health: "unhealthy", State: "running"}}
	}
	return s, nil
}

func TestFleetInspectionRetainsSelectionAndUsesOneConnectionPerHost(t *testing.T) {
	t.Chdir(t.TempDir())
	writeInventoryFixture(t, "fleet.yml", "alpha", "lost", "sick")
	writeInventoryFixture(t, "fleet.local.yml", "fallback")
	writeInventoryFixture(t, "my fleet.yml", "alias", "beta")
	for _, tc := range []struct {
		name                  string
		flags, want, messages []string
		exit, observations    int
	}{
		{
			"default fleet", []string{"--fleet"},
			[]string{"ops@alpha", "ops@lost", "ops@sick"},
			[]string{"Fleet - all 3 hosts", "fleet.yml", "1 failed, 2 partial", "lost - Failed", "sick - Partial inspection", "web", "container.health", "alpha - Partial inspection"}, 1, 2,
		},
		{
			"named host", []string{"--inventory", "my fleet.yml", "--host", "beta"},
			[]string{"ops@beta"}, []string{"Fleet - host beta", "my fleet.yml", "0 failed, 1 partial", "beta - Partial inspection", "Check journals directly on beta"}, 2, 1,
		},
		{
			"unconfirmed host", []string{"--host", "alias", "--inventory", "my fleet.yml"},
			[]string{"ops@alias"}, []string{"Fleet - host alias", "my fleet.yml", "1 failed, 0 partial", "alias - Failed", "Expected role server", "alias - Unconfirmed inspection", "Reported hostname untrusted", "Check journals directly on alias"}, 1, 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := parse(append([]string{"inspect", "--verbose"}, tc.flags...))
			if err != nil {
				t.Fatal(err)
			}
			inv, err := o.selectedInventory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			rows, code, err := inspectFleet(t.Context(), inv, o.host, func(_ context.Context, address string) (discovery.Snapshot, error) {
				calls = append(calls, address)
				return fixtureObservation(address)
			})
			if err != nil || code != tc.exit || !slices.Equal(calls, tc.want) {
				t.Fatal(err, code, calls)
			}
			before, _ := json.Marshal(rows)
			for _, width := range []int{20, 44, 80} {
				var out bytes.Buffer
				(printer{out: &out, width: width, ascii: true}).render(rows, o, code)
				screen := strings.Join(strings.Fields(out.String()), " ")
				if strings.Contains(screen, "replace --fleet with --host NAME") != o.all {
					t.Fatal(screen)
				}
				// Failed connections first, then urgent workloads. JSON stays in request order.
				rest := screen
				for _, msg := range tc.messages {
					var found bool
					_, rest, found = strings.Cut(rest, msg)
					if !found {
						t.Fatalf("%d columns, missing %q in order: %s", width, msg, out.String())
					}
				}
				for _, want := range []string{"Inventory details", "Health and access", "inventory.docker"} {
					if strings.Count(screen, want) != tc.observations {
						t.Fatal(want, out.String())
					}
				}
				for _, avoid := range []string{"PRIVATE", "fallback", "sudo ", "stacksmith doctor", "stacksmith inspect", "Check journals directly on untrusted", "Enter ", "omitted"} {
					if strings.Contains(screen, avoid) {
						t.Fatalf("unexpected %q: %s", avoid, out.String())
					}
				}
			}
			after, _ := json.Marshal(rows)
			if !bytes.Equal(before, after) || !slices.Equal(calls, tc.want) {
				t.Fatal("rendering changed a request or result")
			}
		})
	}
}

func TestFleetGroupsOnlyConfirmedInspectionsAndKeepsExceptionsBesideTheirHost(t *testing.T) {
	inv := fleet.Inventory{Hosts: map[string]fleet.Host{}}
	for _, name := range []string{"alpha", "alias", "lost", "nolist", "sick"} {
		inv.Hosts[name] = fleet.Host{Role: "server", Address: "ops@" + name}
	}
	rows, code, err := inspectFleet(t.Context(), inv, "", func(_ context.Context, address string) (discovery.Snapshot, error) {
		s, err := fixtureObservation(address)
		if err != nil || s.Host == "untrusted" {
			return s, err
		}
		s.Issues = append(s.Issues, "tailscale.serve-unknown")
		s.Tailscale = discovery.Tailscale{Known: true, Connected: true, IPs: []string{"100.64.0.2"}}
		switch s.Host {
		case "nolist":
			// Without a Docker list the probe cannot identify Portainer.
			s.Docker, s.Role = false, "unknown"
			s.Issues = []string{"docker.list-incomplete", "remote.credentials-unverified", "remote.journals-unverified"}
			s.Tailscale.Connected = false
		case "sick":
			s.Tailscale.AgentFunnel = true
			s.Maintenance = discovery.Maintenance{
				Installed: true, Pending: []string{"agent"}, TimerState: "inactive", ServiceState: "active",
			}
			s.Issues = append(s.Issues, "maintenance.lock-unavailable")
		case "alpha":
			// Repeated codes on one host cannot make its gap look universal.
			s.Issues = append(s.Issues, "new.check", "new.check", "new.check")
		}
		return s, nil
	})
	if err != nil || code != 1 || len(rows) != 5 {
		t.Fatal(err, code, rows)
	}
	before, _ := json.Marshal(rows)
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		o := options{args: []string{"inspect"}, all: true, inventory: "fleet.yml"}
		(printer{out: &out, width: width, ascii: true}).render(rows, o, code)
		screen := strings.Join(strings.Fields(out.String()), " ")
		rest := screen
		for _, part := range []string{
			"3 failed, 2 partial, 0 succeeded", "Needs attention - sick", "alias - Failed", "Unconfirmed response", "Reported hostname untrusted",
			"lost - Failed", "nolist - Failed", "Role unknown", "Expected role server", "nolist - Unconfirmed inspection",
			"Docker inventory unavailable", "number of containers is unknown", "Tailscale disconnected",
			"Partial inspections", "Credentials and journals unchecked", "Tailscale connected", "Tailscale Serve settings are unknown.",
			"sick - server - 1 container seen", "Funnel is enabled", "Pending maintenance on agent", "Maintenance lock busy",
			"web - unhealthy", "Next run - unknown", "The service can continue",
			"alpha - server - 0 containers seen", "Unchecked - new.check", "replace --fleet with --host NAME",
		} {
			var found bool
			_, rest, found = strings.Cut(rest, part)
			if !found {
				t.Fatalf("missing or out of order %q at %d columns: %s", part, width, out.String())
			}
		}
		if strings.Count(screen, "Credentials and journals unchecked") != 3 || strings.Contains(screen, "nolist - server") ||
			strings.Count(screen, "Tailscale Serve settings are unknown.") != 1 ||
			strings.Count(screen, "Unchecked - new.check") != 1 ||
			strings.Contains(screen, "PRIVATE") || strings.Contains(screen, "stacksmith inspect") || strings.Contains(screen, "sudo") {
			t.Fatal(out.String())
		}
	}
	if after, _ := json.Marshal(rows); !bytes.Equal(before, after) {
		t.Fatal("rendering altered the JSON response")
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
		o := options{args: []string{"inspect"}, host: tc.host, inventory: tc.path}
		inv, err := o.selectedInventory(t.Context())
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.path) ||
			strings.Contains(err.Error(), "PRIVATE") || len(inv.Hosts) != 0 {
			t.Fatal(tc, err, inv)
		}
	}
}

func TestFleetChangedBeforeConnectionOrAfterObservation(t *testing.T) {
	t.Chdir(t.TempDir())
	writeInventoryFixture(t, "fleet.yml", "fallback")
	const path = "checked file.yml"
	o := options{args: []string{"inspect"}, all: true, inventory: path, verbose: true}
	for _, remove := range []bool{false, true} {
		writeInventoryFixture(t, path, "alpha", "beta")
		ctx := progress.With(t.Context(), func(message string) {
			if message != "Inventory "+path+" for all 2 hosts" {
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
	}
	// Once inspection starts, edits must never redirect subsequent SSH
	// connections, change the names printed or retarget a follow-up.
	writeInventoryFixture(t, path, "alpha", "beta")
	inv, err := o.selectedInventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	rows, code, err := inspectFleet(t.Context(), inv, o.host, func(_ context.Context, address string) (discovery.Snapshot, error) {
		calls = append(calls, address)
		writeInventoryFixture(t, path, "injected")
		return fixtureObservation(address)
	})
	if err != nil || code != 2 || !slices.Equal(calls, []string{"ops@alpha", "ops@beta"}) {
		t.Fatal(err, code, calls)
	}
	var out bytes.Buffer
	(printer{out: &out, width: 80, ascii: true}).render(rows, o, code)
	if !strings.Contains(out.String(), "beta - Partial inspection") || !strings.Contains(out.String(), "alpha - Partial inspection") ||
		strings.Contains(out.String(), "injected") || strings.Contains(out.String(), "fallback") {
		t.Fatal(out.String())
	}
}

func TestFleetDirectFollowUpPreservesScopeAndAgentOutput(t *testing.T) {
	const path = "an inventory.yml"
	for _, name := range []string{"", "beta"} {
		inv := fleet.Inventory{SchemaVersion: 1, Hosts: map[string]fleet.Host{
			"alpha": {Address: "ops@alpha", Role: "server"}, "beta": {Address: "ops@beta", Role: "server"},
		}}
		rows, code, err := inspectFleet(t.Context(), inv, name, func(_ context.Context, address string) (discovery.Snapshot, error) {
			return fixtureObservation(address)
		})
		if err != nil || code != 2 || len(rows) == 0 {
			t.Fatal(rows, code, err)
		}
		scope := "--fleet"
		if name != "" {
			scope = "--host " + name
		}
		jsonBefore, _ := json.Marshal(rows)
		for _, verbose := range []bool{false, true} {
			var out bytes.Buffer
			o := options{args: []string{"inspect"}, all: name == "", host: name, inventory: path, verbose: verbose}
			(printer{out: &out, width: 44, ascii: true}).fleet(rows, o)
			want := "\nstacksmith inspect --verbose " + scope + " --inventory 'an inventory.yml'\n"
			if strings.Contains(strings.Join(strings.Fields(out.String()), " "), "replace --fleet with --host NAME") != o.all ||
				strings.Contains(out.String(), want) == verbose || strings.Contains(out.String(), "--host alpha") ||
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
