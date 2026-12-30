package maintenance

import "github.com/j2-ms/stacksmith/internal/discovery"

// LegacyTimer identifies a known legacy script for read-only guidance.
// Planning verifies the script, settings and units independently.
func LegacyTimer(m discovery.Maintenance) bool {
	return m.ScriptSHA256 == sum(lf(legacy))
}
