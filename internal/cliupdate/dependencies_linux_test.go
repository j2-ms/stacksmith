package cliupdate

import "testing"

func TestScheduledCallerDetection(t *testing.T) {
	for _, tc := range []struct {
		line          string
		cli, services bool
	}{
		{"@daily root /usr/local/bin/stacksmith status", true, false},
		{"ExecStart=/bin/sh -c 'stacksmith doctor'", true, false},
		{"ExecStart=/path/stacksmith-recover", false, false},
		{"   # stacksmith update", false, false},
		{"; comment /run/stacksmith/docker.sock", false, false},
		{"RequiresMountsFor=/run/stacksmith-observer/health.json", false, true},
		{"*/5 * * * * root docker restart portainer_agent", false, true},
		{"ExecStart=/usr/local/libexec/stacksmith-maintenance.py", false, true},
	} {
		if mentionsInstallation([]byte(tc.line), true, false) != tc.cli ||
			mentionsInstallation([]byte(tc.line), false, true) != tc.services {
			t.Fatal(tc)
		}
	}
}
