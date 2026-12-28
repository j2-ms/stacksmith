package tests

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Every required field must be answerable after a disconnect or with no
// executable on the host. Keep the privacy warning ahead of the first field.
func TestPublicReportNeedsNoPrivateEvidence(t *testing.T) {
	raw, err := os.ReadFile("../.github/ISSUE_TEMPLATE/bug.yml")
	if err != nil {
		t.Fatal(err)
	}
	var form struct {
		Body []struct {
			Type        string
			ID          string
			Attributes  struct{ Label, Value string }
			Validations struct{ Required bool }
		}
	}
	if err := yaml.Unmarshal(raw, &form); err != nil || len(form.Body) < 2 || form.Body[0].Type != "markdown" {
		t.Fatal("expected issue form with a leading safety note", err)
	}
	for _, phrase := range []string{"SECURITY.md", "signature", "fictional", "commands", "screenshots",
		"JSON", "fleet", "logs", "private URLs", "journals", "approval IDs", "missing receipt"} {
		if !strings.Contains(form.Body[0].Attributes.Value, phrase) {
			t.Errorf("missing reporting guidance about %q", phrase)
		}
	}
	for _, example := range []map[string]string{
		{"build": "intended v0.3.0", "environment": "Linux ARM64, administrator",
			"task": "First install reached the download", "expected": "Installed path and version",
			"outcome": "Download timed out, exit 1"},
		{"build": "dev", "environment": "Windows AMD64, ordinary user",
			"task": "Fleet inspection, one host replied", "expected": "Both inventories",
			"outcome": "One Docker list was unavailable, exit 2"},
		{"build": "v0.2.0", "environment": "Linux AMD64, administrator",
			"task": "Approved CLI removal and saw it start", "expected": "A final receipt",
			"outcome": "Connection lost, outcome and exit code unknown"},
	} {
		for _, field := range form.Body[1:] {
			if field.Attributes.Label == "" || field.Validations.Required && example[field.ID] == "" {
				t.Errorf("cannot complete field %q with a sanitized report", field.ID)
			}
			delete(example, field.ID)
		}
		if len(example) != 0 {
			t.Errorf("missing fields %v", example)
		}
	}
}
