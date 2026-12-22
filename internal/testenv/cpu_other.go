//go:build !linux

package testenv

import (
	"testing"
	"time"
)

// CPU is not available here.
func CPU(t testing.TB, _ func()) time.Duration {
	t.Helper()
	t.Skip("the CPU time of a thread is measured on Linux only")
	return 0
}
