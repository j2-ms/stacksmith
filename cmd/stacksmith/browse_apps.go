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
	query, showList := "", true
	for {
		filtered := catalog.Filter(entries, query)
		chooseFolder := len(entries) == 0 && len(g.defaults.roots) == 0
		prompt := "App number or search term. Enter finishes."
		if showList {
			g.p.catalogue(filtered, o, query)
		} else {
			g.p.text("Same list. Type * to reload all apps.")
		}
		if chooseFolder {
			prompt = "Absolute catalogue path or * to reload. Enter finishes."
		} else if len(filtered) == 0 {
			prompt = "Search or type * to reload. Enter finishes."
		}
		showList = true
		answer, err := g.readLine(prompt)
		if err != nil || answer == "" {
			return err
		}
		index, err := strconv.Atoi(answer)
		if err != nil || len(filtered) == 0 {
			next := o
			if chooseFolder && answer != "*" {
				if !safeAbsolutePath(answer) {
					g.diag.warn("Try again with an absolute catalogue path.")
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
			if chooseFolder || query == "*" {
				query = ""
			}
			continue
		}
		if index < 1 || index > len(filtered) {
			g.diag.warn("Choose a listed number or search again.")
			showList = false
			continue
		}
		e := filtered[index-1]
		if !appID.MatchString(e.ID) || !safeAbsolutePath(e.Root) || !slices.Contains(o.roots, e.Root) || !plan.ValidID.MatchString(e.Digest) {
			g.diag.warn("Check the selected application ID and catalogue path.")
			continue
		}
		switch err := g.appInputs(e, index); {
		case err == nil:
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

func (g *guide) appInputs(selected catalog.Entry, index int) error {
	o := options{args: []string{"secrets", "list", selected.ID}, roots: []string{selected.Root}, verbose: g.defaults.verbose}
	x, _, err := g.run(g.ctx, o)
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	info, ok := x.(catalog.Preparation)
	if err != nil || !ok || info.Entry.ID != selected.ID || info.Entry.Root != selected.Root || info.Entry.Digest != selected.Digest {
		return catalog.ErrChanged
	}
	canPrepare := !g.workstation && runtime.GOOS == "linux" && info.FileStatus == catalog.FilesProposed
	g.p.title(appLabel(selected, index))
	g.p.preparation(info, o)
	if !canPrepare {
		if info.FileStatus == catalog.FilesProposed {
			g.p.text("On the Linux Docker host, use stacksmith resume for saved work or review preparation for a new app. Portainer deploys it separately.")
		}
		return nil
	}
	yes, err := g.confirm(cli.Question{
		Review:  cli.Section{Text: []string{"For new apps only. Portainer deploys the app separately. For an existing app, keep its credentials and volumes and check stacksmith resume."}},
		Prompt:  "Review file preparation?",
		OnEnter: "keep browsing",
	})
	if err != nil {
		return err
	}
	if !yes {
		return back
	}
	// Recheck before requesting access. Check again while planning as
	// administrator, then let the saved plan protect apply as usual.
	check, err := catalog.Describe(o.roots, selected.ID, catalog.ServiceBase)
	if err != nil || check.Entry.Digest != selected.Digest {
		return catalog.ErrChanged
	}
	next := *g
	next.binding = selected.Digest
	if err := next.task([]string{"prepare", selected.ID, "--catalog", selected.Root}); err != nil {
		return err
	}
	return quit
}
