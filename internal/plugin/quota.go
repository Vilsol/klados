package plugin

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Vilsol/slox"
)

// quota lets n through in each period.
type quota struct {
	n   int
	per time.Duration

	mu    sync.Mutex
	began time.Time
	used  int
}

// take is false when there is nothing left. missed is how many it turned away
// in the period that just ended.
func (q *quota) take() (ok bool, missed int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if now := time.Now(); now.Sub(q.began) >= q.per {
		missed = max(0, q.used-q.n)
		q.began, q.used = now, 0
	}
	q.used++
	return q.used <= q.n, missed
}

// guestLog writes what the guest logs. klados' log has what plugins changed, so
// a line of theirs must not look like another, nor push the others out.
type guestLog struct {
	ctx    context.Context
	plugin string
	lines  quota
}

func newGuestLog(ctx context.Context, plugin string) *guestLog {
	return &guestLog{ctx: ctx, plugin: plugin, lines: quota{n: 1000, per: 10 * time.Second}}
}

type logFunc func(ctx context.Context, msg string, args ...any)

func (l *guestLog) line(log logFunc, msg string) {
	ok, missed := l.lines.take()
	if missed > 0 {
		slox.Warn(l.ctx, fmt.Sprintf("plugin logs too much; %d lines were left out", missed), "plugin", l.plugin)
	}
	if ok {
		log(l.ctx, visible(msg), "plugin", l.plugin)
	}
}

// visible is s in one line, without what a user cannot see or a terminal obeys.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.In(r, unicode.C):
			return -1
		}
		return r
	}, s)
}

// Printable is a plugin's text for a terminal: its lines, without what would
// move the cursor or hide a part.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.In(r, unicode.C) {
			return -1
		}
		return r
	}, s)
}
