package logging

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
)

const (
	// maxSize is of the file, beside which one older one is kept.
	maxSize = 5 << 20
	maxLine = 8 << 10
	// maxCrash is of what Go says in a crash. The goroutine that crashed comes first.
	maxCrash = 1 << 20
	// waiting lines are kept while the disk is slow.
	waiting = 1024
	// Each level may write atOnce bytes in one go, and perSecond after that: a loop
	// that logs without end takes 40 minutes to push out what was there before.
	atOnce     = 1 << 20
	perSecond  = 4 << 10
	countEvery = 10 * time.Second
	// endWithin is how long Close waits for the disk.
	endWithin = 2 * time.Second
)

// File is the log of an app that was started from a menu, where nobody sees
// stderr. It has what stderr has, one record in one line without colours, and
// what Go said when the process before crashed. Whoever logs never waits for the disk:
// what there is no room for is left out and counted.
type File struct {
	path  string
	out   io.WriteCloser
	lines chan []byte
	left  atomic.Int64
	// room is by the first letter of the level. The handler calls Write under its
	// lock, which guards this too.
	room  map[byte]*bucket
	stop  sync.Once
	end   chan error
	ended chan struct{}
}

// ToFile makes what is logged from now on go into name.log in the state folder
// too, or into name-2.log if another process has that one. Without a file that
// can be written it says so on stderr and gives nil, which has no Path.
func ToFile(ctx context.Context, name string) (context.Context, *File) {
	d, err := openFree(filepath.Join(xdg.StateHome, "klados"), name)
	if err != nil {
		slox.Warn(ctx, "there is no log file", "error", err)
		return ctx, nil
	}
	f := newFile(d.path, d)
	f.crashed(d.crash)
	_ = f.say(slog.LevelInfo, "klados started", about()...)
	go f.run()
	level, _ := levelFromEnv()
	logger := slog.New(slog.NewMultiHandler(slox.From(ctx).Handler(), slog.NewTextHandler(f, &slog.HandlerOptions{Level: level})))
	slog.SetDefault(logger)
	return slox.Into(ctx, logger), f
}

func newFile(path string, out io.WriteCloser) *File {
	return &File{path: path, out: scrubbed{out}, lines: make(chan []byte, waiting), room: map[byte]*bucket{}, end: make(chan error, 1), ended: make(chan struct{})}
}

// Path is where the file is, "" for none.
func (f *File) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

// Close writes what is waiting, and as the last line why klados ends. A log
// without that line is of a klados that was killed or crashed.
func (f *File) Close(why error) {
	if f == nil {
		return
	}
	f.stop.Do(func() { f.end <- why })
	select {
	case <-f.ended:
	case <-time.After(endWithin):
	}
}

// Write is for the handler, which calls it with one whole line.
func (f *File) Write(line []byte) (int, error) {
	size := len(line)
	line = short(line)
	_, level, _ := bytes.Cut(line, []byte("level="))
	of := f.room[level[0]]
	if of == nil {
		of = &bucket{room: atOnce, at: time.Now()}
		f.room[level[0]] = of
	}
	if !of.take(len(line)) {
		f.left.Add(1)
		return size, nil
	}
	select {
	case f.lines <- bytes.Clone(line):
	default:
		f.left.Add(1)
	}
	return size, nil
}

func (f *File) run() {
	defer close(f.ended)
	defer func() { _ = f.out.Close() }()
	every := time.NewTicker(countEvery)
	defer every.Stop()
	for {
		select {
		case line := <-f.lines:
			f.write(line)
		case <-every.C:
			f.count()
		case why := <-f.end:
			for len(f.lines) > 0 {
				f.write(<-f.lines)
			}
			f.count()
			if why != nil {
				_ = f.say(slog.LevelError, "klados ended", "error", why)
			} else {
				_ = f.say(slog.LevelInfo, "klados ended")
			}
			return
		}
	}
}

func (f *File) write(line []byte) {
	if _, err := f.out.Write(line); err != nil {
		f.left.Add(1)
	}
}

