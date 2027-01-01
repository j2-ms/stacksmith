package control

import (
	"context"
	"errors"

	"github.com/j2-ms/stacksmith/internal/plan"
)

type erasureKey struct{}
type erasure struct{ id, host string }

// WithErasure is an additional decision about an exact reviewed inventory.
// It never supplies the target, expands a different operation or bypasses
// any host, installation, lock, journal or identity check in Apply.
func WithErasure(ctx context.Context, id, host string) context.Context {
	return context.WithValue(ctx, erasureKey{}, erasure{id, host})
}

func checkErasure(ctx context.Context, p plan.Plan) error {
	approval, explicit := ctx.Value(erasureKey{}).(erasure)
	purge := p.Request.Action == "uninstall" && p.Request.Target == "purge"
	if purge != explicit || explicit && (approval.id != p.ID || approval.host != p.Host ||
		approval.host == "" || !p.Matches(approval.id)) {
		return errors.New("Erasure needs a separate decision naming the host and the exact reviewed inventory. Check uninstall all --purge --help.")
	}
	return nil
}
