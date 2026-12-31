package control

import (
	"errors"
	"strings"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
)

func prepareApplication(s discovery.Snapshot, p catalog.Preparation) (operation, error) {
	// Fresh bind paths can strand existing data even without a new secret.
	if len(p.Changes) > 0 {
		id := p.Entry.ID
		prefix := "stacksmith_" + strings.ReplaceAll(id, "-", "_")
		for _, item := range s.Containers {
			if item.Project == id || item.Service == id || strings.HasPrefix(item.Name, prefix) {
				return operation{}, errors.New("existing application detected. Prepare is for new deployments. Preserve credentials and volumes during migration. Adoption records a baseline only")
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
	if len(p.Inputs) > 0 {
		i.Verification = append(i.Verification, "Supply privately in Portainer "+strings.Join(p.Inputs, ", "))
	}
	i.Verification = append(i.Verification, "Check deployment and runtime health separately.")
	if p.FileStatus == catalog.FilesNone && len(p.Changes) == 0 {
		i = i.WithReview(append([]string{"Portainer handles deployment. No containers start."}, i.Verification...)...)
	}
	return operation{i, p, func() error {
		if err := catalog.Apply(p); err != nil {
			return err
		}
		return catalog.Verify(p)
	}}, nil
}
