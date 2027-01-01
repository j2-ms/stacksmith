package progress

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitOnlyNamesSlowAttendedPhases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := ""
		verbose := With(t.Context(), func(s string) { got += s })
		quiet := StepsOnly(verbose)
		ctx, cancel := context.WithCancel(quiet)
		defer cancel()
		slow := Wait(quiet, "slow")
		explained := Wait(verbose, "verbose")
		pipe := Wait(StepsOnly(t.Context()), "pipe")
		interrupted := Wait(ctx, "cancelled")
		fast := Wait(quiet, "fast")
		time.Sleep(time.Second)
		cancel()
		fast()
		if got != "" {
			t.Fatal(got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		slow()
		explained()
		pipe()
		interrupted()
		if got != "slow" {
			t.Fatal(got)
		}
	})
}

func TestWaitJoinsWriterBeforeReturning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, done := make(chan struct{}), false
		ctx := StepsOnly(With(t.Context(), func(string) {
			close(started)
			time.Sleep(time.Second)
			done = true
		}))
		finish := Wait(ctx, "slow")
		<-started
		finish()
		if !done {
			t.Fatal("decision could overtake progress")
		}
	})
}
