package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
)

func (p printer) appHelp(name string) {
	switch name {
	case "catalog", "catalog list", "catalog search", "secrets":
		p.text("Select the folder containing APP/stacksmith.yml, APP/docker-compose.yml and APP/.env.example. Use the lowercase directory name as the app ID.")
		p.text("For a duplicate ID, compare the sources and keep one --catalog path.")
	case "prepare":
		p.text("If the files already pass their checks or the app needs none, an interactive review can finish without a change. Use secrets list APP to see the inputs you still need to supply in Portainer.")
		p.text("For a remote preview, use --plan with --host NAME and the reviewed catalogue path on that Linux host.")
	case "verify":
		p.text("On the Linux Docker host, check the files using the same catalogue you used to prepare them.")
		p.raw(sudoCLI + "verify paperless --catalog /srv/catalogue")
		p.text("If files are missing, check for an existing deployment before preparing anything. Preserve its credentials and volumes.")
	}
}

// Keep the selected checkouts when correcting an ID. Never copy a
// misspelled, unvalidated argument or a remote response into a command.
func (p printer) applicationError(o options, err error) bool {
	cmd, _ := o.localCommand()
	if o.host != "" || o.all || cmd != "catalog" && cmd != "secrets" && cmd != "prepare" && cmd != "verify" {
		return false
	}
	if problem, ok := errors.AsType[*os.PathError](err); ok && errors.Is(err, os.ErrNotExist) && slices.Contains(o.roots, problem.Path) {
		p.text("Catalogue folder not found. Check the path to the reviewed checkout.")
		if safeAbsolutePath(problem.Path) {
			p.raw(problem.Path)
		}
		return true
	}
	switch {
	case errors.Is(err, catalog.ErrPath):
		p.text("Use an absolute path to the catalogue folder. Remove any trailing separator and . or .. components.")
		return true
	case errors.Is(err, catalog.ErrHostRequired) && cmd == "verify" && len(o.args) == 2 && appID.MatchString(o.args[1]):
		p.text("Check managed files on the Linux Docker host. For SSH, use --host NAME and the --catalog path on that host.")
		p.next("From the same reviewed checkout on the Linux host", "sudo", installedCLI, "verify", o.args[1])
		return true
	case errors.Is(err, catalog.ErrInvalidID):
		p.text("Use the exact lowercase app ID from the catalogue.")
	case errors.Is(err, catalog.ErrNotFound):
		p.text("No app with that ID in the selected catalogue sources.")
	case errors.Is(err, catalog.ErrAmbiguous) && len(o.args) > 1 && appID.MatchString(o.args[len(o.args)-1]):
		// Do not repeat an accidental duplicate in the suggested search.
		var roots []string
		for _, root := range o.roots {
			if !slices.Contains(roots, root) {
				roots = append(roots, root)
			}
		}
		if len(roots) != len(o.roots) {
			p.text("A catalogue path is repeated. Pass each source once.")
		} else {
			p.text("More than one source contains this app ID. Compare them and keep one --catalog path.")
		}
		p.next("Find the sources", withRoots(o.command("catalog", "search", o.args[len(o.args)-1]), roots)...)
		return true
	default:
		return false
	}
	// The ID can fail before any supplied path has been validated.
	for _, root := range o.roots {
		if !safeAbsolutePath(root) {
			p.text("Choose an absolute path to a reviewed catalogue checkout.")
			return true
		}
	}
	p.next("Check the available app IDs", withRoots(o.command("catalog", "list"), o.roots)...)
	return true
}

