// Package scripts shares the signed bootstrap verifier with the installed CLI.
package scripts

import _ "embed"

//go:embed start
var VerifyRelease string

//go:embed candidate.py
var ResolveCandidate string

// Recovery is installed from this trusted update client, never from a
// proposed release. The signed first installer carries the same bytes.
//
//go:embed recover
var Recovery []byte
