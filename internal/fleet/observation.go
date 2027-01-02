package fleet

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

// Validate the response before handing a row to either scripts or people.
// Re-encode the reduced reports so only the checked fields cross the boundary.
func (r *Result) validateObservation(args []string) {
	reject := func(message string) { r.Code, r.Output, r.Error = 1, nil, message }
	const unexpected = "unexpected response. Check the inventory, host identity and installed version"
	switch args[0] {
	case "brief":
		b, ok := discovery.ReadBrief(r.Output, r.Role, r.Code)
		if !ok {
			reject("Incompatible health summary. Check the installed CLI, counters and inventory role.")
			return
		}
		encoded, err := json.Marshal(b)
		if err != nil {
			reject(unexpected)
			return
		}
		r.Output = encoded
	case "discover", "status":
		var s discovery.Snapshot
		switch {
		case json.Unmarshal(r.Output, &s) != nil || s.SchemaVersion != 1 || s.Containers == nil || !s.Docker && r.Code != 2:
			reject(unexpected)
		case s.Host != r.Name:
			reject(wrongHost.Error())
		case s.Role == "unknown" && !s.Docker:
			// Keep the incomplete observation. There is no confirmed role
			// to compare with the inventory when Docker was unavailable.
		case !knownRole(s.Role):
			reject(unknownRole.Error())
		case s.Role != r.Role:
			reject(wrongRole.Error())
		}
	case "verify", "secrets":
		app, roots, valid := appSelection(args)
		if !valid {
			reject("Check the requested application and catalogue.")
			return
		}
		if app != "" {
			p, ok := catalog.ReadRemote(r.Output, app, roots, args[0] == "verify")
			if r.Code != 0 || !ok {
				reject("Incompatible application response. Check the requested app, catalogue and installed CLI.")
				return
			}
			r.Output, _ = json.Marshal(p)
			return
		}
		fallthrough
	case "doctor":
		var report struct {
			SchemaVersion int
			Host          string
			Findings      []discovery.Finding
		}
		if json.Unmarshal(r.Output, &report) != nil || report.SchemaVersion != 1 || report.Host != r.Name || report.Findings == nil {
			reject(unexpected)
			return
		}
		for _, f := range report.Findings {
			if !slices.Contains([]string{"passed", "recommendation", "failed", "unverified"}, f.Status) ||
				r.Code == 0 && (f.Status == "failed" || f.Status == "unverified") {
				reject(unexpected)
				return
			}
		}
	case "export":
		apps, err := r.ExportedApps(r.Role)
		if err != nil {
			reject(err.Error())
			return
		}
		// If another host fails, the individual rows are still returned.
		// Never relay an unrecognized field from the original reply.
		r.Output, _ = json.Marshal(Inventory{SchemaVersion: 1, Hosts: map[string]Host{
			r.Name: {Address: r.Name, Role: r.Role, Applications: apps},
		}})
	case "catalog":
		var entries []catalog.Entry
		if r.Code != 0 || json.Unmarshal(r.Output, &entries) != nil || entries == nil {
			reject(unexpected)
		}
	}
}

// A well-formed failure distinguishes a refused preview from a lost
// connection. Keep only local diagnostics, even for an unknown reason.
var ErrPreview = errors.New("The remote CLI could not complete the preview")

func previewFailure(data []byte, known []error) error {
	var reply struct {
		SchemaVersion int
		Error         struct{ Code, Message string }
	}
	if json.Unmarshal(data, &reply) != nil || reply.SchemaVersion != 1 || reply.Error.Code != "operation.failed" || reply.Error.Message == "" {
		return nil
	}
	for _, cause := range known {
		if cause != nil && cause.Error() == reply.Error.Message {
			return cause
		}
	}
	return ErrPreview
}

// Recognize an error from the installed CLI without relaying its message.
func appCheckFailed(data []byte, args []string) bool {
	if args[0] != "verify" {
		return false
	}
	id, _, ok := appSelection(args)
	var failure struct {
		SchemaVersion int
		Error         struct{ Code string }
	}
	return ok && id != "" && json.Unmarshal(data, &failure) == nil &&
		failure.SchemaVersion == 1 && failure.Error.Code == "operation.failed"
}

// --catalog can be repeated before or after the positional app ID.
func appSelection(args []string) (id string, roots []string, ok bool) {
	var positionals []string
	for i := 1; i < len(args); i++ {
		if args[i] == "--catalog" {
			i++
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return "", nil, false
			}
			roots = append(roots, args[i])
		} else if strings.HasPrefix(args[i], "-") {
			return "", nil, false
		} else {
			positionals = append(positionals, args[i])
		}
	}
	if args[0] == "secrets" {
		if len(positionals) != 2 || positionals[0] != "list" {
			return "", nil, false
		}
		positionals = positionals[1:]
	}
	if len(positionals) == 0 {
		return "", roots, true // verify without an app is a host report.
	}
	return positionals[0], roots, len(positionals) == 1
}
