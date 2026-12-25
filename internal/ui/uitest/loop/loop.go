//go:build !release

// Package loop is the UI goroutine of a test. It is not in uitest for the tests of
// what internal/server shows, which uitest starts.
package loop

import (
	"sync"
	"testing"
	"time"
)

// patience ends a wait that a bug made endless.
const patience = 30 * time.Second

// Loop is the UI goroutine of a test: the test's, while it is in Until or
// Drain. Post is a backend.Post.
type Loop struct {
	mu     sync.Mutex
	posted []func()
	wake   chan struct{}
}

func New() *Loop { return &Loop{wake: make(chan struct{}, 1)} }

func (l *Loop) Post(fn func()) {
	l.mu.Lock()
	l.posted = append(l.posted, fn)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Drain runs what was posted so far.
func (l *Loop) Drain() {
	l.mu.Lock()
	posted := l.posted
	l.posted = nil
	l.mu.Unlock()
	for _, fn := range posted {
		fn()
	}
}

// Until runs what is posted until done is true, which is asked after each
// time something ran. what names it for the failure.
func (l *Loop) Until(t testing.TB, what string, done func() bool) {
	t.Helper()
	late := time.After(patience)
	for l.Drain(); !done(); l.Drain() {
		select {
		case <-l.wake:
		case <-late:
			t.Fatalf("waited in vain for %s", what)
		}
	}
}
