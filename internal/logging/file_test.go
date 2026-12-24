package logging

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	"helm.sh/helm/v4/pkg/chart/common/util"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// toFile is ToFile in dir, without the lines on the stderr of the test.
func toFile(t *testing.T, dir string) (context.Context, *File) {
	t.Helper()
	before, state := slog.Default(), xdg.StateHome
	flags, out := log.Flags(), log.Writer()
	xdg.StateHome = dir
	ctx, f := ToFile(slox.Into(t.Context(), slog.New(slog.DiscardHandler)), "klados")
	t.Cleanup(func() {
		f.Close(nil)
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		slog.SetDefault(before)
		log.SetFlags(flags)
		log.SetOutput(out)
		xdg.StateHome = state
	})
	return ctx, f
}

func onDisk(f *File) *disk { return f.out.(scrubbed).WriteCloser.(*disk) }

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	return string(data)
}

var record = regexp.MustCompile(`^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}(Z|[+-]\d\d:\d\d) level=[A-Z]+ msg=("(\\.|[^"\\])*"|[^ "]+)( [^ =]+=("(\\.|[^"\\])*"|[^ "]*))*$`)

// wholeLines are the records of the file. It fails for a line that is none.
func wholeLines(t *testing.T, path string) (lines []string) {
	t.Helper()
	for line := range strings.Lines(read(t, path)) {
		if line == "\n" {
			continue
		}
		if !strings.HasSuffix(line, "\n") || !record.MatchString(strings.TrimSuffix(line, "\n")) {
			t.Fatalf("not a whole record: %.200q", line)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestFile_BeginsWithTheVersionOfTheRelease(t *testing.T) {
	release = "1.2.3-rc.1"
	t.Cleanup(func() { release = "" })
	_, f := toFile(t, t.TempDir())
	f.Close(nil)
	testza.AssertContains(t, wholeLines(t, f.Path())[0], " version=1.2.3-rc.1\n")
}

func TestFile_HasEveryRecordInOnePlainLine(t *testing.T) {
	dir := t.TempDir()
	ctx, f := toFile(t, dir)
	testza.AssertEqual(t, filepath.Join(dir, "klados", "klados.log"), f.Path())
	slox.Warn(ctx, "two\nlines \x1b[31mred", "error", errors.New("a\nb"), "n", 3)
	log.Print("from net/http")
	slox.Debug(ctx, "not at this level")
	f.Close(nil)

	lines := wholeLines(t, f.Path())
	testza.AssertLen(t, lines, 4)
	testza.AssertContains(t, lines[0], `msg="klados started" os=`+runtime.GOOS)
	testza.AssertContains(t, lines[1], `level=WARN msg="two\nlines \x1b[31mred" error="a\nb" n=3`)
	testza.AssertContains(t, lines[2], `msg="from net/http"`)
	testza.AssertContains(t, lines[3], `msg="klados ended"`)
	if runtime.GOOS != "windows" {
		at, err := os.Stat(f.Path())
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, os.FileMode(0o600), at.Mode())
	}
}

func TestFile_SaysWhyKladosEnded(t *testing.T) {
	_, f := toFile(t, t.TempDir())
	f.Close(errors.New("loading config: no such luck"))
	f.Close(nil)
	lines := wholeLines(t, f.Path())
	testza.AssertContains(t, lines[len(lines)-1], `level=ERROR msg="klados ended" error="loading config: no such luck"`)
}

func TestFile_FollowsTheLevel(t *testing.T) {
	t.Setenv("KLADOS_LOG_LEVEL", "debug")
	ctx, f := toFile(t, t.TempDir())
	slox.Debug(ctx, "a detail")
	f.Close(nil)
	testza.AssertContains(t, read(t, f.Path()), "level=DEBUG msg=\"a detail\"")
}

func TestFile_CutsALongLine(t *testing.T) {
	ctx, f := toFile(t, t.TempDir())
	slox.Info(ctx, strings.Repeat("ž", maxLine))
	f.Close(nil)
	line := strings.Split(read(t, f.Path()), "\n")[1]
	testza.AssertTrue(t, len(line) < maxLine && strings.HasSuffix(line, "ž… (the line was longer)"), line[len(line)-40:])
}

func TestFile_LeavesOutWhatLibrariesQuote(t *testing.T) {
	ctx, f := toFile(t, t.TempDir())
	config := clientcmdapi.NewConfig()
	config.Clusters["c"] = &clientcmdapi.Cluster{Server: "https://cluster.example:6443", ProxyURL: "http://me:hunt%er2/3@proxy.example:3128"}
	config.Contexts["c"] = &clientcmdapi.Context{Cluster: "c"}
	_, err := clientcmd.NewDefaultClientConfig(*config, &clientcmd.ConfigOverrides{CurrentContext: "c"}).ClientConfig()
	testza.AssertContains(t, err.Error(), "hunt%er2")
	slox.Warn(ctx, "proxy", "error", err)
	for _, proxy := range []string{`http://CORP\me:hunter2@proxy.example:3128`, `me:hunter2@proxy.example:3128`, `http://me:hun"ter 2@proxy.example:3128`} {
		config.Clusters["c"].ProxyURL = proxy
		_, err = clientcmd.NewDefaultClientConfig(*config, &clientcmd.ConfigOverrides{CurrentContext: "c"}).ClientConfig()
		testza.AssertNotNil(t, err, proxy)
		slox.Warn(ctx, "proxy", "error", err)
	}
	_, err = url.Parse(`http://CORP\me:hunter2@proxy.example:3128`)
	testza.AssertContains(t, err.Error(), "hunter2")
	slox.Warn(ctx, "address", "error", err)
	// What a chart changes of a Job, and a password without quotes: Helm logs the answer.
	template := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"env": []any{map[string]any{"name": "PASSWORD", "value": "hunter2"}}}}}}
	slox.Warn(ctx, "job", "error", field.Invalid(field.NewPath("spec", "template"), template, "field is immutable"))
	slox.Warn(ctx, "pod", "error", "spec: Forbidden: pod updates may not change fields other than these\n  core.PodSpec{\n- Env: {{Name: \"PASSWORD\", Value: \"hunter2\"}},\n}")
	slox.Warn(ctx, "secret", "error", "failed to create typed patch object (a/s; /v1, Kind=Secret): .stringData.password: expected string, got &value.valueUnstructured{Value:hunter2}")
	slox.Warn(ctx, "chart", "error", `Get "https://bucket.example/chart?X-Amz-Date=1&X-Amz-Signature=hunter2": EOF`)
	_, err = clientcmd.Load([]byte("users:\n- name: a\n  user:\n    password: *hunter2\n"))
	testza.AssertContains(t, err.Error(), "hunter2")
	slox.Warn(ctx, "alias", "error", err)
	_, _, err = unstructured.UnstructuredJSONScheme.Decode([]byte(`{"apiVersion":"v1","data":{"password":"hunter2"}}`), nil, nil)
	testza.AssertContains(t, err.Error(), "hunter2")
	slox.Warn(ctx, "object", "error", err)
	slox.Warn(ctx, "window", "error", "GET http://127.0.0.1:4000/?a=1&token=hunter2&b=2 failed")
	_, err = util.CoalesceValues(&chart.Chart{Metadata: &chart.Metadata{Name: "web"}, Values: map[string]any{
		"one": map[string]any{"auth": "hunter2 (old)"}, "two": map[string]any{"auth": map[string]any{"password": "hunter2"}},
	}}, map[string]any{"one": map[string]any{"auth": map[string]any{"a": 1}}, "two": map[string]any{"auth": "none"}})
	testza.AssertNoError(t, err)
	slox.Info(ctx, "kept", "url", "https://prometheus.example/api?query=up", "image", "registry.example/web@sha256:0123")
	f.Close(nil)

	file := read(t, f.Path())
	testza.AssertNotContains(t, file, "hunt")
	for _, kept := range []string{
		`invalid 'proxy-url' …`, `parse \"http://…@proxy.example:3128\": net/url: invalid userinfo`, `unknown anchor '…' referenced`, `?a=1&token=…&b=2 failed`,
		`error="Object 'Kind' is missing in '…`, `error="spec.template: Invalid value: {…`, `fields other than these\n  core.PodSpec{…`,
		`.stringData.password: expected string, got &value.valueUnstructured{…`, `?X-Amz-Date=1&X-Amz-Signature=…\": EOF`,
		`msg="warning: destination for web.one.auth is a table. Ignoring non-table value (…`, `for web.two.auth (…`,
		`url="https://prometheus.example/api?query=up" image=registry.example/web@sha256:0123`,
	} {
		testza.AssertContains(t, file, kept)
	}
}

