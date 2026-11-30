package realtime

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Diagnostic logging of the engine (docs/REALTIME_REDESIGN.md, section 21):
// every line is slox.Debug with a message starting "rt.". Components ask
// DebugEnabled once, when they are built, and measure or collect nothing
// when it is false.

// DebugEnabled reports whether ctx's logger emits debug lines.
func DebugEnabled(ctx context.Context) bool { return slox.Enabled(ctx, slog.LevelDebug) }

// Ms is d in milliseconds, rounded to 0.01 ms, for log values.
func Ms(d time.Duration) float64 { return math.Round(float64(d)/1e4) / 100 }

// LogKey is how the debug log names a Store and its Source:
// context/gvr/namespace ("*" for all), then "?fieldSelector" when set.
func LogKey(k SourceKey) string {
	ns := k.Namespace
	if ns == "" {
		ns = "*"
	}
	s := k.Context + "/" + k.GVR + "/" + ns
	if k.FieldSelector != "" {
		s += "?" + k.FieldSelector
	}
	return s
}

var stateNames = [...]string{"UNSPECIFIED", "SYNCING", "LIVE", "RELISTING", "PARTIAL", "FORBIDDEN", "UNSUPPORTED",
	"POLLING", "DISCONNECTED", "TOO_LARGE", "ERROR", "INVALID_QUERY"}

// StateName is s as the debug log and the proto spell it.
func StateName(s SourceState) string {
	if s >= 0 && int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "UNKNOWN"
}

// LoadStats is what a Source measured over one snapshot, BeginReplace to
// EndReplace. A Source hands it to a Sink that implements LoadReporter just
// before EndReplace, and only while debug logging is on.
type LoadStats struct {
	// "watchlist" (a watch with sendInitialEvents), "list" (LIST, one
	// response or pages) or "poll" (a list-only API).
	Strategy        string
	ResourceVersion string
	Requests        int
	Items           int
	// Body bytes after decompression, and as they crossed the wire.
	Bytes     int64
	WireBytes int64
	// Requests whose response was gzip-compressed.
	Gzipped int
	// Time to response headers, summed over requests.
	TTFB time.Duration
	// Time blocked reading the response body from the network.
	Read time.Duration
	// Decode CPU time, summed over the decode workers.
	Decode time.Duration
	// Time blocked handing objects to the Sink (Store backpressure).
	SinkWait time.Duration
	// Time waiting on the client-side rate limiter.
	RateLimit time.Duration
	// From the first request to EndReplace.
	Wall time.Duration
}

// LoadReporter is implemented by Sinks that log a snapshot's totals.
type LoadReporter interface {
	ReportLoad(LoadStats)
}

// ProjectStats collects what Project spent, for the debug log. One goroutine
// owns it at a time.
type ProjectStats struct {
	Enrich time.Duration
	Cells  time.Duration
	// Missing counts, per cell id, objects whose expression found no value.
	Missing map[string]*MissingCells
}

type MissingCells struct {
	Count int
	// The first object and error seen since the counts were last taken.
	Example, Error string
}

// StatsProjector is implemented by Projectors that report into ProjectStats
// instead of logging each missing value; Stores use it while debug logging
// is on. Cells follow Projector.Project's rules, partial included.
type StatsProjector interface {
	ProjectWithStats(contextName, gvr string, cols *ColumnSet, obj *unstructured.Unstructured, partial *Partial, st *ProjectStats) []Cell
}
