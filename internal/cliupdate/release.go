// Package cliupdate replaces only the installed Linux CLI, under the normal
// host plan, approval, lock and audit protocol. It never inspects services.
package cliupdate

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"

	"github.com/j2-ms/stacksmith/internal/plan"
)

const binary = "/usr/local/bin/stacksmith"

var (
	stable   = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	reviewed = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func Validate(tag, commit string) error {
	if !stable.MatchString(tag) || !reviewed.MatchString(commit) {
		return errors.New("use update cli --tag vX.Y.Z --commit <independently reviewed 40-character commit SHA>")
	}
	return nil
}

// Only digests and release identity enter the plan fingerprint. Apply fetches
// and verifies a fresh copy, so no downloaded code is trusted across requests.
type Change struct {
	Tag, Commit             string
	Before, After, Manifest string
	payload                 []byte
}

func (c Change) Previous() string { return binary + ".previous-" + c.Before }

func (c Change) Impact() plan.Impact {
	return plan.Impact{
		Changes: []string{
			fmt.Sprintf("Replace %s with %s for Linux %s at commit %s", binary, c.Tag, runtime.GOARCH, c.Commit),
			"SHA256 " + c.Before + " -> " + c.After,
		},
		Preserves:    []string{"All services, containers, configuration, data and timers"},
		Restarts:     []string{},
		Downtime:     "None. Running processes keep their original executable.",
		Recovery:     "Restore the previous executable from " + c.Previous(),
		Verification: []string{"Re-verify both binaries and the exact signed checksum list", "Confirm " + c.Tag + " with " + binary + " --version and regenerate pending plans"},
	}
}
