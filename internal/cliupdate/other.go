//go:build !linux

package cliupdate

import (
	"context"
	"errors"

	"github.com/j2-ms/stacksmith/internal/plan"
)

var unsupported = errors.New("CLI replacement requires Linux amd64 or arm64")

func InstalledIdentity() (Installation, error)            { return Installation{}, unsupported }
func InspectRecoveryTool() (string, error)                { return "", unsupported }
func CheckStable(context.Context, string) (Change, error) { return Change{}, unsupported }

func Plan(context.Context, plan.Request, string) (Change, error) { return Change{}, unsupported }
func (Change) Apply(context.Context) error                       { return unsupported }
func (*Change) PrepareRecovery(context.Context, string) error    { return unsupported }
func CheckRemoval(context.Context) (Removal, RemovalChecks) {
	return Removal{}, RemovalChecks{Unavailable: []string{"CLI removal requires the installed Linux CLI"}}
}
func CheckJobs(cli, services bool) RemovalChecks {
	return RemovalChecks{Unavailable: []string{"Local job checks require Linux"}}
}
func (Removal) Apply(context.Context) error { return unsupported }
