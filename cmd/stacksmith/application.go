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
		p.text("Choose the folder containing these files. APP is the lowercase app ID.")
		p.raw("APP/stacksmith.yml")
		p.raw("APP/docker-compose.yml")
		p.raw("APP/.env.example")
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
	cmd, target := o.localCommand()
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
		if args, roots := o.localCatalogueExample(); len(args) != 0 {
			// A relative app folder needs both corrections at once.
			o.roots = roots
			if p.suggestCatalogueParent(o) {
				return true
			}
			p.text("Use an absolute catalogue path")
			p.command(args...)
			return true
		}
		p.text("Use an absolute path to the catalogue folder. Remove any trailing separator and . or .. components.")
		return true
	case errors.Is(err, catalog.ErrHostRequired) && cmd == "verify" && appID.MatchString(target):
		p.text("From the same reviewed checkout on the Linux Docker host")
		p.linuxExample(true, "verify", target)
		p.text("For SSH, use --host NAME and that host's --catalog path.")
		return true
	case errors.Is(err, catalog.ErrMissingFiles) && cmd == "verify" && appID.MatchString(target):
		p.title("Managed files missing for " + target)
		p.raw(catalog.ServiceBase + "/" + target)
		p.text("Check the Docker host and deployment in Portainer. Keep existing credentials and volumes.")
		p.appReturnHelp()
		return true
	case errors.Is(err, control.ErrExistingApplication) && cmd == "prepare" && appID.MatchString(target):
		p.title("A container matches " + target + ". No files created.")
		p.text("Keep its credentials and volumes. Check the deployment in Portainer.")
		if o.verbose {
			p.text("Adoption records a baseline only.")
		}
		p.text("Check for files managed by Stacksmith")
		p.linuxExample(true, withRoots([]string{"verify", target}, o.roots)...)
		return true
	case errors.Is(err, catalog.ErrInvalidID):
		p.text("Use the exact lowercase app ID from the catalogue.")
	case errors.Is(err, catalog.ErrNotFound):
		// Offer only a catalogue read when the wrong folder was passed
		// to a host task. The operator must still choose the checkout.
		if (cmd == "verify" || cmd == "prepare") && appID.MatchString(target) {
			o.args = []string{"secrets", "list", target}
		}
		if p.suggestCatalogueParent(o) {
			return true
		}
		p.text("No app with that ID in the selected catalogues.")
	case errors.Is(err, catalog.ErrAmbiguous) && len(o.args) > 1 && appID.MatchString(o.args[len(o.args)-1]):
		roots := distinctCatalogues(o.roots)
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

func distinctCatalogues(roots []string) []string {
	if len(roots) < 2 {
		return roots
	}
	var distinct []string
	for _, root := range roots {
		if !slices.Contains(distinct, root) {
			distinct = append(distinct, root)
		}
	}
	return distinct
}