func TestDisk_KeepsOneOldFile(t *testing.T) {
	d, err := openFree(t.TempDir(), "klados")
	testza.AssertNoError(t, err)
	defer func() { _ = d.Close() }()
	d.max = 100
	for n := range 100 {
		_, err := fmt.Fprintf(d, "line %d\n", n)
		testza.AssertNoError(t, err)
	}
	all := read(t, d.old) + read(t, d.path)
	testza.AssertTrue(t, strings.HasSuffix(all, "line 98\nline 99\n"))
	testza.AssertTrue(t, len(read(t, d.old)) > 80 && len(read(t, d.old)) <= 100 && len(read(t, d.path)) <= 100)
	for n, line := range strings.Split(strings.TrimSpace(all), "\n") {
		testza.AssertEqual(t, fmt.Sprintf("line %d", 100-strings.Count(all, "\n")+n), line)
	}
	files, err := os.ReadDir(filepath.Dir(d.path))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, files, 4) // and the lock, and the one for a crash
}

// The old file cannot be replaced: a folder is in its place, as a program that has
// it open would be on Windows.
func TestDisk_StaysSmallIfItCannotSetTheOldFileAside(t *testing.T) {
	d, err := openFree(t.TempDir(), "klados")
	testza.AssertNoError(t, err)
	defer func() { _ = d.Close() }()
	d.max = 100
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(d.old, "in the way"), 0o700))
	for n := range 100 {
		_, err := fmt.Fprintf(d, "line %d\n", n)
		testza.AssertNoError(t, err)
	}
	testza.AssertTrue(t, len(read(t, d.path)) <= 100)
	testza.AssertTrue(t, strings.HasSuffix(read(t, d.path), "line 99\n"))
}

