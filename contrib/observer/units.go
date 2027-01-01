// Package observer supplies the reviewed, optional units. Expect the same
// contents when retiring them as when an administrator installed them.
package observer

import (
	"bytes"
	"embed"
)

//go:embed stacksmith-observer.service stacksmith-observer.timer
var units embed.FS

func Matches(name string, data []byte) bool {
	body, err := units.ReadFile(name)
	return err == nil && bytes.Equal(data, bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n")))
}