// A correction is a local, read-only example. Never resolve .. across a
// symlink or substitute a workstation path in a privileged or remote task.
func (o options) localCatalogueExample() (args, roots []string) {
	if o.host != "" || o.all || len(o.roots) == 0 || len(o.args) < 2 {
		return nil, nil
	}
	switch o.args[0] {
	case "catalog":
		if !(o.args[1] == "list" && len(o.args) == 2 ||
			o.args[1] == "search" && len(o.args) == 3 && validArgument(o.args[2]) && !strings.Contains(o.args[2], "://")) {
			return nil, nil
		}
	case "secrets":
		if len(o.args) != 3 || o.args[1] != "list" || !appID.MatchString(o.args[2]) {
			return nil, nil
		}
	default:
		return nil, nil
	}
	roots = slices.Clone(o.roots)
	for i, root := range roots {
		if !safeAbsolutePath(root) {
			if !validArgument(root) || !filepath.IsLocal(root) || slices.Contains(strings.Split(filepath.ToSlash(root), "/"), "..") {
				return nil, nil
			}
			absolute, err := filepath.Abs(root)
			if err != nil || !safeAbsolutePath(absolute) || catalog.CheckCheckout(absolute) != nil {
				return nil, nil
			}
			roots[i] = absolute
		}
	}
	roots = distinctCatalogues(roots)
	args = withRoots(o.command(o.args...), roots)
	if o.verbose {
		args = append(args, "--verbose")
	}
	if o.ascii {
		args = append(args, "--ascii")
	}
	return args, roots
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
	args, _ := o.localCatalogueExample()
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

// A repeated flag can return the same row twice. Keep distinct checkouts
// and revisions, and leave the original selection and JSON intact.
func (p printer) catalogueSources(entries []catalog.Entry, o options) ([]catalog.Entry, options) {
	roots := distinctCatalogues(o.roots)
	if len(roots) == len(o.roots) {
		return entries, o
	}
	o.roots = roots
	p.text("A catalogue path is repeated. Showing each source once.")
	seen := make(map[[3]string]bool)
	var rows []catalog.Entry
	for _, e := range entries {
		key := [3]string{e.Root, e.ID, e.Digest}
		if !seen[key] {
			seen[key] = true
			rows = append(rows, e)
		}
	}
	return rows, o
}

func (p printer) catalogue(entries []catalog.Entry, o options, query string) {
	if !p.guided {
		entries, o = p.catalogueSources(entries, o)
	}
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
	// A local one-shot listing already names the source in the example.
	if o.verbose && len(o.roots) <= 1 && p.guided {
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
		} else if counts[e.ID] > 1 || len(o.roots) > 1 || o.verbose && remote && !slices.Contains(o.roots, e.Root) {
			p.raw(e.Root)
		}
	}
	if p.guided {
		if query != "" {
			p.text("Type * for all apps.")
		}
		return
	}
	if remote {
		p.remoteInputs(o, entries, len(counts) != len(entries))
	} else if len(counts) != len(entries) {
		p.text("For duplicate app IDs, choose one --catalog path.")
	} else {
		e := entries[0]
		label := "See input names without values"
		if len(entries) > 1 {
			label = "See inputs for a listed ID, for example"
		}
		p.next(label, "stacksmith", "secrets", "list", e.ID, "--catalog", e.Root)
	}
}

// Reuse only the operator's own arguments. A remote result may confirm an
// exact search, but cannot supply an executable argument, path or selector.
func (p printer) remoteInputs(o options, entries []catalog.Entry, duplicate bool) {
	if o.all || !o.validHelpSelection() || o.remotePaths() != nil {
		p.text("Check the host and catalogue before listing inputs.")
		return
	}
	id, label := "APP", "To see inputs, replace APP with a listed ID"
	if len(o.args) == 3 && o.args[1] == "search" && appID.MatchString(o.args[2]) &&
		slices.ContainsFunc(entries, func(e catalog.Entry) bool { return e.ID == o.args[2] }) {
		id, label = o.args[2], "See input names without values"
	}
	if duplicate {
		// Only offer a choice when the host reported the requested sources.
		if len(o.roots) < 2 || slices.ContainsFunc(entries, func(e catalog.Entry) bool {
			return !slices.Contains(o.roots, e.Root)
		}) {
			p.text("Duplicate app IDs. Check the catalogue on that host.")
			return
		}
		p.text("For a duplicate ID, choose one --catalog path.")
		if id == "APP" {
			p.text("Replace APP with a listed ID.")
		}
		for _, root := range o.roots {
			if slices.ContainsFunc(entries, func(e catalog.Entry) bool { return e.Root == root && (id == "APP" || e.ID == id) }) {
				p.command(o.command("secrets", "list", id, "--catalog", root)...)
			}
		}
		return
	}
	p.next(label, withRoots(o.command("secrets", "list", id), o.roots)...)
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
		if !o.all && (o.host == "" || o.validHelpSelection() && o.remotePaths() == nil) {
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
		p.verifiedAppFiles(x, o.verbose)
		return
	default:
		p.warn("File checks unconfirmed.")
	}
	p.appSource(x.Entry, o.verbose)
	p.operatorInputs(x.Inputs)
	if o.verbose && len(x.Inputs) > 0 {
		p.text("Check .env.example and the app guide.")
	}
	p.appVariables("Stacksmith generates", x.Secrets)
	p.appDirectories(x)
	if x.Handoff != "" && o.verbose {
		p.text("Proposed private settings file (0600)")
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
	case catalog.FilesNone:
		if cmd, _ := o.localCommand(); cmd != "verify" {
			p.portainerInputs(x)
		}
	case catalog.FilesProposed:
		if p.guided {
			return // The catalogue offers the next step in place.
		}
		switch {
		case o.host != "" || o.all:
			p.text("Keep existing credentials and volumes. For saved work on the original Linux host")
			p.raw("stacksmith resume")
			if !o.all && o.validHelpSelection() && o.remotePaths() == nil && len(o.args) == 3 &&
				o.args[0] == "secrets" && o.args[1] == "list" && appID.MatchString(o.args[2]) && o.args[2] == x.Entry.ID {
				p.next("Check existing files", withRoots(o.command("verify", o.args[2]), o.roots)...)
				if o.verbose {
					p.next("Preview files for a new app", withRoots(o.command("prepare", o.args[2], "--plan"), o.roots)...)
				}
			}
		case !o.verbose:
			p.text("Add --verbose for Linux file checks and preparation steps.")
			p.text("Keep existing credentials and volumes. For saved work on the original Linux host")
			p.raw("stacksmith resume")
		case runtime.GOOS == "linux":
			p.text("Missing files can mean another deployment.")
			p.next("Check existing files", "sudo", installedCLI, "verify", x.Entry.ID, "--catalog", x.Entry.Root)
			p.next("Preview files for a new app", "sudo", installedCLI, "prepare", x.Entry.ID, "--catalog", x.Entry.Root, "--plan")
		default:
			p.linuxFileChecks(x.Entry.ID)
		}
	}
}

