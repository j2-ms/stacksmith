package base

import (
	"bytes"
	"context"
	"errors"

	"github.com/j2-ms/stacksmith/internal/plan"
)

// A first password belongs only to this invocation of apply. It must never
// be part of Change, a saved plan, the journal, a command or Compose's env.
type passwordKey struct{}
type firstPassword struct {
	id    string
	value []byte
}

var ErrFirstPassword = errors.New("Generate a unique password with 20 to 64 printable ASCII characters, at least eight distinct. Leave out spaces.")

// WithFirstPassword borrows this byte slice until apply returns. The caller
// clears that slice. Other copies, including the input string, may remain in memory.
// Leave room within Portainer's password hashing limit and avoid ambiguous
// whitespace, line endings or text encodings in the mounted file.
func WithFirstPassword(ctx context.Context, id string, value []byte) (context.Context, error) {
	if !plan.ValidID.MatchString(id) || !validFirstPassword(value) {
		return nil, ErrFirstPassword
	}
	return context.WithValue(ctx, passwordKey{}, firstPassword{id, value}), nil
}

func validFirstPassword(value []byte) bool {
	if len(value) < 20 || len(value) > 64 {
		return false
	}
	var seen [128]bool
	distinct := 0
	for _, b := range value {
		if b < '!' || b > '~' {
			return false
		}
		if !seen[b] {
			seen[b] = true
			distinct++
		}
	}
	return distinct >= 8
}

// Confirm the binding after the plan has been rebuilt under the host lock
// and before consuming it. Explicit apply and automation keep generation.
func FirstPasswordFor(ctx context.Context, p plan.Plan) (bool, error) {
	chosen, ok := ctx.Value(passwordKey{}).(firstPassword)
	if !ok {
		return false, nil
	}
	if chosen.id != p.ID || p.Request.Action != "init" ||
		(p.Request.Target != "server" && p.Request.Target != "combined") || !validFirstPassword(chosen.value) {
		return false, errors.New("The private password does not belong to this installation. Review setup again.")
	}
	return true, nil
}

func checkSeparatePassword(ctx context.Context, token string) error {
	if chosen, ok := ctx.Value(passwordKey{}).(firstPassword); ok && bytes.Equal(chosen.value, bytes.TrimSpace([]byte(token))) {
		return errors.New("Choose a separate temporary password for Portainer. No installation started.")
	}
	return nil
}

func bootstrapPassword(ctx context.Context) []byte {
	if chosen, ok := ctx.Value(passwordKey{}).(firstPassword); ok {
		return chosen.value
	}
	return []byte(fresh())
}
