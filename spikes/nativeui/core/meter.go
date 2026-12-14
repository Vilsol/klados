package core

import (
	"fmt"
	"os"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FrameMeter measures frames the same way in both spikes. Per frame:
//   - build: CPU time the spike's own frame code took (view and layout,
//     text shaping included), started and ended by the spike;
//   - submit: time the toolkit took to hand the frame to the GPU after the
//     build (Gio: FrameEvent.Frame; go-gui does this after the view returns
//     and does not report it per frame, so it is 0 there);
//   - interval: time from the previous frame's end to this one's: the
//     presentation pacing while frames are drawn back to back (stress or
//     scroll test), the gap between redraws otherwise;
//   - heap bytes allocated by the whole process from the previous frame's
//     end to this one's (UI and engine alike; the same window in both
//     spikes).
//
// Stats cover the last second; a scroll test also keeps every frame of the
// run for its summary.
type FrameMeter struct {
	Refresh time.Duration // nominal refresh interval, for dropped frames

	frames  []sample
	last    time.Time
	allocs  [1]metrics.Sample
	alloc0  uint64
	record  bool
	history []sample
}

type sample struct {
	at                      time.Time
	build, submit, interval time.Duration
	allocated               uint64
}

// NewFrameMeter uses SPIKE_REFRESH_HZ (default 60) for dropped frames.
func NewFrameMeter() *FrameMeter {
	hz := 60.0
	if v, err := strconv.ParseFloat(os.Getenv("SPIKE_REFRESH_HZ"), 64); err == nil && v > 0 {
		hz = v
	}
	m := &FrameMeter{Refresh: time.Duration(float64(time.Second) / hz)}
	m.allocs[0].Name = "/gc/heap/allocs:bytes"
	return m
}

func (m *FrameMeter) heapAllocs() uint64 {
	metrics.Read(m.allocs[:])
	return m.allocs[0].Value.Uint64()
}

// Begin marks the start of a frame's build.
func (m *FrameMeter) Begin() time.Time { return time.Now() }

// End records a frame: build from start to built, submit from built to end.
func (m *FrameMeter) End(start, built, end time.Time) {
	s := sample{at: end, build: built.Sub(start), submit: end.Sub(built)}
	a := m.heapAllocs()
	if !m.last.IsZero() {
		s.interval = end.Sub(m.last)
		s.allocated = a - m.alloc0
	}
	m.alloc0 = a
	m.last = end
	m.frames = append(m.frames, s)
	cut := 0
	for cut < len(m.frames) && end.Sub(m.frames[cut].at) > time.Second {
		cut++
	}
	m.frames = m.frames[cut:]
	if m.record {
		m.history = append(m.history, s)
	}
}

// Record starts or stops keeping every frame (a scroll test).
func (m *FrameMeter) Record(on bool) {
	if on && !m.record {
		m.history = m.history[:0]
	}
	m.record = on
}

// FrameStats summarises frames.
type FrameStats struct {
	Frames                                int
	BuildAvg, BuildP95, BuildMax          time.Duration
	SubmitAvg, SubmitMax                  time.Duration
	IntervalAvg, IntervalP95, IntervalMax time.Duration
	Dropped                               int
	AllocAvg                              uint64
}

func summarise(frames []sample, refresh time.Duration) FrameStats {
	st := FrameStats{Frames: len(frames)}
	if len(frames) == 0 {
		return st
	}
	var builds, intervals []time.Duration
	var bsum, ssum, isum time.Duration
	var asum uint64
	for _, f := range frames {
		builds = append(builds, f.build)
		bsum += f.build
		ssum += f.submit
		asum += f.allocated
		st.SubmitMax = max(st.SubmitMax, f.submit)
		if f.interval > 0 {
			intervals = append(intervals, f.interval)
			isum += f.interval
			// A frame that took k refresh intervals to arrive missed k-1.
			if refresh > 0 {
				st.Dropped += max(int((f.interval+refresh/2)/refresh)-1, 0)
			}
		}
	}
	slices.Sort(builds)
	st.BuildAvg, st.BuildP95, st.BuildMax = bsum/time.Duration(len(builds)), pct(builds, 95), builds[len(builds)-1]
	st.SubmitAvg = ssum / time.Duration(len(frames))
	st.AllocAvg = asum / uint64(len(frames))
	if len(intervals) > 0 {
		slices.Sort(intervals)
		st.IntervalAvg, st.IntervalP95, st.IntervalMax = isum/time.Duration(len(intervals)), pct(intervals, 95), intervals[len(intervals)-1]
	}
	return st
}

func pct(sorted []time.Duration, p int) time.Duration {
	return sorted[min(len(sorted)*p/100, len(sorted)-1)]
}

// Stats is the last second.
func (m *FrameMeter) Stats() FrameStats { return summarise(m.frames, m.Refresh) }

// History is every frame since Record(true).
func (m *FrameMeter) History() FrameStats { return summarise(m.history, m.Refresh) }

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64)
}

