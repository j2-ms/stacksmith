// Package stacksmith embeds the brand, license and notices distributed with the CLI.
package stacksmith

import _ "embed"

//go:embed LICENSE
var License string

//go:embed NOTICE
var Notice string
