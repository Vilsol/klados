package testenv

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestEventually_APauseOfTheMachineIsNoTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		Eventually(t, "what comes after the pause", func() bool {
			asked++
			if asked == 1 {
				time.Sleep(time.Minute)
			}
			return asked == 100
		})
	})
}
