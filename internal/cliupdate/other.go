//go:build !linux

package cliupdate

import (
	"context"
	"errors"
)

var unsupported = errors.New("CLI replacement requires Linux amd64 or arm64")

func Plan(context.Context, string, string) (Change, error) { return Change{}, unsupported }
func (Change) Apply(context.Context) error                 { return unsupported }
func PlanRemoval(context.Context) (Removal, error) {
	return Removal{}, errors.New("CLI removal requires the installed Linux CLI")
}
func (Removal) Apply(context.Context) error { return unsupported }
