// Package sample generates log text for the log view's tests and
// benchmarks: Kubernetes-style timestamped lines, a mix of logfmt, JSON,
// klog, ANSI-coloured lines, long lines and some Unicode.
package sample

import (
	"fmt"
	"strings"
	"time"
)

// Line appends line i (with a timestamp when stamps).
func Line(b []byte, i int, stamps bool) []byte {
	if stamps {
		t := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC).Add(time.Duration(i) * 37 * time.Millisecond)
		b = t.AppendFormat(b, time.RFC3339Nano)
		b = append(b, ' ')
	}
	h := uint32(i) * 2654435761
	lv := [...]string{"info", "info", "info", "debug", "warn", "info", "error", "info"}[h%8]
	switch {
	case i%53 == 0:
		b = fmt.Appendf(b, "%s end-of-long-line", strings.Repeat("payload ", 120))
	case h%5 == 0:
		b = fmt.Appendf(b, `{"level":%q,"msg":"request done","id":%d,"path":"/api/v1/items/%d","took_ms":%d}`, lv, i, h%977, h%900)
	case h%5 == 1:
		color := map[string]string{"info": "32", "debug": "36", "warn": "33", "error": "1;31"}[lv]
		b = fmt.Appendf(b, "\x1b[%sm%-5s\x1b[0m \x1b[90mapp\x1b[0m handled request \x1b[1m#%d\x1b[0m in %dms", color, strings.ToUpper(lv), i, h%900)
	case h%17 == 3:
		b = fmt.Appendf(b, "level=%s msg=\"Größe überschritten — 文字 ✓\" id=%d", lv, i)
	default:
		b = fmt.Appendf(b, "level=%s msg=\"request\" method=GET path=/api/v1/items/%d status=%d took=%dms", lv, h%977, []int{200, 200, 201, 404, 500}[h%5], h%900)
	}
	return append(b, '\n')
}

// Lines returns n lines as one buffer.
func Lines(n int, stamps bool) []byte {
	b := make([]byte, 0, n*130)
	for i := range n {
		b = Line(b, i, stamps)
	}
	return b
}
