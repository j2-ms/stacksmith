//go:build !linux

package retire

import (
	"context"
	"errors"
)

var unsupported = errors.New("Review removal on the installed Linux host.")

func Plan(context.Context, Evidence, string, string) (Change, error) { return Change{}, unsupported }
func (Change) Apply(context.Context, string) error                   { return unsupported }
func (Change) Finish(context.Context, string, []byte, []byte) error  { return unsupported }
