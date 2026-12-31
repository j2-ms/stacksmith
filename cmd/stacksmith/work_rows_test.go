package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/fleet"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func stableReviewFixture(t *testing.T) (cliupdate.Change, plan.Plan) {
	t.Helper()
	previous := version
	t.Cleanup(func() { version = previous })
	version = "v1.2.3"
	c := cliupdate.Change{Current: version, Tag: "v1.2.4", ReleaseID: "42", Commit: strings.Repeat("a", 40),
		Before: strings.Repeat("b", 64), After: strings.Repeat("c", 64)}
	r := plan.Request{Action: "update", Target: "cli", PublishedStable: true, Tag: c.Tag, Commit: c.Commit}
	return c, plan.New(time.Now().Add(-time.Minute), r, discovery.Snapshot{Host: "cedar"}, nil, c.Impact())
}

func TestWorkAndFleetScreenSizes(t *testing.T) {
	const host = "cedar"
	last := time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)
	records := control.WorkReport{SchemaVersion: 1, Host: host, State: "present"}
	var rows []fleet.Result
	for i := range 10 {
		created := last.Add(-time.Duration(i) * time.Hour)
		item := control.WorkItem{Host: host, ID: fmt.Sprintf("%064x", i+1), Action: "backup", Target: "portainer",
			Status: "applied", Marker: "present", Journal: "applied", Created: created,
			Expires: created.Add(plan.Lifetime), Finished: created.Add(time.Minute)}
		records.Items = append(records.Items, item)
		name := fmt.Sprintf("node-%02d", i+1)
		s := discovery.Snapshot{SchemaVersion: 1, Host: name, OS: "linux", Arch: "amd64", Role: "agent", Docker: true,
			Containers: []discovery.Container{{Name: "worker", State: "running"}, {Name: "portainer_agent", Kind: "agent", State: "running"}},
			Tailscale:  discovery.Tailscale{Known: true, Connected: true, IPs: []string{"100.64.0.2"}},
			Issues:     []string{"remote.credentials-unverified", "remote.journals-unverified"}}
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, fleet.Result{Name: name, Role: s.Role, Code: 2, Output: data})
	}
	for _, width := range []int{44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.render(records, options{args: []string{"work"}}, 0)
		t.Logf("work %d: %d rows", width, rowsUsed(out.String(), width))
		if rowsUsed(out.String(), width) > 23 || strings.Count(out.String(), "applied - backup of portainer") != 10 ||
			!strings.Contains(out.String(), "\nsudo stacksmith work --verbose\n") {
			t.Fatal(out.String())
		}
		out.Reset()
		p.render(rows, options{args: []string{"inspect"}, all: true, inventory: "fleet.yml"}, 2)
		t.Logf("fleet %d: %d rows", width, rowsUsed(out.String(), width))
		if rowsUsed(out.String(), width) > 23 || strings.Count(out.String(), "agent - 2 containers seen") != 10 ||
			strings.Count(out.String(), "Credentials and journals unchecked") != 1 ||
			strings.Count(out.String(), "Tailscale connected") != 1 ||
			!strings.Contains(out.String(), "\nstacksmith inspect --verbose --fleet --inventory fleet.yml\n") {
			t.Fatal(out.String())
		}
	}
}

func TestResumeUpdateScreenSize(t *testing.T) {
	c, x := stableReviewFixture(t)
	item := savedItem(x)
	item.Explanation = "Apply rechecks the host, executable and inputs. If any have changed, review a fresh plan."
	summary := item
	summary.Impact = nil
	for _, width := range []int{44, 80} {
		var out bytes.Buffer
		g := simulatedTask(t, &out, "1\n", freshAnswer{"Recheck this plan", "y\n"}, freshAnswer{"[y/N]", ""})
		g.p.width = width
		g.run = func(_ context.Context, o options) (any, int, error) {
			if len(o.args) != 2 || o.args[0] != "work" || o.args[1] != x.ID {
				t.Fatal(o)
			}
			return savedList(item), 0, nil
		}
		g.recheck = func(_ context.Context, id, build string) (plan.Plan, error) {
			if id != x.ID || build != version {
				t.Fatal(id, build)
			}
			return x, nil
		}
		if err := g.chooseWork(savedList(summary)); err != io.EOF {
			t.Fatal(err)
		}
		// Include the two replies. Stop at the final question, before
		// its cursor and the message about the simulated disconnect.
		lines := strings.Split(out.String(), "> ")
		if len(lines) != 4 {
			t.Fatal(out.String())
		}
		screen := lines[0] + "> 1\n" + lines[1] + "> y\n" + lines[2]
		t.Logf("resume %d: %d rows", width, rowsUsed(screen, width))
		if rowsUsed(screen, width) > 46 || strings.Contains(screen, "Original plan") ||
			!strings.Contains(lines[0], "stable CLI update "+c.Tag) ||
			!strings.Contains(lines[1], "Type details for the saved plan.") ||
			!strings.Contains(lines[1], "Recheck this plan on cedar? [y/N]") ||
			!strings.Contains(lines[2], "Update Stacksmith to "+c.Tag+" on cedar? [y/N]") ||
			!strings.Contains(lines[2], "Press Enter to decide later.") {
			t.Fatal(screen)
		}
	}
}
