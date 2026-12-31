package main

import (
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/egress"
	"github.com/j2-ms/stacksmith/internal/recovery"
)

func validateProtectionTarget(action, target string, interactive bool) error {
	switch action {
	case "backup", "restore", "recover":
		return recovery.ValidateTarget(action, target, interactive)
	case "egress":
		return egress.ValidateTarget(target)
	}
	return nil
}

// Only the local operation supplies follow-up details. Never guess a path
// from the plan ID or build a command from a remote receipt.
func (p printer) protectionReceipt(x control.Receipt) {
	if x.Status != "applied" {
		return
	}
	f := x.Recovery
	switch x.Action {
	case "backup":
		target := x.Target + "@" + f.Snapshot
		if f.Receipt == "" || recovery.ValidateTarget("restore", target, true) != nil {
			p.text("Backup verified. Save the snapshot receipt off the backup host and keep the repository password separately.")
			return
		}
		p.title("Backup verified. Snapshot ID")
		p.raw(f.Snapshot)
		p.text("Save this receipt off the host. Keep the repository password separately.")
		p.raw(f.Receipt)
		p.next("Preview an isolated rehearsal of this snapshot", "sudo", installedCLI, "restore", target, "--plan")
	case "restore", "recover":
		p.text("Staged a private plaintext archive. Live data is unchanged.")
		if f.Archive != "" {
			p.raw(f.Archive)
			p.text("Compare this verification file with the independent backup receipt")
			p.raw(f.Receipt)
			p.text("Snapshot ID")
			p.raw(f.Snapshot)
			p.text("Archive SHA-256")
			p.raw(f.Checksum)
		} else {
			p.text("On the staging host compare VERIFIED.json with your independent backup receipt.")
		}
		p.text("Import only in isolation. Verify the restored data and remove the plaintext copy after the rehearsal.")
	case "egress":
		if x.Target == "init" {
			if len(x.Egress.Deployment) == 0 {
				p.text("Check the Iron Proxy files on that host. Deployment and client trust are separate.")
			}
			for _, line := range x.Egress.Deployment {
				p.detail(line)
			}
			return
		}
		if x.Target == "verify" {
			p.text("Both Iron Proxy sample requests returned the expected status.")
			if q := x.Egress.Probe; q.Host != "" {
				p.raw("HTTP 200  https://" + q.Host + q.Allowed)
				p.raw("HTTP 403  https://" + q.Host + q.Denied)
			}
			p.text("The destination can also return 403. Test each client's access and confirm direct connections fail without the proxy.")
		}
	}
}
