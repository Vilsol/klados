package helm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
)

// redactedError is an error in other words.
type redactedError struct {
	text string
	err  error
}

func (e *redactedError) Error() string { return e.text }
func (e *redactedError) Unwrap() error { return e.err }

// discreet passes on what Helm logs without what the Secrets of the release hold.
type discreet struct {
	next slog.Handler
	*discreetState
}

type discreetState struct {
	redact atomic.Pointer[func(string) string]
	// why an uninstall failed: Helm logs it, and returns that it failed.
	why error
}

func (d *discreet) Enabled(context.Context, slog.Level) bool { return true }

func (d *discreet) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "uninstall: Failed to delete release" {
		r.Attrs(func(a slog.Attr) bool {
			if errs, ok := a.Value.Any().([]error); ok {
				d.why = errors.Join(errs...)
			}
			return true
		})
	}
	if d.next == nil || !d.next.Enabled(ctx, r.Level) {
		return nil
	}
	redact := func(s string) string { return s }
	if fn := d.redact.Load(); fn != nil {
		redact = *fn
	}
	out := slog.NewRecord(r.Time, r.Level, redact(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		if k := a.Value.Kind(); k == slog.KindAny || k == slog.KindString {
			a.Value = slog.StringValue(redact(fmt.Sprint(a.Value.Any())))
		}
		out.AddAttrs(a)
		return true
	})
	return d.next.Handle(ctx, out)
}

func (d *discreet) WithAttrs(attrs []slog.Attr) slog.Handler {
	if d.next == nil {
		return d
	}
	return &discreet{d.next.WithAttrs(attrs), d.discreetState}
}

func (d *discreet) WithGroup(name string) slog.Handler {
	if d.next == nil {
		return d
	}
	return &discreet{d.next.WithGroup(name), d.discreetState}
}
