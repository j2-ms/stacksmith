// Package progress reports phases only when the caller supplied a listener.
// Callers must use fixed messages and validated names, never tool output.
package progress

import (
	"context"
	"time"
)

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

// Wait names a slow phase without printing a line for every quick probe.
// The returned function joins the callback before the next phase or prompt.
// Verbose mode already identifies these checks as they begin.
func Wait(ctx context.Context, phase string) func() {
	if ctx.Value(stepsOnly{}) == nil {
		return func() {}
	}
	return IfSlow(ctx, phase)
}

// IfSlow also waits in verbose mode. Use it for local checks with no
// other progress messages, and finish before writing anything else.
func IfSlow(ctx context.Context, phase string) func() {
	if ctx.Value(key{}) == nil {
		return func() {}
	}
	done := make(chan struct{})
	timer := time.AfterFunc(2*time.Second, func() {
		defer close(done)
		if ctx.Err() == nil {
			Step(ctx, phase)
		}
	})
	return func() {
		if !timer.Stop() {
			<-done
		}
	}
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
