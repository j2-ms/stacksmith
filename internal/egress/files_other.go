//go:build !linux

package egress

import (
	"context"
	"os"
)

func readFiles(int) (map[string][]byte, error) { return nil, os.ErrPermission }
func install(context.Context, int) error       { return os.ErrPermission }
