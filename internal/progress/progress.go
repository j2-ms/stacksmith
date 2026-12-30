// Package progress reports phases only when the caller supplied a listener.
// Callers must use fixed messages and validated names, never tool output.
package progress

import "context"

type key struct{}
type stepsOnly struct{}

// Failure is a curated diagnosis that may be shown after dispatch. Use
// fixed text or validated labels only. Never convert a raw error, child
// process diagnostic or private record to Failure.
type Failure string

func (f Failure) Error() string { return string(f) }

func With(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, key{}, report)
}

func Report(ctx context.Context, message string) {
	if ctx.Value(stepsOnly{}) == nil {
		Step(ctx, message)
	}
}

// StepsOnly hides individual probes while keeping installation phases
// visible. Findings and failures are returned separately by the caller.
func StepsOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, stepsOnly{}, true)
}

func Step(ctx context.Context, message string) {
	if report, ok := ctx.Value(key{}).(func(string)); ok {
		report(message)
	}
}
