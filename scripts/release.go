// Package scripts shares the signed bootstrap verifier with the installed CLI.
package scripts

import _ "embed"

//go:embed start
var VerifyRelease string

//go:embed candidate.py
var ResolveCandidate string
