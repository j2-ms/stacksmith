package main

import (
	"errors"
	"runtime"
	"slices"
	"strconv"

	"github.com/j2-ms/cli"
	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Keep the checkout and digest from the chosen row. A new search reads
// the sources again. Inspecting an entry never redirects to another source.
func (g *guide) browseApps(entries []catalog.Entry, o options) error {
	// Number and open the very same rows, including after a search or *.
	entries, o = g.p.catalogueSources(entries, o)
	query, showList := "", true
	returnShown := false
	var opened *catalog.Entry
	for {
		filtered := catalog.Filter(entries, query)
		// An explicit new path can replace an empty single checkout.
		// Never drop one of several sources or switch a listed selection.
		chooseFolder := len(entries) == 0 && len(o.roots) <= 1
		prompt := "App number or search term. Enter finishes."
		if showList {
			g.p.catalogue(filtered, o, query)
		} else {
			prompt = "Same list. App number or search term. * reloads all. Enter finishes."
		}
		if chooseFolder {
			prompt = "Absolute catalogue path or * to reload. Enter finishes."
		} else if len(entries) == 0 {
			prompt = "Type * to reload. To change --catalog paths, press Enter and run again."
		} else if len(filtered) == 0 {
			prompt = "Search or type * to reload. Enter finishes."
		}
		if opened != nil {
			prompt = "Same list. Number or search. ? for file comparison and Linux checks. * reloads all. Enter finishes."
		}
		showList = true
		answer, err := g.readLine(prompt)
		if err != nil || answer == "" {
			return err
		}
		if answer == "?" && opened != nil {
			// Keep the selected inputs on screen with the comparison. The
			// existing-app warning is already beside the selected entry.
			g.p.fileFingerprint(*opened)
			g.p.linuxFileChecks(opened.ID)
			opened, showList = nil, false
			continue
		}
		index, err := strconv.Atoi(answer)
		if err == nil && len(filtered) != 0 && (index < 1 || index > len(filtered)) {
			g.diag.warn("Choose a listed number or search again.")
			showList = false
			continue
		}
		// Only a new search or a listed number replaces the open app.
		opened = nil
		if len(entries) == 0 && !chooseFolder && answer != "*" {
			g.diag.warn("Use * or Enter.")
			showList = false
			continue
		}
		if err != nil || len(filtered) == 0 {
			next := o
			if chooseFolder && answer != "*" {
				showList = false
				if !safeAbsolutePath(answer) {
					g.diag.warn("Use an absolute catalogue path.")
					continue
				}
				next.roots = []string{answer}
			}
			result, _, err := g.run(g.ctx, next)
			if err != nil {
				if g.ctx.Err() != nil {
					return g.ctx.Err()
				}
				if chooseFolder && g.diag.applicationError(next, err) {
					continue
				}
				g.diag.warn("Cannot reload the selected catalogue. Check the original path. The previous list is unchanged.")
				continue
			}
			fresh, ok := result.([]catalog.Entry)
			if !ok {
				return catalog.ErrChanged
			}
			o, entries, query = next, fresh, answer
			returnShown = false
			showList = true
			if chooseFolder || len(entries) == 0 || query == "*" {
				query = ""
			}
			continue
		}
		e := filtered[index-1]
		if !appID.MatchString(e.ID) || !safeAbsolutePath(e.Root) || !slices.Contains(o.roots, e.Root) || !plan.ValidID.MatchString(e.Digest) {
			g.diag.warn("Check the selected application ID and catalogue path.")
			continue
		}
		checks, err := g.appInputs(e, index, &returnShown)
		switch {
		case err == nil:
			if checks {
				opened = &e
			}
			// Leave the input names in view. Another number still refers to
			// the same rows. Only a new search reloads the catalogue.
			showList = false
		case errors.Is(err, back):
			continue
		case errors.Is(err, catalog.ErrChanged):
			g.diag.warn("The selected app or catalogue changed or disappeared. Search again or type * to reload before choosing.")
		default:
			return err
		}
	}
}

// appInputs offers optional Linux instructions after a workstation read.
func (g *guide) appInputs(selected catalog.Entry, index int, returnShown *bool) (bool, error) {
	o := options{args: []string{"secrets", "list", selected.ID}, roots: []string{selected.Root}, verbose: g.defaults.verbose}
	x, _, err := g.run(g.ctx, o)
	if g.ctx.Err() != nil {
		return false, g.ctx.Err()
	}
	info, ok := x.(catalog.Preparation)
	if err != nil || !ok || info.Entry.ID != selected.ID || info.Entry.Root != selected.Root || info.Entry.Digest != selected.Digest {
		return false, catalog.ErrChanged
	}
	canPrepare := !g.workstation && runtime.GOOS == "linux" && info.FileStatus == catalog.FilesProposed
	g.p.title(appLabel(selected, index))
	if !canPrepare && info.FileStatus == catalog.FilesProposed {
		g.p.text("Keep existing credentials and volumes.")
		if !*returnShown {
			g.p.appReturnHelp()
			*returnShown = true
		}
	}
	g.p.preparation(info, o)
	if !canPrepare {
		if info.FileStatus != catalog.FilesProposed {
			return false, nil
		}
		if o.verbose {
			g.p.linuxFileChecks(selected.ID)
			return false, nil
		}
		return true, nil
	}
	g.p.text("Keep existing credentials and volumes. Check existing files")
	g.p.command("sudo", installedCLI, "verify", selected.ID, "--catalog", selected.Root)
	if !*returnShown {
		g.p.text("For saved work")
		g.p.raw("stacksmith resume")
		*returnShown = true
	}
	yes, err := g.confirm(cli.Question{
		Review:  cli.Section{Text: []string{"For new apps only. Portainer deploys the app separately."}},
		Prompt:  "Review file preparation?",
		OnEnter: "keep browsing",
	})
	if err != nil {
		return false, err
	}
	if !yes {
		// Leave the inputs and existing-file check in view. Only an
		// explicit Back asks to redisplay the whole list.
		return false, nil
	}
	// Recheck before requesting access. Check again while planning as
	// administrator, then let the saved plan protect apply as usual.
	check, err := catalog.Describe(o.roots, selected.ID, catalog.ServiceBase)
	if err != nil || check.Entry.Digest != selected.Digest {
		return false, catalog.ErrChanged
	}
	next := *g
	next.binding = selected.Digest
	if err := next.task([]string{"prepare", selected.ID, "--catalog", selected.Root}); err != nil {
		return false, err
	}
	return false, quit
}
