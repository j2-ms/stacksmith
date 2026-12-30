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
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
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

func TestFleetMenuRetainsSelectionAndUsesNoNewConnections(t *testing.T) {
	t.Chdir(t.TempDir())
	writeInventoryFixture(t, "fleet.yml", "alpha", "lost", "sick")
	writeInventoryFixture(t, "fleet.local.yml", "fallback")
	writeInventoryFixture(t, "my fleet.yml", "alias", "beta")
	if err := os.WriteFile("bad.yml", []byte("private: PRIVATE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, file, host string
		want                    []string
		messages                []string
		exit                    int
	}{
		{
			"default and review", "3\n\nall\n1\n\n2\nr\nd\n\n3\nb\n\nq\n", "fleet.yml", "",
			[]string{"ops@alpha", "ops@lost", "ops@sick"},
			[]string{"1 lost - Failed", "2 sick - Partial", "3 alpha - Partial", "No inspection confirmed", "Selected ops@lost", "sick - Health and access", "container.health", "Selected ops@alpha"}, 0,
		},
		{
			"correct path and choose", "3\nmissing.yml\nbad.yml\nmy fleet.yml\n9\n2\n1\nr\nd\n\nq\n", "my fleet.yml", "beta",
			[]string{"ops@beta"}, []string{"Inventory file not found", "Invalid v1 fleet inventory", "Fleet - host beta", "beta - Health and access"}, 0,
		},
		{
			"untrusted host name", "3\nmy fleet.yml\n1\n1\nr\n\nq\n", "my fleet.yml", "alias",
			[]string{"ops@alias"}, []string{"Identity unconfirmed", "Selected ops@alias", "Reported hostname untrusted", "alias - Health and access", "Check directly on alias"}, 0,
		},
		{
			"no implicit host", "3\n\n\nb\nq\n", "", "",
			nil, []string{"Type all or a host number to connect"}, 0,
		},
		{
			"incomplete selection", "3\n\nall", "", "",
			nil, []string{"Input cancelled."}, 1,
		},
		{
			"lost session with results", "3\n\n1\n1\nr", "fleet.yml", "alpha",
			[]string{"ops@alpha"}, []string{"Input cancelled."}, 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			var out bytes.Buffer
			p := printer{out: &out, width: 80, ascii: true}
			g := newGuide(t.Context(), strings.NewReader(tc.input), p, p, options{})
			g.run = func(ctx context.Context, o options) (any, int, error) {
				if !slices.Equal(o.args, []string{"inspect"}) || o.inventory != tc.file || o.host != tc.host ||
					o.all != (tc.host == "") || o.selection == nil || !strings.Contains(out.String(), "\n"+tc.file+"\n") ||
					!strings.Contains(out.String(), "Checking ") {
					t.Fatal(o, out.String())
				}
				inv, err := o.selectedInventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return inspectFleet(ctx, inv, o.host, func(_ context.Context, address string) (discovery.Snapshot, error) {
					calls = append(calls, address)
					return fixtureObservation(address)
				})
			}
			exit := g.home(true)
			if exit != tc.exit || !slices.Equal(calls, tc.want) || g.defaults.selection != nil {
				t.Fatalf("exit %d, calls %v: %s", exit, calls, out.String())
			}
			for _, msg := range tc.messages {
				if !strings.Contains(out.String(), msg) {
					t.Fatalf("missing %q: %s", msg, out.String())
				}
			}
			for _, prohibited := range []string{"PRIVATE", "fallback", "sudo ", "stacksmith doctor", "stacksmith inspect", "Check directly on untrusted"} {
				if strings.Contains(out.String(), prohibited) {
					t.Fatalf("unexpected %q: %s", prohibited, out.String())
				}
			}
		})
	}
}

func TestFleetChangedBeforeConnectionOrAfterObservation(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Chdir(t.TempDir())
		writeInventoryFixture(t, "fleet.yml", "alpha")
		writeInventoryFixture(t, "fleet.local.yml", "fallback")
		writeInventoryFixture(t, "checked file.yml", "beta")
		var out bytes.Buffer
		p := printer{out: &out, width: 80, ascii: true, guided: true}
		g := newGuide(t.Context(), strings.NewReader("\n1\ni\nchecked file.yml\nall\n1\nr\n\n1\nd\n\n\n"), p, p, options{})
		args, err := g.inventory()
		if err != nil {
			t.Fatal(err)
		}
		if remove {
			if err := os.Remove("fleet.yml"); err != nil {
				t.Fatal(err)
			}
		} else {
			writeInventoryFixture(t, "fleet.yml", "injected")
		}
		var calls []string
		g.run = func(ctx context.Context, o options) (any, int, error) {
			inv, err := o.selectedInventory(ctx)
			if err != nil {
				return nil, 1, err
			}
			return inspectFleet(ctx, inv, o.host, func(_ context.Context, address string) (discovery.Snapshot, error) {
				calls = append(calls, address)
				writeInventoryFixture(t, "checked file.yml", "injected")
				return fixtureObservation(address)
			})
		}
		if err := g.task(args); err != nil || !slices.Equal(calls, []string{"ops@beta"}) {
			t.Fatal(err, calls, out.String())
		}
		if !strings.Contains(out.String(), "Choose the inventory and scope again") ||
			!strings.Contains(out.String(), "beta - Health and access") || !strings.Contains(out.String(), "Inventory details") ||
			strings.Contains(out.String(), "injected") || strings.Contains(out.String(), "fallback") {
			t.Fatal(out.String())
		}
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
		if err != nil || code != 2 || rows[0].ReceivedAt.IsZero() || rows[0].ReceivedAt.After(time.Now()) {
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
			if strings.Contains(out.String(), want) == verbose || strings.Contains(out.String(), "--host alpha") ||
				strings.Contains(out.String(), "> ") || strings.Contains(out.String(), "sudo ") {
				t.Fatal(out.String())
			}
		}
		jsonAfter, _ := json.Marshal(rows)
		if !bytes.Equal(jsonBefore, jsonAfter) || strings.Contains(strings.ToLower(string(jsonAfter)), "receivedat") {
			t.Fatal(string(jsonAfter))
		}
	}
}
