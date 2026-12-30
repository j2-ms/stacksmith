package catalog

import (
	"context"
	"errors"
)

type selectionKey struct{}

// WithSelection carries the digest of the displayed descriptor, Compose
// file and template to the first protected plan. The selected root and ID
// are ordinary request arguments. Apply binds all three through the plan.
func WithSelection(ctx context.Context, digest string) context.Context {
	return context.WithValue(ctx, selectionKey{}, digest)
}

var ErrChanged = errors.New("The selected catalogue or app files changed or disappeared. Check the original source and choose the app again.")

func CheckSelection(ctx context.Context, e Entry) error {
	if want, ok := ctx.Value(selectionKey{}).(string); ok && (want == "" || e.Digest != want) {
		return ErrChanged
	}
	return nil
}
