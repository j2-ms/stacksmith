// Package progress reports phases only when the caller supplied a listener.
// Callers must use fixed messages and validated names, never tool output.
package progress

import "context"

type key struct{}

func With(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, key{}, report)
}

func Report(ctx context.Context, message string) {
	if report, ok := ctx.Value(key{}).(func(string)); ok {
		report(message)
	}
}
