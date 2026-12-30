package main

import (
	"errors"
	"fmt"
	"runtime"
	"slices"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/plan"
)

// Search the displayed snapshot. Only a deliberate reload reads the list
// again. A chosen row always keeps its own checkout, ID and file digest.
func (g *guide) browseApps(entries []catalog.Entry, o options) error {
	query, previous := "", 0
	for {
		filtered := catalog.Filter(entries, query)
		rows := make([]string, len(filtered))
		for i, e := range filtered {
			row := clean(e.ID) + g.p.sep() + clean(e.Name) + g.p.sep() + clean(e.Access)
			if len(o.roots) > 1 || o.verbose {
				row += "\n" + clean(e.Root)
			}
			rows[i] = row
		}
		label := fmt.Sprintf("%d apps", len(rows))
		if query != "" {
			label += g.p.sep() + query
		}
		header := func(p printer) { p.title(label) }
		var key string
		var err error
		i := -1
		if len(rows) == 0 {
			header(g.p)
			g.p.text("No matching apps. Check the source or search again.")
			key, err = g.read("s search. r reload. Enter back. q quit.")
			if key == "" && err == nil {
				err = back
			}
		} else {
			i, key, err = g.chooseList(header, rows, "Number for inputs. s search. r reload.", func(s string) bool { return s == "s" || s == "r" }, previous)
		}
		if errors.Is(err, back) {
			if query != "" {
				query, previous = "", 0
				continue
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch key {
		case "s":
			next, err := g.read("App name, ID or requirement. Enter shows all.")
			if errors.Is(err, back) {
				continue
			}
			if err != nil {
				return err
			}
			query, previous = next, 0
			continue
		case "r":
			fresh, _, err := g.run(g.ctx, o)
			if err != nil {
				g.diag.warn("Cannot reload the selected catalogue. Check the original path. The previous list is unchanged.")
				continue
			}
			list, ok := fresh.([]catalog.Entry)
			if !ok {
				return catalog.ErrChanged
			}
			entries, previous = list, 0
			continue
		}
		if i < 0 {
			g.diag.warn("Choose s, r or Enter.")
			continue
		}
		previous = i
		e := filtered[i]
		if !appID.MatchString(e.ID) || !safeAbsolutePath(e.Root) || !slices.Contains(o.roots, e.Root) || !plan.ValidID.MatchString(e.Digest) {
			g.diag.warn("Check the selected application ID and catalogue path.")
			continue
		}
		if err := g.appInputs(e); err != nil && !errors.Is(err, back) {
			if errors.Is(err, catalog.ErrChanged) {
				g.diag.warn(err.Error())
				continue
			}
			return err
		}
	}
}

func (g *guide) appInputs(selected catalog.Entry) error {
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
	action, err := g.pageAction(func(p printer) {
		p.preparation(info)
		if canPrepare {
			p.text("For new apps only. Portainer deploys the app separately. Keep existing credentials and volumes when migrating.")
		}
	}, func(p printer) {
		if canPrepare {
			p.text("f reviews private files for " + selected.ID + ".")
		}
	}, func(key string) bool { return key == "f" && canPrepare })
	if err != nil || action == "" {
		return err
	}
	// Recheck before requesting access. Check again while planning as
	// administrator, then let the saved plan protect apply as usual.
	check, err := catalog.Describe(o.roots, selected.ID, catalog.ServiceBase)
	if err != nil || check.Entry.Digest != selected.Digest {
		return catalog.ErrChanged
	}
	next := *g
	next.binding = selected.Digest
	return next.task([]string{"prepare", selected.ID, "--catalog", selected.Root})
}
