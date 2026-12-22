package testenv

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// CPU is the CPU time f takes on its own thread, whatever else the machine
// and the process do meanwhile.
func CPU(t testing.TB, f func()) time.Duration {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before := threadTime(t)
	f()
	return threadTime(t) - before
}

// threadTime reads CLOCK_THREAD_CPUTIME_ID: getrusage counts a thread in
// steps of a scheduler tick, up to 4 ms.
func threadTime(t testing.TB) time.Duration {
	t.Helper()
	const threadCPUTime = 3
	var ts syscall.Timespec
	if _, _, errno := syscall.RawSyscall(syscall.SYS_CLOCK_GETTIME, threadCPUTime, uintptr(unsafe.Pointer(&ts)), 0); errno != 0 {
		t.Fatal(errno)
	}
	return time.Duration(ts.Nano())
}