func (p printer) catalogue(entries []catalog.Entry, o options, query string) {
	title := fmt.Sprintf("%d apps", len(entries))
	if len(entries) == 1 {
		title = "1 app"
	}
	if query != "" {
		title += p.sep() + query
	}
	p.title(title)
	if len(entries) == 0 {
		p.emptyCatalogue(o, query)
		return
	}
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.ID]++
	}
	remote := o.host != "" || o.all
	for i, e := range entries {
		line := e.ID + p.sep() + e.Name + p.sep() + e.Access
		if p.guided {
			line = fmt.Sprintf("%d  %s", i+1, line)
		}
		p.text(line)
		if counts[e.ID] > 1 || o.verbose || len(o.roots) > 1 {
			p.raw(e.Root)
		}
		if !p.guided && counts[e.ID] > 1 && !remote {
			p.command("stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
		}
	}
	if p.guided {
		if query != "" {
			p.text("Type * for all apps.")
		}
		return
	}
	if len(counts) != len(entries) {
		p.text("Duplicate app IDs. Select one reviewed source with --catalog.")
	} else if remote {
		p.text("Use secrets list APP with the same host and catalogue to see the inputs.")
	} else {
		e := entries[0]
		label := "See the inputs for " + e.ID
		if len(entries) > 1 {
			label = "Example for " + e.ID + ". Choose any listed app ID."
		}
		p.next(label, "stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
	}
}

func (p printer) emptyCatalogue(o options, query string) {
	if query != "" {
		p.text("No matching apps. Search again or type * for all apps.")
		return
	}
	if len(o.args) == 3 && o.args[1] == "search" {
		p.text("No matching apps. Try another name, ID or requirement.")
		if o.host == "" || safeInventoryPath(o.inventory) {
			p.next("List all apps in the same catalogue", withRoots(o.command("catalog", "list"), o.roots)...)
		}
		return
	}
	p.text("No matching apps. Use a separate catalogue checkout containing APP/stacksmith.yml.")
	roots := o.roots
	if len(roots) == 0 && o.host == "" && !o.all {
		if cwd, err := os.Getwd(); err == nil {
			roots = []string{cwd}
		}
	}
	if len(roots) > 0 {
		p.text("Checked here")
		for _, root := range roots {
			p.raw(root)
		}
	}
	if p.guided {
		p.text("Type * to reload. To change folders, finish and run catalog again.")
	}
}

func (p printer) preparation(x catalog.Preparation, o options) {
	p.title(x.Entry.Name + p.sep() + x.Entry.Access)
	switch x.FileStatus {
	case catalog.FilesNone:
		p.text("No managed files declared. Skip file preparation.")
	case catalog.FilesProposed:
		p.text("Catalogue only. Host files unchecked.")
	case catalog.FilesVerified:
		p.text("Managed files verified.")
	default:
		p.warn("File checks unconfirmed.")
	}
	p.text("Source and Compose file")
	p.raw(x.Entry.Root)
	p.raw(x.Entry.ComposePath)
	if len(x.Entry.Requires) > 0 {
		p.text("Needs " + strings.Join(x.Entry.Requires, ", "))
	}
	p.text("Catalogue backup method" + p.sep() + x.Entry.Backup)
	p.operatorInputs(x.Inputs)
	if len(x.Secrets) > 0 {
		p.text("Generated secret names")
		p.text(strings.Join(x.Secrets, ", "))
	}
	if len(x.DirectoryVariables) > 0 {
		p.text("Directory variables")
		for _, d := range x.DirectoryVariables {
			p.text(fmt.Sprintf("%s%sowner %d:%d (0700)", d.Variable, p.sep(), d.UID, d.GID))
			p.raw(d.Path)
		}
	} else if len(x.Directories) > 0 {
		p.text("Directory paths. This CLI did not report variable names or owners.")
		for _, target := range x.Directories {
			p.raw(target)
		}
	}
	if x.Handoff != "" {
		if x.FileStatus == catalog.FilesVerified {
			p.text("Verified private handoff (0600)")
		} else {
			p.text("Proposed private handoff (0600)")
		}
		p.raw(x.Handoff)
	}
	if len(x.Secrets)+len(x.Inputs)+len(x.Directories) == 0 {
		p.text("No variables declared. Check the application guide.")
	}
	p.text("Deployment and runtime health unchecked.")
	switch x.FileStatus {
	case catalog.FilesNone, catalog.FilesVerified:
		p.portainerInputs(x)
	case catalog.FilesProposed:
		if p.guided {
			return // The catalogue offers the next step in place.
		}
		p.text("Prepare files only for a new app. Keep existing credentials and volumes when migrating. Portainer deploys the app.")
		switch {
		case o.host != "" || o.all:
			p.text("Review file preparation on that Linux host with the same catalogue.")
		case runtime.GOOS == "linux":
			p.next("Preview file preparation", "sudo", installedCLI, "prepare", x.Entry.ID, "--catalog", x.Entry.Root, "--plan")
		default:
			p.next("From the same reviewed checkout on the Linux Docker host", "sudo", installedCLI, "prepare", x.Entry.ID, "--plan")
		}
	}
}

func (p printer) operatorInputs(names []string) {
	if len(names) > 0 {
		p.text("Operator inputs (values unchecked)")
		p.text(strings.Join(names, ", "))
	}
}

func (p printer) portainerInputs(app catalog.Preparation) {
	switch {
	case app.Handoff != "" && len(app.Inputs) > 0:
		p.text("For a new app, load secrets.env privately in Portainer and add the operator inputs.")
	case app.Handoff != "":
		p.text("For a new app, load secrets.env privately in Portainer.")
	case len(app.Inputs) > 0:
		p.text("Supply the operator inputs privately in Portainer.")
	default:
		p.text("Portainer handles deployment.")
	}
}

func (p printer) prepared(x control.Receipt, o options) {
	// The reviewed app is local context only. Remote and older receipts
	// contain no catalogue path and cannot attest to a particular layout.
	roots := x.Catalogs
	app := x.Application
	if app != nil && app.Entry.ID == x.Target && slices.Contains(roots, app.Entry.Root) {
		roots = []string{app.Entry.Root}
		switch app.FileStatus {
		case catalog.FilesNone:
			p.text("No managed files declared.")
			roots = nil
		case catalog.FilesVerified:
			p.text("Verified the existing private files. Nothing replaced.")
		case catalog.FilesMissing:
			p.text("Created and verified the private files.")
		}
		if app.Handoff != "" {
			p.raw(app.Handoff)
		}
		p.operatorInputs(app.Inputs)
		p.portainerInputs(*app)
	} else if len(roots) == 0 {
		p.text("Use the reviewed catalogue to check any managed files on that host.")
	}
	p.text("Deployment and runtime health unchecked.")
	if len(roots) > 0 && o.host == "" && !o.all {
		p.next("To check the files again", withRoots([]string{"sudo", installedCLI, "verify", x.Target}, roots)...)
	}
}
