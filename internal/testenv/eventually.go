package testenv

import (
	"testing"
	"time"
)

// Eventually fails t unless cond holds within 30 s, a bound for a hang on a
// loaded machine. A machine that swaps stops the process for longer than
// that, in which nothing can come about: such a pause counts as 100 ms.
func Eventually(t testing.TB, what string, cond func() bool) {
	t.Helper()
	last, waited := time.Now(), time.Duration(0)
	for !cond() {
		if waited > 30*time.Second {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
		now := time.Now()
		waited += min(now.Sub(last), 100*time.Millisecond)
		last = now
	}
}
