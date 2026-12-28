package stacksmith

import _ "embed"

//go:embed assets/brand/logo/stacksmith-lockup-on-dark.svg
var lockup string

// PortainerLogo places the original lockup on an Iron tile so it works on
// the login screen and sidebar in either theme. Portainer expects 155 × 55.
func PortainerLogo() []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="155" height="55" viewBox="0 0 341 121" role="img" aria-label="Stacksmith">
<rect width="341" height="121" rx="16" fill="#16191F"/>
<g transform="translate(15 28)">` + lockup + `</g>
</svg>
`)
}
