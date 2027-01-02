package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func TestProtectionSelectionBeforeAccess(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct{ args, want string }{
		{"backup", "backup portainer"}, {"recover portainer", "Snapshot field"},
		{"recover portainer@abc", "64-character"}, {"restore", "restore portainer"},
		{"egress", "egress init"}, {"egress invalid", "egress verify"},
		{"backup portainer", ""}, {"restore portainer@" + id, ""}, {"recover portainer@" + id, ""},
		{"egress init", ""}, {"egress verify", ""},
	} {
		o := options{args: strings.Fields(tc.args)}
		args, err := o.operatorArgs(false)
		if (err == nil) != (tc.want == "") || err != nil && (len(args) != 0 || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v %v", tc.args, args, err)
		}
	}
	for _, cmd := range []string{"plan recover portainer --json", "restore portainer@" + id + " --plan --json"} {
		if _, err := parse(strings.Fields(cmd)); err != nil {
			t.Errorf("legacy selection %q refused: %v", cmd, err)
		}
	}
	for _, cmd := range []string{"backup", "plan recover portainer@abc", "restore --plan", "egress unknown"} {
		args := append(strings.Fields(cmd), "--json")
		if _, err := parse(args); err == nil {
			t.Fatalf("invalid selection reached dispatch: %s", cmd)
		}
		var out, diag bytes.Buffer
		if code := execute(t.Context(), args, &out, &diag); code != 1 || diag.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") {
			t.Errorf("%s: %d %s %s", cmd, code, out.String(), diag.String())
		}
	}
}

func TestFirstBackupHelpDistinguishesMissingMount(t *testing.T) {
	for _, args := range [][]string{{"backup"}, {"plan", "backup"}, {"backup", "fixture"}} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true}
		if err := p.help(args, false); err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(out.String(), "\n"+recovery.ProvisionGuide+"\n") ||
			!strings.Contains(plain, "expected repository mount") ||
			!strings.Contains(plain, "Never initialize over a missing or existing backup") {
			t.Fatal(args, out.String())
		}
		out.Reset()
		p.failure(options{args: args}, errors.New("For a new repository only, see "+recovery.ProvisionGuide))
		if !strings.Contains(out.String(), "\n"+recovery.ProvisionGuide+"\n") {
			t.Fatal("setup URL split or punctuated", out.String())
		}
	}
}

func TestReturningToPrivateBackupAndStagingAttempts(t *testing.T) {
	snap, checksum := strings.Repeat("a", 64), strings.Repeat("c", 64)
	dir := "/var/lib/stacksmith/recovery/fixture/"
	stage := dir + "restore-" + snap[:12] + "-456/"
	archive, marker := stage+"fixture.tar.gz", stage+"VERIFIED.json"
	f := recovery.FollowUp{Snapshot: snap, Checksum: checksum, Receipt: marker, Archive: archive}
	for _, tc := range []struct {
		action, target, status string
		e                      recovery.Evidence
		want                   []string
	}{
		{"backup", "fixture", "applied", recovery.Evidence{State: recovery.SavedReceipt, FollowUp: recovery.FollowUp{Snapshot: snap, Receipt: dir + snap + ".json", Checksum: checksum}},
			[]string{"Matching backup receipt", dir + snap + ".json", "off-host", "password separately"}},
		{"backup", "fixture", "applied", recovery.Evidence{State: recovery.Unknown, FollowUp: recovery.FollowUp{Snapshot: snap, Receipt: dir + snap + ".json"}, Problem: "Backup receipt missing."},
			[]string{"Expected backup receipt", dir + snap + ".json", "Do not rely on this backup"}},
		{"backup", "fixture", "uncertain", recovery.Evidence{State: recovery.SavedReceipt, FollowUp: recovery.FollowUp{Snapshot: snap, Receipt: dir + snap + ".json", Checksum: checksum}},
			[]string{"Matching backup receipt", "operation remains unresolved", "Check the journal", "Do not replay"}},
		{"restore", "fixture", "applied", recovery.Evidence{State: recovery.CompleteArchive, FollowUp: f},
			[]string{"restore rehearsal for fixture", archive, marker, checksum, "Stop on any mismatch", "Import only in isolation", "Check the restored data", "removing the private plaintext copy"}},
		{"recover", "fixture@" + snap, "uncertain", recovery.Evidence{State: recovery.CompleteArchive, FollowUp: f},
			[]string{"recovery on a replacement host", "operation remains unresolved", "Do not replay", archive, marker, checksum, "independent backup receipt", "Do not import or delete"}},
		{"restore", "fixture", "failed", recovery.Evidence{State: recovery.IncompletePlaintext, FollowUp: recovery.FollowUp{Snapshot: snap, Receipt: marker, Archive: archive}, Problem: "Plaintext present without VERIFIED.json."},
			[]string{"Incomplete staging attempt", "without VERIFIED.json", archive, "Expected verification file", marker, "Do not import or delete"}},
		{"restore", "fixture", "applied", recovery.Evidence{State: recovery.Unknown, FollowUp: recovery.FollowUp{Snapshot: snap}, Problem: "Check the original host."},
			[]string{"File outcome unknown", "Check the original host", "Do not import or delete"}},
	} {
		item := control.WorkItem{ID: strings.Repeat("b", 64), Host: "cedar", Action: tc.action, Target: tc.target, Status: tc.status, Recovery: &tc.e}
		if item.Status == "failed" {
			item.Explanation = control.FailedOperation
		}
		work := control.WorkReport{Host: item.Host, Items: []control.WorkItem{item}}
		for _, width := range []int{20, 44, 80} {
			for _, verbose := range []bool{false, true} {
				var out bytes.Buffer
				p := printer{out: &out, width: width, ascii: true}
				p.render(work, options{args: []string{"work"}, verbose: verbose}, 0)
				if item.Status == "failed" && !strings.Contains(strings.Join(strings.Fields(out.String()), " "), control.FailedOperation) {
					t.Fatal("missing warning in the list", out.String())
				}
				if strings.Contains(out.String(), dir) || strings.Contains(out.String(), checksum) {
					t.Fatal("exposed private details in the list", out.String())
				}
				out.Reset()
				p.render(work, options{args: []string{"work", item.ID}, verbose: verbose}, 0)
				plain := strings.Join(strings.Fields(out.String()), " ")
				if !strings.Contains(out.String(), "\n"+snap+"\n") || strings.Contains(plain, "stacksmith apply") || strings.Contains(plain, "[y/N]") ||
					strings.Contains(plain, control.FailedOperation) ||
					tc.action == "backup" && strings.Contains(plain, "import") ||
					((tc.e.State != recovery.CompleteArchive || tc.status != "applied") && strings.Contains(plain, "Import only in isolation")) {
					t.Fatal(tc.action, out.String())
				}
				for _, part := range tc.want {
					if !strings.Contains(plain, part) {
						t.Fatalf("missing %q in %s", part, out.String())
					}
				}
			}
		}
	}
}

