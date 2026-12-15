// Package podstreams adds the pod subresources the synthetic cluster lacks,
// exec and log, for the terminal spike. It is its own package so the
// other spikes, which import package core, do not need its dependencies
// (creack/pty).
package podstreams

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	remotecommandconsts "k8s.io/apimachinery/pkg/util/remotecommand"
)

// Options extend the fake cluster for the terminal spike.
type Options struct {
	// LocalShell lets `exec` into a fake pod start sh, bash or zsh from
	// PATH on this machine in a PTY, with a scrubbed environment (HOME is
	// the engine's temporary directory, no display, session bus or
	// kubeconfig), so real programs (vim, htop, less) can run through
	// klados' exec path. Off by default: only the built-in commands run.
	LocalShell bool
	// LogLines is the length of each container's log history (default
	// 2,000); LogRate the lines per second a followed log adds (default
	// 20).
	LogLines int
	LogRate  int
}

// Wrap serves the pod subresources the synthetic cluster lacks in front of
// it: exec (SPDY, remote command protocol v4, what client-go's SPDY
// executor in internal/exec speaks) and log (generated lines with follow,
// tailLines, timestamps and previous). home is where a local shell's HOME
// goes. Pass it as core.Options.Wrap.
func Wrap(opt Options) func(next http.Handler, home string) http.Handler {
	return func(next http.Handler, home string) http.Handler { return wrap(next, opt, home) }
}

func wrap(next http.Handler, opt Options, home string) http.Handler {
	if opt.LogLines <= 0 {
		opt.LogLines = 2000
	}
	if opt.LogRate <= 0 {
		opt.LogRate = 20
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// api v1 namespaces <ns> pods <name> <sub>
		if len(parts) == 7 && parts[0] == "api" && parts[1] == "v1" && parts[2] == "namespaces" && parts[4] == "pods" {
			switch parts[6] {
			case "exec":
				serveExec(w, r, opt, home)
				return
			case "log":
				serveLog(w, r, parts[3], parts[5], opt)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// --- exec ---

type termSize struct{ Width, Height uint16 }

func serveExec(w http.ResponseWriter, r *http.Request, opt Options, home string) {
	q := r.URL.Query()
	if _, err := httpstream.Handshake(r, w, []string{remotecommandconsts.StreamProtocolV4Name}); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	streams := make(chan httpstream.Stream, 8)
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
		streams <- s
		return nil
	})
	if conn == nil {
		return
	}
	defer conn.Close()
	conn.SetIdleTimeout(time.Hour)

	want := 2 // error, stdout
	if q.Get("stdin") == "true" {
		want++
	}
	tty := q.Get("tty") == "true"
	if tty {
		want++ // resize
	} else if q.Get("stderr") == "true" {
		want++
	}
	var stdin, stdout, errStream, resize httpstream.Stream
	timeout := time.After(10 * time.Second)
	for got := 0; got < want; got++ {
		select {
		case s := <-streams:
			switch s.Headers().Get(corev1.StreamType) {
			case corev1.StreamTypeStdin:
				stdin = s
			case corev1.StreamTypeStdout:
				stdout = s
			case corev1.StreamTypeError:
				errStream = s
			case corev1.StreamTypeResize:
				resize = s
			case corev1.StreamTypeStderr:
				defer s.Close()
			}
		case <-timeout:
			return
		case <-conn.CloseChan():
			return
		}
	}
	if stdout == nil || errStream == nil {
		return
	}
	sizes := make(chan termSize, 4)
	if resize != nil {
		go func() {
			defer close(sizes)
			dec := json.NewDecoder(resize)
			for {
				var sz termSize
				if dec.Decode(&sz) != nil {
					return
				}
				select {
				case sizes <- sz:
				default:
				}
			}
		}()
	} else {
		close(sizes)
	}
	argv := commandArgs(q["command"])
	runErr := runCommand(argv, stdin, stdout, sizes, opt, home)
	_ = stdout.Close()
	status := metav1.Status{Status: metav1.StatusSuccess}
	var exitErr *exec.ExitError
	switch {
	case errors.As(runErr, &exitErr):
		// What the kubelet reports; client-go turns it into an exit code.
		status = metav1.Status{Status: metav1.StatusFailure, Reason: remotecommandconsts.NonZeroExitCodeReason,
			Message: runErr.Error(), Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{
				{Type: remotecommandconsts.ExitCodeCauseType, Message: strconv.Itoa(exitErr.ExitCode())},
			}}}
	case runErr != nil:
		status = metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonInternalError, Message: runErr.Error()}
	}
	b, _ := json.Marshal(status)
	_, _ = errStream.Write(b)
	_ = errStream.Close()
	// Let the client read the status before the connection goes.
	select {
	case <-conn.CloseChan():
	case <-time.After(time.Second):
	}
}

