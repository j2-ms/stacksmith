package control

import (
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
)

func TestPreparationProtectsExistingProjects(t *testing.T) {
	s := discovery.Snapshot{Containers: []discovery.Container{{Project: "demo"}}}
	for _, names := range [][]string{nil, {"DEMO_TOKEN"}} {
		p := catalog.Preparation{
			Entry: catalog.Entry{ID: "demo"}, FileStatus: catalog.FilesMissing,
			Changes: []string{"Create directory"}, Directories: []string{"/private/demo"}, Secrets: names,
		}
		_, err := prepareApplication(s, p)
		if err == nil || !strings.Contains(err.Error(), "Preserve credentials and volumes") || !strings.Contains(err.Error(), "baseline only") {
			t.Fatal(err)
		}
	}
	p := catalog.Preparation{Entry: catalog.Entry{ID: "demo"}, FileStatus: catalog.FilesNone, Inputs: []string{"DEMO_USER"}}
	op, err := prepareApplication(s, p)
	if err != nil || len(op.impact.Changes) != 0 || !strings.Contains(strings.Join(op.impact.Verification, " "), "No managed files declared.") {
		t.Fatal(op.impact, err)
	}
	review := strings.Join(op.impact.Review(), " ")
	if !strings.Contains(review, "No managed files declared.") || !strings.Contains(review, "Supply privately in Portainer DEMO_USER") {
		t.Fatal("missing file status or required input", review)
	}
	p.FileStatus = catalog.FilesMissing
	if unknown, err := prepareApplication(s, p); err != nil || unknown.impact.Review() != nil {
		t.Fatal("zero changes alone cannot establish that no files are needed")
	}
}