// Lines formats stats for the corner readout.
func (s FrameStats) Lines() []string {
	return []string{
		fmt.Sprintf("build  %s ms avg  %s p95  %s max   submit %s avg %s max   %d KB alloc/frame",
			ms(s.BuildAvg), ms(s.BuildP95), ms(s.BuildMax), ms(s.SubmitAvg), ms(s.SubmitMax), s.AllocAvg/1024),
		fmt.Sprintf("frame interval  %s ms avg  %s p95  %s max   %d frames/s  %d dropped",
			ms(s.IntervalAvg), ms(s.IntervalP95), ms(s.IntervalMax), s.Frames, s.Dropped),
	}
}

// Mode is how the spike redraws, from the environment:
// SPIKE_STRESS=1 redraws every frame regardless of changes;
// SPIKE_SCROLLTEST=<rows per frame> (default 40 when set to 1) scrolls from
// the top to the end and back, drawing every frame, then prints a summary
// to stderr and returns to normal.
type Mode struct {
	Stress     bool
	ScrollStep int
}

func ModeFromEnv() Mode {
	m := Mode{Stress: os.Getenv("SPIKE_STRESS") == "1"}
	if v := os.Getenv("SPIKE_SCROLLTEST"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 1 {
			n = 40
		}
		m.ScrollStep = n
	}
	return m
}

// ScrollTest drives a scroll test: Next returns the first row to show this
// frame, or -1 before the View is live and after the test is over.
type ScrollTest struct {
	Step    int
	pos     int
	down    bool
	started bool
	Done    bool
}

// Active reports whether the test has started and not finished.
func (s *ScrollTest) Active() bool { return s.started && !s.Done && s.Step > 0 }

func (s *ScrollTest) Next(total, visible int, live bool) int {
	if s.Done || s.Step == 0 || total == 0 || (!s.started && !live) {
		return -1
	}
	last := max(total-visible, 0)
	switch {
	case !s.started:
		s.started, s.down, s.pos = true, true, 0
	case s.down:
		s.pos = min(s.pos+s.Step, last)
		if s.pos == last {
			s.down = false
		}
	default:
		s.pos = max(s.pos-s.Step, 0)
		if s.pos == 0 {
			s.Done = true
		}
	}
	return s.pos
}

// Summary is the line a finished scroll test prints.
func (s FrameStats) Summary(name string, windowsPerSecond float64) string {
	return fmt.Sprintf("SCROLLTEST %s frames=%d build_avg=%s build_p95=%s build_max=%s submit_avg=%s interval_avg=%s interval_p95=%s interval_max=%s dropped=%d alloc_per_frame_kb=%d view_windows_per_s=%.0f",
		name, s.Frames, ms(s.BuildAvg), ms(s.BuildP95), ms(s.BuildMax), ms(s.SubmitAvg), ms(s.IntervalAvg), ms(s.IntervalP95), ms(s.IntervalMax), s.Dropped, s.AllocAvg/1024, windowsPerSecond)
}

var graphics struct {
	at   time.Time
	info string
}

// GraphicsInfo says which GPU API and driver the process has loaded, from
// /proc/self/maps: what a toolkit dlopened, whatever it says about itself.
// Read at most every two seconds (the file is large).
func GraphicsInfo() string {
	if time.Since(graphics.at) < 2*time.Second {
		return graphics.info
	}
	graphics.at, graphics.info = time.Now(), graphicsInfo()
	return graphics.info
}

func graphicsInfo() string {
	raw, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		return "unknown"
	}
	maps := string(raw)
	has := func(s string) bool { return strings.Contains(maps, s) }
	var api string
	switch gl, vk := has("libGLESv2") || has("libGL.so") || has("libEGL"), has("libvulkan"); {
	case vk && !gl:
		api = "Vulkan"
	case gl && vk:
		api = "GL+Vulkan loaded"
	case gl:
		api = "EGL/GL"
	default:
		api = "CPU"
	}
	driver := "mesa"
	switch {
	case has("libnvidia-glcore") || has("libnvidia-eglcore") || has("libGLX_nvidia") || has("libnvidia-gpucomp"):
		driver = "nvidia"
	case has("llvmpipe") || has("libgallium") && os.Getenv("LIBGL_ALWAYS_SOFTWARE") == "1":
		driver = "mesa (software)"
	case !has("libgallium") && !has("_dri"):
		driver = "?"
	}
	return api + ", " + driver
}
