package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Exercise the real streams. Even a regression in scope checking must
// never let a negative test reach an inventory or an installed host.
func TestRejectedSelectionsKeepOnlyUsableInputs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	snapshot := strings.Repeat("a", 64)
	for _, tc := range []struct{ line, want, avoid string }{
		{"resume --invalid", "Unknown option.", "Run this in a terminal"},
		{"resume --host cedar", "original Linux host", "--json"},
		{"resume view 1", "view NUMBER", "--json"},
		{"work --inventory other.yml", "sudo stacksmith work", "--host"},
		{"work removal --inventory other.yml", "sudo stacksmith work removal", "--fleet"},
		{"licenses --host cedar", "stacksmith licenses", "only --json"},
		{"version --inventory selected.yml", "stacksmith -v", "--fleet"},
		{"uninstall all --purge --inventory selected.yml", "sudo stacksmith work removal", "--host"},
		{"update cli --inventory selected.yml", "Omit the inventory.", "--host"},
		{"catalog list --inventory selected.yml", "stacksmith inventory check --inventory selected.yml", "--fleet"},
		{"status --plan", "Omit --plan.", "--help"},
		{"socket-filter --host cedar", "sudo stacksmith init filter --plan", "inventory"},
		{"rollout approve:" + snapshot + " --plan --inventory selected.yml", "sudo stacksmith rollout status --inventory selected.yml", snapshot},
		{"status --host", "--host needs a value.", "--help"},
		{"--host", "--host needs a value.", "--help"},
		{"--inventory selected.yml", "stacksmith inventory check --inventory selected.yml", "--help"},
		{"--coverage", "Use --coverage only with export", "--help"},
		{"--config /private", "Use --config with init or join.", "--catalog"},
		{"--catalog /apps", "Use --catalog with catalog", "--config"},
		{"--plan", "Name the change to preview", "--help"},
		{"--invalid", "stacksmith --help --verbose", "private"},
		{"help status --invalid private", "Remove it to check the full selection.", "private"},
		{"status --invalid private --help", "Remove it to check the full selection.", "private"},
		{"--component agent --help", "Use --component after adopt.", "See all commands"},
		{"help --component agent", "Use --component after adopt.", "See all commands"},
		{"-h --component agent", "Use --component after adopt.", "See all commands"},
		{"help status --component agent", "Use --component after adopt.", "Usage"},
		{"help uninstall cli --reconciled " + snapshot + " --reconciled " + snapshot, "once per full plan ID", "Usage"},
		{"apply", "starts the change immediately", "<id>"},
		{"adopt --component", "--component needs a value.", "--help"},
		{"prepare --host cedar --catalog /apps", "stacksmith catalog list --host cedar --inventory fleet.yml --catalog /apps", "service ID"},
		{"maintenance update server", "stacksmith maintenance update-server --plan", "extra arguments"},
		{"plan maintenance --host cedar", "stacksmith status --host cedar --inventory fleet.yml", "stacksmith maintenance"},
		{"adopt --component agent --host cedar --inventory other.yml", "stacksmith plan adopt agent --host cedar --inventory other.yml", "--fleet"},
		{"adopt --plan --fleet", "stacksmith plan adopt --fleet --inventory fleet.yml", "--host"},
		{"prepare notes --catalog /a --catalog /b --host cedar", "stacksmith plan prepare notes --catalog /a --catalog /b --host cedar", "--fleet"},
		{"prepare notes --catalog ../private --host cedar", "absolute Linux path", "private"},
		{"init combined --config /opt/settings --host cedar", "stacksmith plan init combined --config /opt/settings --host cedar", "setup"},
		{"join admin.mydomain.test --config /opt/settings --fleet", "stacksmith plan join admin.mydomain.test --config /opt/settings --fleet", "--host"},
		{"maintenance update --host cedar", "stacksmith plan maintenance update --host cedar", "--fleet"},
		{"update server --host cedar", "stacksmith plan update server --host cedar", "update cli"},
		{"egress verify --fleet", "stacksmith plan egress verify --fleet", "--host"},
		{"backup notes --host cedar", "stacksmith plan backup notes --host cedar", "--fleet"},
		{"restore notes --host cedar", "stacksmith plan restore notes --host cedar", "SNAPSHOT"},
		{"recover notes@" + snapshot + " --fleet", "stacksmith plan recover notes@SNAPSHOT --fleet", snapshot},
		{"adpot --component agent --host cedar --version", "adopt --component agent --help --host cedar", "Stacksmith dev"},
		{"update --tag v1.2.3", "--tag v1.2.3 --commit SHA --plan", "--candidate"},
		{"update cli --tag v1.2.3 --commit wrong", "--tag v1.2.3 --commit SHA --plan", "wrong"},
		{"update cli --tag v1.2.3 --candidate v1.2.4", "--candidate vX.Y.Z", "v1.2.3"},
		{"update cli --tag v1.2.3 --tag v1.2.4", "Use --tag only once.", "v1.2.3"},
	} {
		for _, flags := range [][]string{nil, {"--verbose"}, {"--ascii"}, {"--ascii", "--verbose"}, {"--json"}, {"--json", "--verbose"}} {
			args := slices.Concat(strings.Fields(tc.line), flags)
			if _, err := parse(args); err == nil {
				t.Fatal("unexpectedly accepted", args)
			}
			var out, diag bytes.Buffer
			if execute(t.Context(), args, &out, &diag) != 1 {
				t.Fatal(args, out.String(), diag.String())
			}
			if slices.Contains(flags, "--json") {
				var result struct {
					SchemaVersion int
					Error         struct{ Code, Message string }
				}
				if json.Unmarshal(out.Bytes(), &result) != nil || result.SchemaVersion != 1 || result.Error.Code != "operation.failed" || result.Error.Message == "" || diag.Len() != 0 {
					t.Fatal(args, out.String(), diag.String())
				}
				continue
			}
			got := strings.Join(strings.Fields(diag.String()), " ")
			if out.Len() != 0 || strings.Count(got, tc.want) != 1 || strings.Contains(got, tc.avoid) || strings.ContainsAny(got, "\x1b>") {
				t.Error(args, out.String(), diag.String())
			}
		}
	}
}