func TestDisk_ComesBackWhenItWasRemovedOrReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	d, err := openFree(filepath.Join(t.TempDir(), "klados"), "klados")
	testza.AssertNoError(t, err)
	defer func() { _ = d.Close() }()
	say := func(line string) {
		t.Helper()
		_, err := io.WriteString(d, line)
		testza.AssertNoError(t, err)
	}
	say("1\n")
	testza.AssertNoError(t, os.Remove(d.path))
	say("2\n")
	testza.AssertEqual(t, "2\n", read(t, d.path))

	testza.AssertNoError(t, os.RemoveAll(filepath.Dir(d.path)))
	say("3\n")
	testza.AssertEqual(t, "3\n", read(t, d.path))

	// An editor that saves writes another file.
	testza.AssertNoError(t, os.WriteFile(d.path+".new", []byte("no end"), 0o600))
	testza.AssertNoError(t, os.Rename(d.path+".new", d.path))
	say("4\n")
	testza.AssertEqual(t, "no end\n4\n", read(t, d.path))

	// What is there now is no file. Nothing waits, and it works again after.
	testza.AssertNoError(t, os.Remove(d.path))
	testza.AssertNoError(t, os.Mkdir(d.path, 0o700))
	_, err = io.WriteString(d, "5\n")
	testza.AssertNotNil(t, err)
	testza.AssertNoError(t, os.Remove(d.path))
	say("6\n")
	testza.AssertEqual(t, "6\n", read(t, d.path))
}

func TestFile_NoFolderToWriteIsNoFailure(t *testing.T) {
	inTheWay := filepath.Join(t.TempDir(), "file")
	testza.AssertNoError(t, os.WriteFile(inTheWay, nil, 0o600))
	ctx, f := toFile(t, inTheWay)
	testza.AssertEqual(t, "", f.Path())
	slox.Info(ctx, "goes on")
	f.Close(nil)
}

type outFunc func([]byte) (int, error)

func (o outFunc) Write(p []byte) (int, error) { return o(p) }
func (o outFunc) Close() error                { return nil }

func TestFile_AFloodLeavesRoomForTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var written, flood, left int
		var rest []string
		f := newFile("", outFunc(func(p []byte) (int, error) {
			line := string(p)
			written += len(p)
			switch n := 0; {
			case strings.Contains(line, "msg=again"):
				flood++
			case strings.Contains(line, "left out"):
				_, err := fmt.Sscanf(line[strings.LastIndex(line, " ")+1:], "lines=%d", &n)
				testza.AssertNoError(t, err)
				left += n
			default:
				rest = append(rest, line)
			}
			return len(p), nil
		}))
		go f.run()
		logger := slog.New(slog.NewTextHandler(f, nil))
		const seconds = 300
		for n := range seconds * 1000 {
			logger.Warn("again")
			if n == seconds*900 {
				logger.Error("something else")
			}
			time.Sleep(time.Millisecond)
		}
		f.Close(nil)
		testza.AssertEqual(t, seconds*1000, flood+left)
		testza.AssertTrue(t, written < atOnce+(seconds+30)*perSecond, written)
		testza.AssertLen(t, rest, 2) // and the last line
		testza.AssertContains(t, rest[0], "something else")
	})
}

func TestFile_NobodyWaitsForTheDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := make(chan struct{})
		f := newFile("", outFunc(func(p []byte) (int, error) { <-stuck; return len(p), nil }))
		go f.run()
		logger := slog.New(slog.NewTextHandler(f, nil))
		before := time.Now()
		for range 3 * waiting {
			logger.Info("line")
		}
		testza.AssertEqual(t, before, time.Now())
		testza.AssertTrue(t, f.left.Load() >= 2*waiting-1)
		f.Close(nil)
		testza.AssertEqual(t, endWithin, time.Since(before))
		close(stuck)
	})
}

func TestFile_CountsWhatAFullDiskRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		full, out := true, strings.Builder{}
		var mu sync.Mutex
		f := newFile("", outFunc(func(p []byte) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			if full {
				return 0, errors.New("no space left on device")
			}
			return out.Write(p)
		}))
		go f.run()
		logger := slog.New(slog.NewTextHandler(f, nil))
		for range 7 {
			logger.Info("line")
		}
		time.Sleep(2 * countEvery)
		mu.Lock()
		full = false
		mu.Unlock()
		logger.Info("again")
		f.Close(nil)
		testza.AssertContains(t, out.String(), "msg=again")
		testza.AssertContains(t, out.String(), "lines=7\n")
	})
}

// inChild has the test binary run TestChild with this job, logging into dir, as
// another process.
func inChild(t *testing.T, dir, job string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChild$")
	cmd.Env = append(os.Environ(), "KLADOS_TEST_LOG_DIR="+dir, "KLADOS_TEST_LOG_JOB="+job)
	return cmd
}

var childJobs = map[string]func(ctx context.Context, f *File){
	"panic": func(context.Context, *File) { panic("the reason") },
	"quotes": func(context.Context, *File) {
		panic(fmt.Errorf("Get \"http://me:hunter2@proxy.example:3128/?token=hunter2\": %w", errors.New("pods \"a\" is invalid: spec: Forbidden: pod updates may not change\n  core.PodSpec{\n- Env: {{Name: \"PASSWORD\", Value: \"hunter2\"}},\n  }")))
	},
	"thrown": func(context.Context, *File) { new(sync.Mutex).Unlock() },
	"turned": func(ctx context.Context, f *File) {
		onDisk(f).max = 2000
		many(ctx, f, "child")
		panic("while the file is turned")
	},
	"lines": func(ctx context.Context, f *File) {
		onDisk(f).max = 100_000
		fmt.Println("ready")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		many(ctx, f, "child")
		f.Close(nil)
	},
}

// many logs 2000 lines no faster than they are written.
func many(ctx context.Context, f *File, who string) {
	for n := range 2000 {
		slox.Info(ctx, "one of many", "who", who, "n", n)
		for len(f.lines) > waiting/2 {
			time.Sleep(time.Millisecond)
		}
	}
}

func TestChild(t *testing.T) {
	dir := os.Getenv("KLADOS_TEST_LOG_DIR")
	if dir == "" {
		t.Skip("run by other tests, in a process of its own")
	}
	ctx, f := toFile(t, dir)
	ended := make(chan struct{})
	// Of its own, as a panic in the test's goroutine runs the cleanup first.
	go func() {
		childJobs[os.Getenv("KLADOS_TEST_LOG_JOB")](ctx, f)
		close(ended)
	}()
	<-ended
}

