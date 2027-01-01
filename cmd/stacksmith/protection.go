package main

import (
	"strings"

	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func hasRecoveryOutcome(item control.WorkItem) bool {
	if item.Recovery != nil {
		return true
	}
	switch item.Action {
	case "backup", "restore", "recover":
		return item.StoppedBefore == "" && (item.Status == "uncertain" || item.Status == "failed" || item.Status == "applied")
	}
	return false
}

// Only the authorized, single-task view can supply this evidence. An intact
// archive answers a different question from a final journal receipt.
func (p printer) recoveryEvidence(item control.WorkItem) {
	e := item.Recovery
	if e == nil {
		if hasRecoveryOutcome(item) {
			p.warn("Cannot identify this attempt's files. Check the journal and private records on the original host. Do not replay it.")
		}
		return
	}
	p.raw("")
	switch e.State {
	case recovery.SavedReceipt:
		p.title("Matching backup receipt")
	case recovery.CompleteArchive:
		p.title("Complete plaintext archive")
		p.text("The archive checksum matches VERIFIED.json.")
	case recovery.IncompletePlaintext:
		p.warn("Incomplete staging attempt")
	default:
		p.warn("File outcome unknown")
	}
	if e.Problem != "" {
		p.warn(e.Problem)
	}
	if _, explicit, _ := strings.Cut(item.Target, "@"); e.Snapshot != "" && explicit != e.Snapshot {
		p.text("Snapshot ID")
		p.raw(e.Snapshot)
	}
	if e.Checksum != "" {
		p.text("Archive SHA-256")
		p.raw(e.Checksum)
	}
	if e.Archive != "" {
		p.text("Recorded plaintext path")
		p.raw(e.Archive)
	}
	if e.Receipt != "" {
		switch {
		case e.State == recovery.CompleteArchive:
			p.text("Verification file")
		case e.Archive != "":
			p.text("Expected verification file")
		case e.State == recovery.SavedReceipt:
			p.text("Receipt path for this attempt")
		default:
			p.text("Expected backup receipt")
		}
		p.raw(e.Receipt)
	}
	if item.Status != "applied" {
		if item.Action == "backup" {
			p.warn("The operation remains unresolved. Check the journal and preserve the backup records. Do not replay it.")
			return
		}
		p.warn("The operation remains unresolved. Compare the journal and private files with the independent backup receipt. Do not replay it.")
		p.warn("Do not import or delete files from this attempt.")
		return
	}
	switch e.State {
	case recovery.SavedReceipt:
		p.text("Keep this receipt off-host and the repository password separately. The latest backup may be different.")
	case recovery.CompleteArchive:
		p.text("Compare the app, snapshot and checksum with the independent backup receipt. Stop on any mismatch.")
		p.text("Import only in isolation. Check the restored data and permissions before removing the private plaintext copy.")
	default:
		if item.Action == "backup" {
			p.warn("Do not rely on this backup until you verify its receipt.")
		} else {
			p.warn("Preserve the evidence. Do not import or delete files from this attempt.")
		}
	}
}

func validateProtectionTarget(action, target string, interactive bool) error {
	switch action {
	case "backup", "restore", "recover":
		return recovery.ValidateTarget(action, target, interactive)
	case "egress":
		return egress.ValidateTarget(target)
	}
	return nil
}

// A backup made during upgrade leads back to the service review. Keep
// the independent receipt in view without sending the operator to restore.
func (p printer) backupReceipt(x control.Receipt, verbose, offerRestore bool) {
	f := x.Recovery
	p.title(x.Host + p.sep() + "Backup verified for " + x.Target)
	target := x.Target + "@" + f.Snapshot
	if f.Receipt == "" || recovery.ValidateTarget("restore", target, true) != nil {
		p.text("Save the snapshot receipt off-host. Keep the repository password separately.")
		return
	}
	p.text("Snapshot ID")
	p.raw(f.Snapshot)
	if verbose && f.Checksum != "" {
		p.text("Archive SHA-256")
		p.raw(f.Checksum)
	}
	p.text("Save this receipt off-host. Keep the repository password separately.")
	p.raw(f.Receipt)
	if offerRestore {
		p.next("Preview a restore rehearsal", "sudo", installedCLI, "restore", target, "--plan")
	}
}

// Only the local operation supplies follow-up details. Never guess a path
// from the plan ID or build a command from a remote receipt.
func (p printer) protectionReceipt(x control.Receipt, verbose bool) {
	if x.Status != "applied" {
		return
	}
	f := x.Recovery
	switch x.Action {
	case "backup":
		p.backupReceipt(x, verbose, true)
	case "restore", "recover":
		app, _, _ := strings.Cut(x.Target, "@")
		p.title(x.Host + p.sep() + "Private plaintext archive ready for " + app)
		p.text("Live data is unchanged.")
		if f.Archive != "" {
			p.raw(f.Archive)
			p.text("Compare VERIFIED.json with your independent backup receipt")
			p.raw(f.Receipt)
			p.text("Snapshot ID")
			p.raw(f.Snapshot)
			p.text("Archive SHA-256")
			p.raw(f.Checksum)
		} else {
			p.text("On the staging host, compare VERIFIED.json with your independent backup receipt.")
		}
		if verbose {
			p.text("Match target, snapshot and sha256 to Target, Snapshot and Checksum on the receipt.")
		}
		p.text("Stop on any mismatch. Import only in isolation. Check the restored data and permissions before removing the plaintext copy.")
	case "egress":
		if x.Target == "init" {
			if len(x.Egress.Deployment) == 0 {
				p.title(x.Host + p.sep() + "Iron Proxy files verified")
				p.text("Check the container user and group on that host before deploying. Configure client trust separately.")
				return
			}
			p.title(x.Host + p.sep() + x.Egress.Deployment[0])
			for _, line := range x.Egress.Deployment[1:] {
				p.detail(line)
			}
			return
		}
		if x.Target == "verify" {
			p.title(x.Host + p.sep() + "Both Iron Proxy requests returned the expected status")
			if q := x.Egress.Probe; q.Host != "" {
				p.raw("HTTP 200  https://" + q.Host + q.Allowed)
				p.raw("HTTP 403  https://" + q.Host + q.Denied)
			}
			p.text("The destination can also return 403. Test each client's access and confirm direct connections fail without the proxy.")
		}
	}
}
