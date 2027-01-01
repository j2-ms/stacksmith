# Stacksmith in Portainer

The [j2.ms brand repository](https://github.com/j2-ms/brand) holds the
logos and social preview. See [Stacksmith artwork](https://github.com/j2-ms/brand/tree/main/stacksmith)
for icon sizes, colors and design tokens. Update artwork there first.

[PortainerLogo](../../brand.go) embeds [the dark logo](logo/stacksmith-lockup-on-dark.svg)
at build time. Neither the build nor Portainer needs to fetch artwork.
This copy matches [the SVG in brand at 1487af4](https://github.com/j2-ms/brand/blob/1487af44b72650e4203cc31372481bb97dbc82fe/marks/stacksmith-lockup-on-dark.svg).

To update it, copy the [latest SVG](https://github.com/j2-ms/brand/blob/main/marks/stacksmith-lockup-on-dark.svg)
unchanged, update the revision above and [check both views](../../CONTRIBUTING.md#safe-tests).

New Server and combined installations use the transparent logo in the
155 × 55 sidebar slot. The 240 px sign-in view keeps its dark tile in
both themes.

Adoption and CLI updates leave `/etc/stacksmith/core/stacksmith.svg` in
place. Replacing the mounted file changes the service configuration
checksum. Review any pending service upgrade again after such a change.
