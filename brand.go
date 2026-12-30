package stacksmith

import _ "embed"

//go:embed assets/brand/logo/stacksmith-lockup-on-dark.svg
var lockup string

// PortainerLogo shows the original sign-in tile at 240px. The sidebar
// caps images at 220px. Use the painted bounds there so the same artwork
// fills the available width without its margins or a second background.
func PortainerLogo() []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="155" height="55" viewBox="0 0 341 121" role="img" aria-label="Stacksmith">
<style>
#sidebar { display: none }
@media (max-width: 220px) {
  #signin { display: none }
  #sidebar { display: inline }
}
</style>
<defs><g id="art">` + lockup + `</g></defs>
<svg id="sidebar" viewBox="5 13 299.63 38">
  <use href="#art"/>
</svg>
<g id="signin">
  <rect width="341" height="121" rx="16" fill="#16191F"/>
  <use href="#art" x="15" y="28"/>
</g>
</svg>
`)
}
