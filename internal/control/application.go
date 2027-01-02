package control

import (
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

var ErrExistingApplication = errors.New("existing application detected. Prepare is for new deployments. Preserve credentials and volumes during migration. Adoption records a baseline only")

func prepareApplication(s discovery.Snapshot, p catalog.Preparation) (operation, error) {
	// Fresh bind paths can strand existing data even without a new secret.
	if len(p.Changes) > 0 {
		id := p.Entry.ID
		prefix := "stacksmith_" + strings.ReplaceAll(id, "-", "_")
		for _, item := range s.Containers {
			if item.Project == id || item.Service == id || strings.HasPrefix(item.Name, prefix) {
				return operation{}, ErrExistingApplication
			}
		}
	}
	i := plan.Impact{
		Changes: p.Changes, Restarts: []string{}, Downtime: "None",
		Preserves: []string{"Portainer remains deployment owner. No application containers started."},
		Recovery:  "Preserve credentials and volumes. Preparation leaves deployment to Portainer.",
	}
	switch p.FileStatus {
	case catalog.FilesNone:
		i.Verification = append(i.Verification, "No managed files declared.")
	case catalog.FilesVerified:
		i.Verification = append(i.Verification, "Verified existing private handoff "+p.Handoff)
	default:
		i.Verification = append(i.Verification, "After apply, verify the private handoff "+p.Handoff)
	}
	var inputs string
	if len(p.Inputs) > 0 {
		inputs = "Supply privately in Portainer " + strings.Join(p.Inputs, ", ")
		i.Verification = append(i.Verification, inputs)
	}
	i.Verification = append(i.Verification, "Check deployment and runtime health separately.")
	// Only a positive local observation can finish an interactive request.
	// Explicit previews and scripts still get the same full, reusable impact.
	switch {
	case len(p.Changes) == 0 && p.FileStatus == catalog.FilesNone && p.Handoff == "":
		lines := []string{"No managed files declared."}
		if inputs != "" {
			lines = append(lines, inputs)
		} else {
			lines = append(lines, "Deploy through Portainer.")
		}
		i = i.WithResult(append(lines, "Deployment and runtime health unchecked.")...)
	case len(p.Changes) == 0 && p.FileStatus == catalog.FilesVerified && p.Handoff != "":
		lines := []string{
			"Existing files and permissions verified.", p.Handoff,
			"For an existing app, keep its current credentials and volumes.",
			"For a new app, load this file privately in Portainer.",
		}
		if inputs != "" {
			lines = append(lines, inputs)
		}
		i = i.WithResult(append(lines, "Deployment and runtime health unchecked.")...)
	case len(p.Changes) > 0:
		if changes := p.FileReview(); len(changes) > 0 {
			lines := append([]string{"New apps only. Keep existing credentials and volumes."}, changes...)
			if inputs != "" {
				lines = append(lines, inputs)
			}
			i = i.WithReview(append(lines, "No app starts. Deploy and check runtime health in Portainer.")...)
		}
	}
	return operation{i, p, func() error {
		if err := catalog.Apply(p); err != nil {
			return err
		}
		return catalog.Verify(p)
	}}, nil
}
