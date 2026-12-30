//go:build !linux

package main

import "errors"

func systemSudo() bool { return false }

func (g *guide) hiddenInput(label string) (string, error) {
	return "", errHiddenUnavailable
}

func (g *guide) freshDecision() error {
	return errors.New("setup requires a Linux terminal")
}
