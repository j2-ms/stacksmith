//go:build !linux

package main

import "errors"

func (g *guide) hiddenInput() (string, error) {
	return "", errors.New("hidden setup input requires a Linux terminal")
}

func (g *guide) freshDecision() error {
	return errors.New("setup requires a Linux terminal")
}
