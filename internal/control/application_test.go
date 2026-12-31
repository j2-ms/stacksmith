package control

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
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
	review := strings.Join(op.impact.Result(), " ")
	if !strings.Contains(review, "No managed files declared.") || !strings.Contains(review, "Supply privately in Portainer DEMO_USER") {
		t.Fatal("missing file status or required input", review)
	}
	p.FileStatus = catalog.FilesMissing
	if unknown, err := prepareApplication(s, p); err != nil || unknown.impact.Review() != nil {
		t.Fatal("zero changes alone cannot establish that no files are needed")
	}
	p.FileStatus = catalog.FilesVerified
	p.Handoff = "/var/lib/stacksmith/services/demo/secrets.env"
	p.Secrets = []string{"DEMO_TOKEN"}
	op, err = prepareApplication(s, p)
	if err != nil || len(op.impact.Changes) != 0 {
		t.Fatal(err, op.impact)
	}
	review = strings.Join(op.impact.Result(), " ")
	for _, want := range []string{p.Handoff, "keep its current credentials and volumes", "For a new app, load this file privately in Portainer", "Deployment and runtime health unchecked"} {
		if !strings.Contains(review, want) {
			t.Fatalf("missing %q from existing app result %q", want, review)
		}
	}
}

func TestApplicationReviewKeepsFileDecisionsAndRemainingInputs(t *testing.T) {
	const handoff = "/var/lib/stacksmith/services/demo/secrets.env"
	p := catalog.Preparation{
		Entry: catalog.Entry{ID: "demo"}, FileStatus: catalog.FilesMissing,
		Inputs: []string{"DEMO_DOMAIN"}, Handoff: handoff, Secrets: []string{"DEMO_TOKEN"},
		DirectoryVariables: []catalog.DirectoryVariable{{Variable: "DEMO_DIR", UID: 1000, GID: 1001, Path: "/var/lib/stacksmith/services/demo/files"}},
		Changes: []string{
			"Create private service directory /var/lib/stacksmith/services/demo",
			"Create /var/lib/stacksmith/services/demo/files for DEMO_DIR with owner 1000:1001 (0700)",
			"Generate DEMO_TOKEN once",
			"Save private Portainer handoff " + handoff + " (0600)",
		},
	}
	op, err := prepareApplication(discovery.Snapshot{}, p)
	if err != nil || op.impact.Result() != nil {
		t.Fatal(err, op.impact)
	}
	review := strings.Join(op.impact.Review(), " ")
	for _, want := range []string{"New apps only", "credentials and volumes", "DEMO_DOMAIN", "Portainer", "runtime health",
		"/var/lib/stacksmith/services/demo/files", "DEMO_DIR", "1000:1001", "0700", "0600", "Generate DEMO_TOKEN once"} {
		if !strings.Contains(review, want) {
			t.Fatalf("missing %q from %q", want, review)
		}
	}
	if strings.Count(review, handoff) != 1 {
		t.Fatal(review)
	}
	p.Changes = append(p.Changes, "One more action")
	if op, err := prepareApplication(discovery.Snapshot{}, p); err != nil || op.impact.Review() != nil {
		t.Fatal("an extra action needs the complete plan", err, op.impact.Review())
	}
	p.Changes = nil
	p.FileStatus = catalog.FilesVerified
	op, err = prepareApplication(discovery.Snapshot{}, p)
	if err != nil {
		t.Fatal(err)
	}
	result := strings.Join(op.impact.Result(), " ")
	if !strings.Contains(result, handoff) || !strings.Contains(result, "DEMO_DOMAIN") || strings.Contains(result, "Generate") {
		t.Fatal(result)
	}
	// Stored plans keep the complete impact but cannot bypass a fresh local check.
	data, err := json.Marshal(op.impact)
	var saved plan.Impact
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Result() != nil || saved.Review() != nil ||
		plan.Digest(saved) != plan.Digest(op.impact) {
		t.Fatal(err, saved)
	}
}
