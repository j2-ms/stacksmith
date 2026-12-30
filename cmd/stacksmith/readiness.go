package main

import (
	"fmt"

	"github.com/j2-ms/stacksmith/internal/base"
)

func (p printer) readiness(r base.Readiness, verbose bool) {
	counts := map[string]int{}
	for _, check := range r.Checks {
		counts[check.Status]++
	}
	p.title(r.Host + p.sep() + "Server readiness")
	p.text(fmt.Sprintf("%d blocked, %d unchecked, %d clear", counts["blocked"], counts["unchecked"], counts["clear"]))
	for _, status := range []string{"blocked", "unchecked", "clear"} {
		if status == "clear" && !verbose {
			continue
		}
		for _, check := range r.Checks {
			if check.Status != status {
				continue
			}
			if status == "clear" {
				p.text("Clear" + p.sep() + check.Resource)
				continue
			}
			p.raw("")
			p.warn(status + p.sep() + check.Resource)
			p.text(check.Message)
		}
	}
	p.raw("")
	clear := r.Err() == nil
	if clear {
		p.text("Local checks passed. Reserved Docker names are available. Traefik can bind TCP 80, 443 and 8082 on the required addresses.")
		p.text("No resources reserved. Use " + r.Address + " for management DNS.")
	} else {
		p.text("Preserve existing resources. Resolve the findings before setup.")
	}
	p.text("No plan saved. No services started.")
	if clear {
		p.next("Once DNS resolves here, review missing inputs", "sudo", installedCLI, "init", "server", "--setup")
	}
}