// commandArgs drops a leading `env VAR=value...` (how internal/exec sets
// TERM) and keeps the variables.
func commandArgs(cmd []string) []string {
	if len(cmd) > 0 && cmd[0] == "env" {
		return cmd[1:]
	}
	return cmd
}

// runCommand runs a fake container's command: the built-in
// `klados-stream <MB>` (coloured output as fast as it is taken, for
// throughput), `klados-echo` (echoes input; a stand-in shell for tests),
// or with LocalShell a local sh, bash or zsh in a PTY.
func runCommand(argv []string, stdin io.Reader, stdout io.Writer, sizes <-chan termSize, opt Options, home string) error {
	var env []string
	for len(argv) > 0 && strings.Contains(argv[0], "=") {
		env = append(env, argv[0])
		argv = argv[1:]
	}
	if len(argv) == 0 {
		return fmt.Errorf("no command")
	}
	fields := strings.Fields(argv[0])
	switch fields[0] {
	case "klados-stream":
		mb := 64
		if len(fields) > 1 {
			mb, _ = strconv.Atoi(fields[1])
		}
		return StreamColored(stdout, int64(mb)<<20)
	case "klados-echo":
		if stdin == nil {
			return nil
		}
		_, err := io.Copy(stdout, stdin)
		return err
	case "sh", "bash", "zsh", "/bin/sh", "/bin/bash":
		if !opt.LocalShell {
			return fmt.Errorf("exec: %q: the fake cluster runs local shells only with LocalShell", fields[0])
		}
		return runLocalShell(filepath.Base(fields[0]), env, stdin, stdout, sizes, home)
	}
	return fmt.Errorf("exec: %q: executable file not found in the fake container", fields[0])
}

func runLocalShell(name string, env []string, stdin io.Reader, stdout io.Writer, sizes <-chan termSize, home string) error {
	path, err := shellPath(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	// No rc files: the machine's /etc/bashrc would reset PATH and put the
	// real user and host name in the prompt and title.
	var args []string
	prompt := "pod$ "
	switch name {
	case "bash":
		args = []string{"--noprofile", "--norc", "-i"}
		prompt = `\[\e[1;34m\]pod\[\e[0m\]:\[\e[33m\]\w\[\e[0m\]\$ `
	case "zsh":
		args = []string{"-f", "-i"}
	default:
		args = []string{"-i"}
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = home
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "SHELL=" + path, "USER=klados", "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"TMPDIR=" + home, "XDG_RUNTIME_DIR=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local/share"), "XDG_STATE_HOME=" + filepath.Join(home, ".local/state"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"), "PS1=" + prompt, "PROMPT=" + prompt, "HOSTNAME=pod",
	}, env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	size := &pty.Winsize{Cols: 80, Rows: 24}
	select {
	case sz, ok := <-sizes:
		if ok {
			size = &pty.Winsize{Cols: sz.Width, Rows: sz.Height}
		}
	case <-time.After(200 * time.Millisecond):
	}
	f, err := pty.StartWithAttrs(cmd, size, cmd.SysProcAttr)
	if err != nil {
		return err
	}
	stop, resized := make(chan struct{}), make(chan struct{})
	defer func() {
		close(stop)
		<-resized // Setsize must not race the Close
		_ = f.Close()
	}()
	go func() {
		defer close(resized)
		for {
			select {
			case sz, ok := <-sizes:
				if !ok {
					return
				}
				_ = pty.Setsize(f, &pty.Winsize{Cols: sz.Width, Rows: sz.Height})
			case <-stop:
				return
			}
		}
	}()
	if stdin != nil {
		go func() {
			_, _ = io.Copy(f, stdin)
			// The client went away: hang up, as a closed terminal does.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
		}()
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(stdout, f)
		close(done)
	}()
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	return err
}

// shellPath prefers the system's shell to the first one on PATH: a Nix
// development shell puts stdenv's bash first, which is built without
// readline (no line editing, prompts show \[ \]).
func shellPath(name string) (string, error) {
	for _, dir := range []string{"/run/current-system/sw/bin", "/usr/bin", "/bin"} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return exec.LookPath(name)
}

