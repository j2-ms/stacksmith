package main

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Keep the checkout and digest from the chosen row. A new search reads
// the sources again. Inspecting an entry never redirects to another source.
func (g *guide) browseApps(entries []catalog.Entry, o options) error {
	query, showList := "", true
	for {
		filtered := catalog.Filter(entries, query)
		if showList {
			g.p.appChoices(filtered, query, o)
		} else {
			g.p.text("Same list. Type * for all apps.")
		}
		showList = true
		answer, err := g.readLine("App number or search term. Enter finishes.")
		if err != nil || answer == "" {
			return err
		}
		index, err := strconv.Atoi(answer)
		if err != nil {
			result, _, err := g.run(g.ctx, o)
			if err != nil {
				g.diag.warn("Cannot reload the selected catalogue. Check the original path. The previous list is unchanged.")
				continue
			}
			fresh, ok := result.([]catalog.Entry)
			if !ok {
				return catalog.ErrChanged
			}
			entries, query = fresh, answer
			if query == "*" {
				query = ""
			}
			continue
		}
		if index < 1 || index > len(filtered) {
			g.diag.warn("Choose a listed number or search again.")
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
			g.diag.warn(err.Error())
		default:
			return err
		}
	}
}

func (p printer) appChoices(filtered []catalog.Entry, query string, o options) {
	label := fmt.Sprintf("%d apps", len(filtered))
	if query != "" {
		label += p.sep() + query
	}
	p.title(label)
	for i, e := range filtered {
		p.text(fmt.Sprintf("%d  %s", i+1, e.ID) + p.sep() + e.Name + p.sep() + e.Access)
		if len(o.roots) > 1 || o.verbose {
			p.raw(e.Root)
		}
	}
	if len(filtered) == 0 {
		p.text("No matching apps. Check the source or search again.")
	}
	if query != "" {
		p.text("Type * for all apps.")
	}
}

func (g *guide) appInputs(selected catalog.Entry, index int) error {
	o := options{args: []string{"secrets", "list", selected.ID}, roots: []string{selected.Root}}
	x, _, err := g.run(g.ctx, o)
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	info, ok := x.(catalog.Preparation)
	if err != nil || !ok || info.Entry.ID != selected.ID || info.Entry.Root != selected.Root || info.Entry.Digest != selected.Digest {
		return catalog.ErrChanged
	}
	canPrepare := !g.workstation && runtime.GOOS == "linux" && info.FileStatus == catalog.FilesProposed
	g.p.title(fmt.Sprintf("%d  %s", index, selected.ID))
	g.p.preparation(info)
	if !canPrepare {
		return nil
	}
	g.p.text("For new apps only. Portainer deploys the app separately. Keep existing credentials and volumes when migrating.")
	for {
		var prompt bytes.Buffer
		p := g.p
		p.out = &prompt
		p.title("Review file preparation? [y/N]")
		answer, err := g.readDecision(&prompt)
		if err != nil {
			return err
		}
		switch strings.ToLower(answer) {
		case "", "n", "no":
			return back
		case "y", "yes":
		default:
			g.diag.warn("Type y to review or press Enter to keep browsing.")
			continue
		}
		break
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