func TestTerminalRecoveryAlwaysRequiresAnExplicitSnapshot(t *testing.T) {
	for _, line := range []string{"recover demo", "recover demo --plan", "plan recover demo"} {
		o, err := parse(strings.Fields(line))
		if err != nil {
			t.Fatal("script compatibility", err)
		}
		var out bytes.Buffer
		g := simulatedTask(t, &out, "")
		g.direct = true
		if err = g.perform(o); err != applyFailed || !strings.Contains(out.String(), "APP@SNAPSHOT") {
			t.Fatal(line, err, out.String())
		}
	}
}

func TestSavedStagingSelectionsRemainDistinct(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	work := savedList(control.WorkItem{Action: "restore", Target: "demo", Status: "unused"},
		control.WorkItem{Action: "recover", Target: "demo@" + a, Status: "unused"},
		control.WorkItem{Action: "recover", Target: "demo@" + b, Status: "unused"})
	for _, verbose := range []bool{false, true} {
		var out bytes.Buffer
		p := printer{out: &out, width: 44, ascii: true}
		p.workReport(work, false, verbose)
		plain := strings.Join(strings.Fields(out.String()), " ")
		for _, want := range []string{"restore rehearsal for demo", "latest local receipt", "recovery on a replacement host", a[:12], b[:12]} {
			if !strings.Contains(plain, want) {
				t.Fatal(want, out.String())
			}
		}
		if strings.Contains(out.String(), "\n"+a+"\n") != verbose || strings.Contains(out.String(), "\n"+b+"\n") != verbose {
			t.Fatal(verbose, out.String())
		}
	}
}

func TestProtectionReviewPathsAndExistingProxy(t *testing.T) {
	const path = "/srv/a private  export/backup.tar.gz"
	for _, width := range []int{20, 44, 80} {
		var out bytes.Buffer
		p := printer{out: &out, width: width, ascii: true}
		p.detail(path)
		if out.String() != path+"\n" {
			t.Fatal("review split the path", out.String())
		}
		out.Reset()
		c := egress.Change{Target: "init", UID: 987, GID: 988, Existing: "checked"}
		x := plan.New(time.Now(), plan.Request{Action: "egress", Target: "init"}, discovery.Snapshot{Host: "cedar"}, nil,
			plan.Impact{}.WithResult(c.FollowUp().Deployment...))
		g := simulatedTask(t, &out, "")
		g.p.width = width
		if g.directReview(x) != 0 || !strings.Contains(out.String(), "\nsudo stacksmith egress verify --plan\n") ||
			!strings.Contains(out.String(), "\nIRON_PROXY_CONFIG_DIR=") ||
			strings.Contains(out.String(), x.ID) || strings.Contains(out.String(), "[y/N]") {
			t.Fatal(out.String())
		}
	}
}

