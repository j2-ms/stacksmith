package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/j2-ms/stacksmith/internal/adopt"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

// Review the observation on screen. A second connection could return
// different evidence, and a remote hostname is not a selected destination.
func (g *guide) browse(result any, o options, code int) error {
	received := time.Now().UTC()
	for {
		var details string
		switch x := result.(type) {
		case discovery.Snapshot:
			g.p.snapshot(x, o, code)
			if x.OS != "" && x.OS != "linux" {
				return g.done()
			}
			if x.Arch != "" || len(x.Containers) > 0 || len(x.Issues) > 0 || x.Maintenance.Installed {
				details = "Show inventory details"
			}
		case report:
			if o.args[0] == "inspect" {
				g.p.text("Using the inspection received at " + received.Format("15:04:05 UTC") + ".")
			}
			if g.p.findings(x, o) {
				details = "Show all checks"
			}
		case brief:
			g.p.brief(x, o.verbose)
			if len(x.Checks) > 0 {
				details = "Show counts by check"
			}
		case []catalog.Entry:
			return g.browseApps(x, o)
		}
		snapshot, review := result.(discovery.Snapshot)
		if o.verbose {
			details = ""
		}
		if !review && details == "" {
			return g.done()
		}
		g.p.raw("")
		if review {
			if destination := o.destination(); destination != "" {
				g.p.text("r  Review findings for " + destination)
			} else {
				g.p.text("r  Review health and access on this host")
			}
		}
		if details != "" {
			g.p.text("d  " + details)
		}
		for {
			choice, err := g.read("Enter goes back. q quits.")
			if err != nil || choice == "" {
				return err
			}
			if choice == "d" && details != "" {
				o.verbose = true
				break
			}
			if choice == "r" && review {
				findings := discovery.Diagnose(snapshot)
				if (o.args[0] == "status" || o.args[0] == "discover") && o.host == "" && !o.all {
					findings = append(findings, adopt.Drift(snapshot)...)
				}
				result = report{SchemaVersion: 1, Host: snapshot.Host, Findings: findings}
				o.verbose = g.defaults.verbose
				break
			}
			g.diag.warn("Choose a listed option, b to go back or q to quit.")
		}
		g.p.raw("")
	}
}

// Keep the selected ID and checkout together, including for duplicate IDs.
func (g *guide) browseApps(entries []catalog.Entry, o options) error {
	g.p.catalogue(entries, o)
	if len(entries) == 0 {
		return g.done()
	}
	g.p.raw("")
	g.p.text("Enter an app number to see its deployment inputs.")
	for {
		choice, err := g.read("Enter goes back. q quits.")
		if err != nil || choice == "" {
			return err
		}
		i, err := strconv.Atoi(choice)
		if err != nil || i < 1 || i > len(entries) {
			g.diag.warn("Choose a listed app number, b to go back or q to quit.")
			continue
		}
		e := entries[i-1]
		if !validArgument(e.ID) || strings.HasPrefix(e.ID, "-") || !validArgument(e.Root) ||
			!filepath.IsAbs(e.Root) || !slices.Contains(o.roots, e.Root) {
			g.diag.warn("Check the selected application ID and catalogue path.")
			continue
		}
		return g.task([]string{"secrets", "list", e.ID, "--catalog", e.Root})
	}
}
