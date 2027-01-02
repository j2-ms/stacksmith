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
		local := IfSlow(verbose, "local")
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
		local()
		explained()
		pipe()
		interrupted()
		if len(got) != 2 {
			t.Fatal("only slow attended phases should report progress")
		}
		phases := map[string]bool{<-got: true, <-got: true}
		if !phases["slow"] || !phases["local"] {
			t.Fatalf("unexpected phases: %v", phases)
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
