// Package scripts shares the signed bootstrap verifier with the installed CLI.
package scripts

import _ "embed"

//go:embed verify-release.sh
var VerifyRelease string