func TestFile_HasWhatGoSaidInACrash(t *testing.T) {
	for job, says := range map[string]string{
		"panic": "panic: the reason",
		// The runtime says "fatal error: sync: unlock of unlocked mutex" on stderr only.
		"thrown": "internal/sync.fatal(",
		"turned": "panic: while the file is turned",
		"quotes": "panic: ",
	} {
		dir := t.TempDir()
		out, err := inChild(t, dir, job).CombinedOutput()
		testza.AssertNotNil(t, err)
		testza.AssertContains(t, string(out), says) // on stderr as before
		crash := filepath.Join(dir, "klados", "klados.crash.log")
		testza.AssertContains(t, read(t, crash), says)
		log, _ := os.ReadFile(filepath.Join(dir, "klados", "klados.log")) // missing in the moment that the file is turned
		testza.AssertNotContains(t, string(log), "goroutine", job)

		_, f := toFile(t, dir)
		f.Close(nil)
		file := read(t, f.Path())
		testza.AssertContains(t, file, says, job)
		testza.AssertRegexp(t, `(?m)^time=\S+ level=ERROR msg="klados crashed" reason=.*\ngoroutine \d+ (gp=\S+ m=\S+ (mp=\S+ )?)?\[`, file, job)
		testza.AssertContains(t, file, "file_test.go:", job)
		testza.AssertNotContains(t, file, "hunter2", job)
		testza.AssertEqual(t, "", read(t, crash), "it is in the log")
		if job == "quotes" {
			testza.AssertContains(t, file, `reason="panic: Get \"http://…@proxy.example:3128/?token=…\": pods \"a\" is invalid: spec: Forbidden: pod updates may not change\n\t  core.PodSpec{…`)
		}

		_, f = toFile(t, dir)
		f.Close(nil)
		testza.AssertEqual(t, 1, strings.Count(read(t, f.Path()), "klados crashed"), "once")
	}
}

// The log cannot be written, so what Go said stays.
func TestFile_KeepsACrashThatItCannotTakeIn(t *testing.T) {
	crash := filepath.Join(t.TempDir(), "klados.crash.log")
	testza.AssertNoError(t, os.WriteFile(crash, []byte("panic: the reason\n\ngoroutine 1 [running]:\n"), 0o600))
	full := errors.New("no space left on device")
	newFile("", outFunc(func([]byte) (int, error) { return 0, full })).crashed(crash)
	testza.AssertContains(t, read(t, crash), "the reason")

	var out strings.Builder
	newFile("", outFunc(out.Write)).crashed(crash)
	testza.AssertContains(t, out.String(), `reason="panic: the reason"`+"\ngoroutine 1 [running]:\n")
	testza.AssertEqual(t, "", read(t, crash))
}

func TestFile_TwoProcessesEachHaveTheirOwn(t *testing.T) {
	dir := t.TempDir()
	ctx, f := toFile(t, dir)
	onDisk(f).max = 100_000
	child := inChild(t, dir, "lines")
	in, err := child.StdinPipe()
	testza.AssertNoError(t, err)
	out, err := child.StdoutPipe()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, child.Start())
	for said := bufio.NewScanner(out); said.Scan() && said.Text() != "ready"; {
	}
	_, err = io.WriteString(in, "go\n")
	testza.AssertNoError(t, err)
	many(ctx, f, "parent")
	f.Close(nil)
	testza.AssertNoError(t, child.Wait())

	for who, name := range map[string]string{"parent": "klados", "child": "klados-2"} {
		path := filepath.Join(dir, "klados", name)
		for _, lines := range [][]string{wholeLines(t, path+".old.log"), wholeLines(t, path+".log")} {
			testza.AssertTrue(t, len(lines) > 1, name)
			for _, line := range lines {
				if strings.Contains(line, "one of many") {
					testza.AssertContains(t, line, "who="+who)
				}
			}
		}
		testza.AssertContains(t, read(t, path+".log"), "n=1999\n")
	}

	// Whoever comes next takes the first that is free, and goes on in it.
	_, next := toFile(t, dir)
	testza.AssertEqual(t, f.Path(), next.Path())
}
