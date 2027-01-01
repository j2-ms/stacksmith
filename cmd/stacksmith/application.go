package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/control"
	"github.com/j2-ms/stacksmith/internal/plan"
)

const missingAppFiles = "Missing files can mean the app was deployed another way. Keep its credentials and volumes."

func (p printer) appReturnHelp() {
	p.text("For earlier work on the original Linux host")
	p.raw("stacksmith resume")
	p.text("To inspect a record, type view NUMBER.")
}

func (p printer) appHelp(name string) {
	switch name {
	case "catalog", "catalog list", "catalog search", "secrets":
		p.text("Select the folder containing APP/stacksmith.yml, APP/docker-compose.yml and APP/.env.example. The lowercase folder name is the app ID.")
		p.text("If an ID appears twice, choose one --catalog path.")
		if name == "secrets" {
			p.appReturnHelp()
		}
	case "prepare":
		p.text("If files pass their checks or the app needs none, the interactive check ends there. Use secrets list APP to find remaining inputs.")
		p.text("For a remote preview, add --host NAME and use that host's --catalog path.")
		p.appReturnHelp()
	case "verify":
		p.text("For example, with an explicit catalogue path")
		p.raw(sudoCLI + "verify paperless --catalog /srv/catalogue")
		p.appReturnHelp()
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
		if args := o.localCatalogueExample(); len(args) != 0 {
			p.text("Use an absolute catalogue path")
			p.command(args...)
			return true
		}
		p.text("Use an absolute path to the catalogue folder. Remove any trailing separator and . or .. components.")
		return true
	case errors.Is(err, catalog.ErrHostRequired) && cmd == "verify" && len(o.args) == 2 && appID.MatchString(o.args[1]):
		p.text("Check managed files on the Linux Docker host. For SSH, use --host NAME and the --catalog path on that host.")
		p.next("From the same reviewed checkout on the Linux host", "sudo", installedCLI, "verify", o.args[1])
		return true
	case errors.Is(err, catalog.ErrInvalidID):
		p.text("Use the exact lowercase app ID from the catalogue.")
	case errors.Is(err, catalog.ErrNotFound):
		if cmd == "secrets" && p.suggestCatalogueParent(o) {
			return true
		}
		p.text("No app with that ID in the selected catalogues.")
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
			p.text("Several catalogues list this app ID. Choose one --catalog path.")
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

// A correction is a local, read-only example. Never resolve .. across a
// symlink or substitute a workstation path in a privileged or remote task.
func (o options) localCatalogueExample() []string {
	if o.host != "" || o.all || len(o.roots) == 0 || len(o.args) < 2 {
		return nil
	}
	switch o.args[0] {
	case "catalog":
		if !(o.args[1] == "list" && len(o.args) == 2 ||
			o.args[1] == "search" && len(o.args) == 3 && validArgument(o.args[2]) && !strings.Contains(o.args[2], "://")) {
			return nil
		}
	case "secrets":
		if len(o.args) != 3 || o.args[1] != "list" || !appID.MatchString(o.args[2]) {
			return nil
		}
	default:
		return nil
	}
	roots := slices.Clone(o.roots)
	for i, root := range roots {
		if !safeAbsolutePath(root) {
			if !validArgument(root) || !filepath.IsLocal(root) || slices.Contains(strings.Split(filepath.ToSlash(root), "/"), "..") {
				return nil
			}
			absolute, err := filepath.Abs(root)
			if err != nil || !safeAbsolutePath(absolute) || catalog.CheckCheckout(absolute) != nil {
				return nil
			}
			roots[i] = absolute
		}
	}
	args := withRoots(o.command(o.args...), roots)
	if o.verbose {
		args = append(args, "--verbose")
	}
	if o.ascii {
		args = append(args, "--ascii")
	}
	return args
}

func (o options) selectedCatalogues() []string {
	if len(o.roots) == 0 && o.host == "" && !o.all {
		if cwd, err := os.Getwd(); err == nil {
			return []string{cwd}
		}
	}
	return o.roots
}

// A user can point at the app itself. Check only the selected folder,
// never search its parent or change the checkout without a new selection.
func (p printer) suggestCatalogueParent(o options) bool {
	roots := o.selectedCatalogues()
	if o.host != "" || o.all || len(roots) != 1 {
		return false
	}
	root := roots[0]
	if !safeAbsolutePath(root) || !appID.MatchString(filepath.Base(root)) {
		return false
	}
	file, err := os.Lstat(filepath.Join(root, "stacksmith.yml"))
	if err != nil || !file.Mode().IsRegular() {
		return false
	}
	o.roots = []string{filepath.Dir(root)}
	args := o.localCatalogueExample()
	if len(args) == 0 {
		return false
	}
	p.text("This looks like one app. If its parent is the reviewed catalogue, use")
	if p.guided {
		p.raw(o.roots[0])
	} else {
		p.command(args...)
	}
	return true
}

func appLabel(e catalog.Entry, number int) string {
	label := e.ID
	if number != 0 {
		label = fmt.Sprintf("%d %s", number, label)
	}
	if e.Name != "" && !strings.EqualFold(e.Name, e.ID) {
		label += " - " + e.Name
	}
	if e.Access != "" {
		label += " (" + e.Access + ")"
	}
	return label
}

func (p printer) catalogue(entries []catalog.Entry, o options, query string) {
	if len(entries) == 0 {
		p.emptyCatalogue(o, query)
		return
	}
	title := fmt.Sprintf("%d apps", len(entries))
	if len(entries) == 1 {
		title = "1 app"
	}
	if query != "" {
		title += p.sep() + query
	}
	p.title(title)
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.ID]++
	}
	remote := o.host != "" || o.all
	// A local single-source listing needs its path only once. For a single
	// non-interactive result the suggested command already includes it.
	if o.verbose && len(o.roots) <= 1 && !remote && (p.guided || len(entries) > 1) {
		p.raw(entries[0].Root)
	}
	for i, e := range entries {
		number := 0
		if p.guided {
			number = i + 1
		}
		p.text(appLabel(e, number))
		if !p.guided && counts[e.ID] > 1 && !remote {
			p.command("stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
		} else if counts[e.ID] > 1 || len(o.roots) > 1 || o.verbose && remote {
			p.raw(e.Root)
		}
	}
	if p.guided {
		if query != "" {
			p.text("Type * for all apps.")
		}
		return
	}
	if len(counts) != len(entries) {
		p.text("For duplicate app IDs, choose one --catalog path.")
	} else if remote {
		p.text("Use secrets list APP with the same host and catalogue to see the inputs.")
	} else {
		e := entries[0]
		label := "See the input names without values"
		if len(entries) > 1 {
			label = "Use an app ID to see input names without values. For example"
		}
		p.next(label, "stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
	}
}

func (p printer) emptyCatalogue(o options, query string) {
	if query != "" {
		p.text("No matching apps.")
		return
	}
	if p.suggestCatalogueParent(o) {
		return
	}
	if len(o.args) == 3 && o.args[1] == "search" {
		p.text("No matching apps. Try another name, ID or requirement.")
		if o.host == "" || safeInventoryPath(o.inventory) {
			p.next("List all apps in the same catalogue", withRoots(o.command("catalog", "list"), o.roots)...)
		}
		return
	}
	if p.guided {
		p.text("No matching apps. Look for APP/stacksmith.yml.")
	} else {
		p.text("Choose the folder containing APP/stacksmith.yml.")
	}
	if roots := o.selectedCatalogues(); len(roots) > 0 {
		p.text("Checked")
		for _, root := range roots {
			p.raw(root)
		}
	}
}

func (p printer) preparation(x catalog.Preparation, o options) {
	if !p.guided {
		p.title(appLabel(x.Entry, 0))
	}
	switch x.FileStatus {
	case catalog.FilesNone:
		p.text("No managed files declared.")
	case catalog.FilesProposed:
		p.text("Catalogue only. Host files, deployment and runtime health unchecked.")
		if !p.guided && o.verbose && o.host == "" && !o.all {
			p.existingApp()
		}
	case catalog.FilesVerified:
		p.text("Files and permissions verified.")
	default:
		p.warn("File checks unconfirmed.")
	}
	p.text("Source and Compose file")
	p.raw(x.Entry.Root)
	p.raw(x.Entry.ComposePath)
	if len(x.Entry.Requires) > 0 {
		requires := slices.Clone(x.Entry.Requires)
		for i, name := range requires {
			if name == "private-https" {
				requires[i] = "private HTTPS"
			}
		}
		p.text("Needs " + strings.Join(requires, ", "))
	}
	if o.verbose && x.Entry.Backup != "" {
		p.field("Backup method", x.Entry.Backup)
	}
	p.operatorInputs(x.Inputs)
	if o.verbose && len(x.Inputs) > 0 {
		p.text("Check .env.example and the app guide.")
	}
	if len(x.Secrets) > 0 {
		if x.FileStatus == catalog.FilesVerified {
			p.field("Generated secrets", strings.Join(x.Secrets, ", "))
		} else {
			p.field("Stacksmith generates", strings.Join(x.Secrets, ", "))
		}
	}
	if len(x.DirectoryVariables) > 0 {
		for _, d := range x.DirectoryVariables {
			p.text(fmt.Sprintf("%s%sowner %d:%d (0700)", d.Variable, p.sep(), d.UID, d.GID))
			p.raw(d.Path)
		}
	} else if len(x.Directories) > 0 {
		p.text("The installed CLI omitted directory variables and owners.")
		for _, target := range x.Directories {
			p.raw(target)
		}
	}
	if x.Handoff != "" && (o.verbose || x.FileStatus == catalog.FilesVerified) {
		if x.FileStatus == catalog.FilesVerified {
			p.text("Verified private settings file (0600)")
		} else {
			p.text("Proposed private settings file (0600)")
		}
		p.raw(x.Handoff)
	}
	if len(x.Secrets)+len(x.Inputs)+len(x.Directories) == 0 {
		p.text("No variables declared. Check the app guide.")
	}
	if o.verbose {
		p.fileFingerprint(x.Entry)
	}
	if x.FileStatus != catalog.FilesProposed {
		p.text("Deployment and runtime health unchecked.")
	}
	switch x.FileStatus {
	case catalog.FilesNone, catalog.FilesVerified:
		p.portainerInputs(x)
	case catalog.FilesProposed:
		if p.guided {
			return // The catalogue offers the next step in place.
		}
		switch {
		case o.host != "" || o.all:
			p.text(missingAppFiles)
			p.text("On that host, use resume for saved work or verify APP to check existing files. For a new app, use prepare APP --plan with the same catalogue.")
		case !o.verbose:
			p.text("Existing app? Keep its credentials and volumes. Check stacksmith resume on the original host.")
			p.text("Add --verbose for file comparison and preparation steps.")
		case runtime.GOOS == "linux":
			p.text("Missing files can mean another deployment.")
			p.next("Check existing files", "sudo", installedCLI, "verify", x.Entry.ID, "--catalog", x.Entry.Root)
			p.next("Preview files for a new app", "sudo", installedCLI, "prepare", x.Entry.ID, "--catalog", x.Entry.Root, "--plan")
		default:
			p.linuxFileChecks(x.Entry.ID)
		}
	}
}

func (p printer) operatorInputs(names []string) {
	if len(names) > 0 {
		p.field("Supply privately in Portainer", strings.Join(names, ", "))
	}
}

func (p printer) fileFingerprint(e catalog.Entry) {
	if plan.ValidID.MatchString(e.Digest) {
		p.text("App file fingerprint for " + e.ID)
		p.raw(e.Digest)
	}
}

func (p printer) existingApp() {
	p.text("Keep existing credentials and volumes.")
	p.appReturnHelp()
}

func (p printer) linuxFileChecks(id string) {
	p.heading("On the Linux Docker host")
	p.text("Compare inputs and fingerprint in the same reviewed checkout. Stop if they differ.")
	p.linuxExample(false, "secrets", "list", id, "--verbose")
	p.text("Check existing files")
	p.linuxExample(true, "verify", id)
	p.text("Missing files can mean another deployment.")
	p.text("Preview files for a new app")
	p.linuxExample(true, "prepare", id, "--plan")
}

func (p printer) portainerInputs(app catalog.Preparation) {
	switch {
	case app.Handoff != "":
		p.text("For a new app, load secrets.env privately through Portainer's environment file loader.")
	case len(app.Inputs) == 0:
		p.text("Deploy through Portainer.")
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
	if len(roots) > 0 && o.host == "" && !o.all && (o.verbose || app == nil) {
		p.next("To check the files again", withRoots([]string{"sudo", installedCLI, "verify", x.Target}, roots)...)
	}
}
