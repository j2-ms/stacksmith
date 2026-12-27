//go:build !linux

package cliupdate

import (
	"context"
	"errors"
)

var unsupported = errors.New("CLI replacement requires Linux amd64 or arm64")

func Plan(context.Context, string, string) (Change, error) { return Change{}, unsupported }
func (Change) Apply(context.Context) error                 { return unsupported }
