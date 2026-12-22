//go:build !linux

package catalog

import "errors"

const readFlags = 0

var linuxOnly = errors.New("prepare and verify private host files on the Linux Docker host")

func validateBase(base string) error            { return nil }
func verifyFiles(Preparation, descriptor) error { return linuxOnly }
func createFiles(Preparation, descriptor) error { return linuxOnly }