func TestProtectionResultsStayLocal(t *testing.T) {
	const dir = "/var/lib/stacksmith/recovery/portainer/"
	const stage = dir + "restore-aaaaaaaaaaaa-321645/"
	snap := strings.Repeat("a", 64)
	checksum := strings.Repeat("c", 64)
	backup := recovery.FollowUp{Snapshot: snap, Checksum: checksum, Receipt: dir + snap + ".json"}
	staged := recovery.FollowUp{Snapshot: snap, Checksum: checksum, Archive: stage + "portainer.tar.gz", Receipt: stage + "VERIFIED.json"}
	init := egress.Change{Target: "init", UID: 987, GID: 988}
	probe := egress.Change{Target: "verify", Probe: egress.Probe{Host: "example.com", Allowed: "/open", Denied: "/closed"}}
	for _, tc := range []struct {
		r    control.Receipt
		want []string
	}{
		{control.Receipt{Action: "backup", Target: "portainer", Recovery: backup},
			[]string{"Backup verified", "\n" + snap + "\n", backup.Receipt, "sudo stacksmith restore portainer@" + snap + " --plan\n"}},
		{control.Receipt{Action: "restore", Target: "portainer", Recovery: staged},
			[]string{"plaintext", staged.Archive, "Compare VERIFIED.json with your independent backup receipt", staged.Receipt, checksum, "isolation"}},
		{control.Receipt{Action: "recover", Target: "portainer@" + snap, Recovery: staged},
			[]string{staged.Archive, staged.Receipt, checksum, "independent backup receipt"}},
		{control.Receipt{Action: "egress", Target: "init", Egress: init.FollowUp()},
			[]string{"IRON_PROXY_UID=987", "IRON_PROXY_GID=988", "\nsudo stacksmith egress verify --plan\n"}},
		{control.Receipt{Action: "egress", Target: "verify", Egress: probe.FollowUp()},
			[]string{"HTTP 200  https://example.com/open", "HTTP 403  https://example.com/closed", "direct connections fail"}},
	} {
		r := tc.r
		r.Host, r.ID, r.Status = "cedar", strings.Repeat("b", 64), "applied"
		plain := r
		plain.Recovery, plain.Egress = recovery.FollowUp{}, egress.FollowUp{}
		want, err := json.Marshal(plain)
		got, err2 := json.Marshal(r)
		if err != nil || err2 != nil || !bytes.Equal(want, got) {
			t.Fatalf("local result changed the machine receipt: %s", got)
		}
		for _, width := range []int{20, 44, 80} {
			var b bytes.Buffer
			p := printer{out: &b, width: width, ascii: true}
			p.success(r, options{})
			text := b.String()
			t.Logf("%s %s at %d columns: %d rows", r.Action, r.Target, width, rowsUsed(text, width))
			if width >= 44 && rowsUsed(text, width) > 23 || strings.Contains(text, "stacksmith doctor") || strings.Contains(text, r.ID) ||
				!strings.Contains(text, r.Host) || r.Action != "egress" && !strings.Contains(text, "portainer") ||
				r.Action == "backup" && strings.Contains(text, checksum) {
				t.Fatal(text)
			}
			for _, part := range tc.want {
				if !strings.Contains(text, part) && !strings.Contains(strings.Join(strings.Fields(text), " "), part) {
					t.Fatalf("missing %q in %s", part, text)
				}
			}
			b.Reset()
			p.receipt(r, options{verbose: true})
			switch r.Action {
			case "backup":
				if !strings.Contains(b.String(), "\n"+checksum+"\n") {
					t.Fatal("missing local archive checksum", b.String())
				}
			case "restore", "recover":
				if !strings.Contains(strings.Join(strings.Fields(b.String()), " "), "Target, Snapshot and Checksum") ||
					!strings.Contains(b.String(), "\n"+checksum+"\n") {
					t.Fatal("unclear comparison with independent receipt", b.String())
				}
			}
			b.Reset()
			p.receipt(plain, options{verbose: true})
			if r.Action == "egress" && r.Target == "init" {
				message := strings.Join(strings.Fields(b.String()), " ")
				if !strings.Contains(message, "Iron Proxy files verified") || !strings.Contains(message, "before deploying") ||
					strings.Contains(message, "Created") || strings.Contains(message, "IRON_PROXY_") {
					t.Fatal("remote success must not infer new files or a container identity", b.String())
				}
			}
			if strings.Contains(b.String(), "sudo stacksmith") || strings.Contains(b.String(), dir) || strings.Contains(b.String(), "https://") || strings.Contains(b.String(), checksum) {
				t.Fatal("inferred local details from a machine receipt", b.String())
			}
		}
	}
}
