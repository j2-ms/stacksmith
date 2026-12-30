package stacksmith

import _ "embed"

//go:embed assets/brand/logo/stacksmith-lockup-on-dark.svg
var lockup string

// PortainerLogo keeps the art transparent on the dark sidebar (up to 220px).
// Portainer renders the same file at 240px on sign-in, where the background
// can be light or dark independently of the browser's color preference.
func PortainerLogo() []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="155" height="55" viewBox="0 0 341 121" role="img" aria-label="Stacksmith">
<style>@media (min-width: 221px) { [fill="#F6F7F9"] { fill: #747e8e } }</style>
<g transform="translate(15 28)">` + lockup + `</g>
</svg>
`)
}
