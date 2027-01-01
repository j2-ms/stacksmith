package progress

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitOnlyNamesSlowAttendedPhases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := make(chan string, 5)
		verbose := With(t.Context(), func(s string) { got <- s })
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
		if len(got) != 0 {
			t.Fatalf("early progress: %s", <-got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		slow()
		explained()
		pipe()
		interrupted()
		if len(got) != 1 || <-got != "slow" {
			t.Fatal("only the slow attended phase should report progress")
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