// count says how many lines are missing.
func (f *File) count() {
	n := f.left.Load()
	if n > 0 && f.say(slog.LevelWarn, "lines were left out here: too many at once, or the file could not be written", "lines", n) == nil {
		f.left.Add(-n)
	}
}

// say writes a line of the file's own, which stderr does not have.
func (f *File) say(level slog.Level, msg string, args ...any) error {
	return f.sayOf(time.Now(), level, msg, args...)
}

func (f *File) sayOf(at time.Time, level slog.Level, msg string, args ...any) error {
	r := slog.NewRecord(at, level, msg, 0)
	r.Add(args...)
	return slog.NewTextHandler(f.out, nil).Handle(context.Background(), r)
}

// crashed takes in what Go wrote when the process before crashed. In a crash nobody
// can leave out what is private, so Go has a file of its own for that, which is
// emptied once the log has it. The reason is a record, as a value of several lines
// is recognized only in one.
func (f *File) crashed(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return
	}
	err = func() error {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		said, err := io.ReadAll(io.LimitReader(file, maxCrash))
		_ = file.Close()
		if err != nil {
			return err
		}
		reason, stacks, _ := strings.Cut("\n"+string(said), "\ngoroutine ")
		if err := f.sayOf(info.ModTime(), slog.LevelError, "klados crashed", "reason", strings.TrimSpace(reason)); err != nil {
			return err
		}
		if _, err := io.WriteString(f.out, "goroutine "+strings.TrimSpace(stacks)+"\n"); err != nil {
			return err
		}
		return os.Truncate(path, 0)
	}()
	if err != nil {
		_ = f.say(slog.LevelError, "klados crashed, and what Go said of it stays where it is", "file", path, "error", err)
	}
}

// private is what klados does not log itself, but errors and libraries may quote:
// credentials in an address (the token of the window's own URL, a signed address of
// a registry), those of a proxy that net/http or client-go cannot parse, a password
// that YAML took for an alias, an object that lacks its kind, the values that Helm
// merges (pkg/chart/common/util/coalesce.go), and what the API server repeats of an
// object that it refuses, such as the environment in the template of a Job, which
// Helm logs when an upgrade fails.
var private = regexp.MustCompile(`(://)(?:[^\s"\\]|\\+[^\s"\\])*(@)` +
	`|(?i:([?&][^\s"\\=&]*(?:token|key|secret|password|auth|sig)[^\s"\\=&]*=)[^\s"\\&]*)` +
	`|(unknown anchor ')[^']*(')` +
	`|(Object '(?:Kind|apiVersion)' is missing in '|warning: (?:cannot overwrite table with non table|destination) for [^(]*\(` +
	`|invalid (?:'proxy-url'|proxy address) |Invalid value: [\w.*&\[\]]*\{|core\.\w+\{|valueUnstructured\{).*`)

type scrubbed struct{ io.WriteCloser }

func (s scrubbed) Write(line []byte) (int, error) {
	return s.WriteCloser.Write(private.ReplaceAll(line, []byte("$1$3$4$6…$2$5")))
}

func about() []any {
	version := release
	if info, ok := debug.ReadBuildInfo(); ok && version == "" {
		version = info.Main.Version
	}
	return []any{"os", runtime.GOOS + "/" + runtime.GOARCH, "version", version}
}

func short(line []byte) []byte {
	const cut = "… (the line was longer)\n"
	if len(line) <= maxLine {
		return line
	}
	end := maxLine - len(cut)
	for !utf8.RuneStart(line[end]) {
		end--
	}
	return append(line[:end:end], cut...)
}

type bucket struct {
	room float64
	at   time.Time
}

func (b *bucket) take(n int) bool {
	now := time.Now()
	b.room = min(atOnce, b.room+now.Sub(b.at).Seconds()*perSecond)
	b.at = now
	if b.room < float64(n) {
		return false
	}
	b.room -= float64(n)
	return true
}

var errAllTaken = errors.New("other klados have all log files open")
