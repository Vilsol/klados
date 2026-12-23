package plugin

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
)

func TestBudget_EndsOnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctx, cancel := withBudget(t.Context(), 250*time.Millisecond)
		defer cancel()
		end, _ := ctx.Deadline()
		testza.AssertEqual(t, 250*time.Millisecond, end.Sub(start))
		<-ctx.Done()
		testza.AssertEqual(t, 250*time.Millisecond, time.Since(start))
		testza.AssertEqual(t, context.DeadlineExceeded, ctx.Err())

		ctx, cancel = withBudget(t.Context(), time.Second)
		cancel()
		testza.AssertEqual(t, context.Canceled, ctx.Err())
	})
}

// A process that was stopped finds the timer due once, however long that was.
func TestBudget_APauseTakesOneTick(t *testing.T) {
	ctx, cancel := withBudget(t.Context(), time.Hour)
	defer cancel()
	for range budgetTicks - 1 {
		ctx.pass()
		testza.AssertNoError(t, ctx.Err())
	}
	ctx.pass()
	testza.AssertEqual(t, context.DeadlineExceeded, ctx.Err())
}