// Verification checks file format and permissions. It does not establish
// how secrets were generated or whether a deployment uses them.
func (p printer) verifiedAppFiles(x catalog.Preparation, verbose bool) {
	p.text("Verified private settings file (0600)")
	p.raw(x.Handoff)
	p.appDirectories(x)
	p.appVariables("Secret names", x.Secrets)
	p.appVariables("Inputs unchecked", x.Inputs)
	if verbose {
		p.appSource(x.Entry, true)
		p.fileFingerprint(x.Entry)
	} else {
		p.text("Catalogue")
		p.raw(x.Entry.Root)
	}
	p.text("Deployment and runtime health unchecked.")
}

func (p printer) appDirectories(x catalog.Preparation) {
	if len(x.DirectoryVariables) == 0 && len(x.Directories) > 0 {
		p.text("The installed CLI omitted directory variables and owners.")
		for _, target := range x.Directories {
			p.raw(target)
		}
	}
	for _, d := range x.DirectoryVariables {
		owner := fmt.Sprintf("owner %d:%d (0700)", d.UID, d.GID)
		if x.FileStatus == catalog.FilesVerified {
			owner = "verified " + owner
		}
		if len(d.Variable)+1 > p.width {
			p.raw(d.Variable)
			p.text(owner)
		} else {
			p.field(d.Variable, owner)
		}
		p.raw(d.Path)
	}
}

func (p printer) appSource(e catalog.Entry, verbose bool) {
	p.text("Source and Compose file")
	p.raw(e.Root)
	p.raw(e.ComposePath)
	if len(e.Requires) > 0 {
		requires := slices.Clone(e.Requires)
		for i, name := range requires {
			if name == "private-https" {
				requires[i] = "private HTTPS"
			}
		}
		p.text("Needs " + strings.Join(requires, ", "))
	}
	if verbose && e.Backup != "" {
		p.field("Backup method", e.Backup)
	}
}

func (p printer) operatorInputs(names []string) {
	p.appVariables("Supply privately in Portainer", names)
}

// Catalogue variable names are ASCII. Keep each one copyable even when
// it is longer than a whole row in a narrow terminal.
func (p printer) appVariables(label string, names []string) {
	if len(names) == 0 {
		return
	}
	if slices.ContainsFunc(names, func(name string) bool { return len(name)+1 > p.width }) {
		p.text(label)
		for _, name := range names {
			p.raw(name)
		}
		return
	}
	p.field(label, strings.Join(names, ", "))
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
	case app.FileStatus == catalog.FilesMissing && app.Handoff != "":
		p.text("Load this file privately in Portainer's environment file loader.")
	case app.FileStatus == catalog.FilesVerified && app.Handoff != "":
		p.text("Keep existing credentials and volumes.")
		p.text("For a new app, load this file privately in Portainer.")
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
		p.portainerInputs(*app)
		p.operatorInputs(app.Inputs)
	} else if len(roots) == 0 {
		p.text("Use the reviewed catalogue to check any managed files on that host.")
	}
	p.text("Deployment and runtime health unchecked.")
	if len(roots) > 0 && o.host == "" && !o.all && (o.verbose || app == nil) {
		p.next("To check the files again", withRoots([]string{"sudo", installedCLI, "verify", x.Target}, roots)...)
	}
}