// StreamColored writes n bytes of coloured log-like output, as fast as w
// takes it (the throughput source).
func StreamColored(w io.Writer, n int64) error {
	bw := bufio.NewWriterSize(w, 32<<10)
	lv := []string{"\x1b[32mINFO\x1b[0m", "\x1b[33mWARN\x1b[0m", "\x1b[1;31mERROR\x1b[0m", "\x1b[36mDEBUG\x1b[0m"}
	var written int64
	for i := 0; written < n; i++ {
		k, err := fmt.Fprintf(bw, "\x1b[2m2026-12-15T10:%02d:%02d.%03dZ\x1b[0m %s \x1b[38;5;%dmhandler-%d\x1b[0m request id=%08d path=\x1b[38;2;%d;140;220m/api/v1/namespaces/default/pods/web-%d\x1b[0m took=%dms\r\n",
			i/60%60, i%60, i%1000, lv[i%4], 16+i%200, i%7, i, 80+i%170, i%997, i%900)
		if err != nil {
			return err
		}
		written += int64(k)
	}
	return bw.Flush()
}

// --- logs ---

func serveLog(w http.ResponseWriter, r *http.Request, ns, pod string, opt Options) {
	q := r.URL.Query()
	container := q.Get("container")
	if container == "" {
		container = "app"
	}
	follow := q.Get("follow") == "true"
	stamps := q.Get("timestamps") == "true"
	total := opt.LogLines
	if q.Get("previous") == "true" {
		total = 50
	}
	from := 0
	if t := q.Get("tailLines"); t != "" {
		if n, err := strconv.Atoi(t); err == nil && n < total {
			from = total - n
		}
	}
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	bw := bufio.NewWriterSize(w, 64<<10)
	start := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	var buf []byte
	line := func(i int) {
		buf = buf[:0]
		if stamps {
			buf = start.Add(time.Duration(i)*37*time.Millisecond).AppendFormat(buf, time.RFC3339Nano)
			buf = append(buf, ' ')
		}
		buf = AppendLogLine(buf, pod, container, i)
		buf = append(buf, '\n')
		_, _ = bw.Write(buf)
	}
	for i := from; i < total; i++ {
		line(i)
	}
	_ = bw.Flush()
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	if !follow {
		return
	}
	tick := time.NewTicker(time.Second / time.Duration(opt.LogRate))
	defer tick.Stop()
	ctx := r.Context()
	for i := total; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		line(i)
		if bw.Flush() != nil {
			return
		}
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}
}

// AppendLogLine generates line i of a container's log: a deterministic mix
// of what pods print (logfmt, JSON, klog, Go panics and stack traces, ANSI
// coloured lines, long lines, some Unicode), so search, filter and
// colours have something to work on.
func AppendLogLine(b []byte, pod, container string, i int) []byte {
	h := uint32(i)*2654435761 ^ uint32(len(pod))*40503
	lv := [...]string{"info", "info", "info", "debug", "warn", "info", "error", "info"}[h%8]
	switch {
	case container == "sidecar":
		return fmt.Appendf(b, "[proxy] %s upstream=web:8080 bytes=%d status=%d dur=%dms", lv, h%90000, []int{200, 200, 200, 404, 503}[h%5], h%400)
	case i%97 == 0:
		return fmt.Appendf(b, "goroutine %d [running]:\n\tmain.(*Server).handle(0xc000%06x)\n\t\t/app/server.go:%d +0x%x", i, h%0xffffff, 100+h%300, h%0xfff)
	case i%53 == 0:
		return fmt.Appendf(b, "%s %s", strings.Repeat("payload ", 120), "end-of-long-line")
	case h%5 == 0:
		return fmt.Appendf(b, `{"level":%q,"ts":%d,"msg":"request done","pod":%q,"id":%d,"path":"/api/v1/items/%d","took_ms":%d}`, lv, 1765000000+i, pod, i, h%977, h%900)
	case h%5 == 1:
		color := map[string]string{"info": "32", "debug": "36", "warn": "33", "error": "1;31"}[lv]
		return fmt.Appendf(b, "\x1b[%sm%-5s\x1b[0m \x1b[90m%s\x1b[0m handled request \x1b[1m#%d\x1b[0m in %dms", color, strings.ToUpper(lv), container, i, h%900)
	case h%5 == 2:
		return fmt.Appendf(b, "I1215 08:%02d:%02d.%06d       1 controller.go:%d] \"Reconciling\" object=\"default/web-%d\" generation=%d", i/60%60, i%60, h%1000000, 100+h%200, h%997, h%9)
	case h%17 == 3:
		return fmt.Appendf(b, "level=%s msg=\"Größe überschritten — 文字 ✓\" user=müller id=%d", lv, i)
	default:
		return fmt.Appendf(b, "level=%s msg=\"request\" method=GET path=/api/v1/items/%d status=%d took=%dms", lv, h%977, []int{200, 200, 201, 404, 500}[h%5], h%900)
	}
}
