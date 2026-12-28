package exec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/cluster"
)

// openShell opens a shell in process, over an executor that runs stream.
func openShell(t *testing.T, ctx context.Context, guard func(string) string, stream func(context.Context, remotecommand.StreamOptions) error) (*Manager, *Shell, *fakeExecutor) {
	t.Helper()
	checkNoGoroutineLeak(t)
	m := NewManager(&fakeProvider{conn: fakeConn()}, slox.Into(t.Context(), slog.Default()))
	m.SetGuard(guard)
	m.pollInterval = 10 * time.Millisecond
	exe := &fakeExecutor{stream: stream, finished: make(chan struct{})}
	m.newExecutor = func(*cluster.Connection, *execSession, []string) (remotecommand.Executor, error) { return exe, nil }
	sh, err := m.Open(ctx, "ctx", "ns", "pod", "c", "sh")
	testza.AssertNoError(t, err)
	t.Cleanup(sh.Close)
	return m, sh, exe
}

func anything(string) string { return "" }

func (m *Manager) open() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// Input, sizes and output, down to the last byte, and why it ended.
func TestShell_InputOutputAndEnd(t *testing.T) {
	failed := errors.New("exit code 3")
	m, sh, exe := openShell(t, t.Context(), anything, func(_ context.Context, opts remotecommand.StreamOptions) error {
		in := make([]byte, 5)
		_, _ = io.ReadFull(opts.Stdin, in)
		size := opts.TerminalSizeQueue.Next()
		_, _ = opts.Stdout.Write(append(in, byte('0'+size.Width), byte('0'+size.Height)))
		_, _ = opts.Stderr.Write(testPayload(100 << 10))
		return failed
	})
	sh.Resize(9, 9)
	sh.Resize(8, 2) // the last one counts
	n, err := sh.Write([]byte("hello"))
	testza.AssertTrue(t, n == 5 && err == nil)
	got, err := io.ReadAll(sh)
	testza.AssertErrorIs(t, err, failed)
	testza.AssertEqual(t, "hello82", string(got[:7]))
	testza.AssertTrue(t, bytes.Equal(testPayload(100<<10), got[7:]))
	waitClosed(t, exe.finished, "the stream")
	sh.Close()
	testza.AssertEqual(t, 0, m.open())
}

func TestShell_EndOfTheProgramIsEOF(t *testing.T) {
	_, sh, _ := openShell(t, t.Context(), anything, func(_ context.Context, opts remotecommand.StreamOptions) error {
		_, _ = opts.Stdout.Write([]byte("bye"))
		return nil
	})
	got, err := io.ReadAll(sh)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "bye", string(got))
	_, err = sh.Write([]byte("x"))
	testza.AssertNotNil(t, err, "nobody is there to read it")
}

// A program that writes faster than anybody reads waits, and Close, the ctx of
// the shell, the session's end and that of the manager each end it.
func TestShell_WhoNobodyReadsWaits(t *testing.T) {
	for name, end := range map[string]func(m *Manager, sh *Shell, cancel func()){
		"Close":        func(_ *Manager, sh *Shell, _ func()) { sh.Close() },
		"ctx":          func(_ *Manager, _ *Shell, cancel func()) { cancel() },
		"CloseSession": func(m *Manager, sh *Shell, _ func()) { m.CloseSession(sh.session.id) },
		"StopAll":      func(m *Manager, _ *Shell, _ func()) { m.StopAll() },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := &flood{}
			m, sh, exe := openShell(t, ctx, anything, f.run)
			f.waitBlocked(t)
			testza.AssertTrue(t, len(sh.out) <= execBufSize)
			_, err := sh.Read(make([]byte, 10))
			testza.AssertNoError(t, err)
			end(m, sh, cancel)
			waitClosed(t, exe.finished, "the stream")
			_, err = io.Copy(io.Discard, sh)
			testza.AssertErrorIs(t, err, context.Canceled)
			waitFor(t, "the session to go", func() bool { return m.open() == 0 })
		})
	}
}

// Read-only ends a shell in process as it does one behind a websocket: at once
// at the next input, which does not get there, and within the interval else.
func TestShell_ReadOnlyEndsIt(t *testing.T) {
	for name, typing := range map[string]bool{"at the next input": true, "by itself": false} {
		t.Run(name, func(t *testing.T) {
			var readOnly atomic.Bool
			var got lockedBuf
			m, sh, exe := openShell(t, t.Context(), func(string) string {
				if readOnly.Load() {
					return roReason
				}
				return ""
			}, readStdin(&got))
			_, err := sh.Write([]byte("ls"))
			testza.AssertNoError(t, err)
			waitFor(t, "the input", func() bool { return got.String() == "ls" })
			readOnly.Store(true)
			if typing {
				_, err := sh.Write([]byte("rm"))
				testza.AssertEqual(t, roReason, err.Error())
			}
			_, err = io.ReadAll(sh)
			var ended *EndedError
			testza.AssertTrue(t, errors.As(err, &ended) && ended.Reason == roReason)
			waitClosed(t, exe.finished, "the stream")
			testza.AssertEqual(t, "ls", got.String())

			_, err = m.Open(t.Context(), "ctx", "ns", "pod", "c", "sh")
			testza.AssertTrue(t, errors.As(err, &ended), "and no new one opens")
			waitFor(t, "the session to go", func() bool { return m.open() == 0 })
		})
	}
}

// A program that asks the terminal and never reads what it says gets no more of
// it; what the user types is kept.
func TestShell_AnswersThatNobodyReads(t *testing.T) {
	release := make(chan struct{})
	got := make(chan int, 1)
	_, sh, _ := openShell(t, t.Context(), anything, func(ctx context.Context, opts remotecommand.StreamOptions) error {
		<-release
		all, _ := io.ReadAll(opts.Stdin)
		got <- len(all)
		return nil
	})
	answer := testPayload(1 << 10)
	for range 1000 {
		_, _ = sh.Answer(answer)
	}
	_, err := sh.Write(testPayload(1 << 20))
	testza.AssertNoError(t, err)
	close(release)
	sh.stdin.Close()
	n := <-got
	testza.AssertTrue(t, n > 1<<20 && n <= 1<<20+maxAnswers+len(answer), n)
}

// Nobody attaches to a shell in process: it is the user's from the start.
func TestShell_StaysOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestManager(&fakeProvider{conn: fakeConn()})
		m.newExecutor = func(*cluster.Connection, *execSession, []string) (remotecommand.Executor, error) {
			return &fakeExecutor{finished: make(chan struct{}), stream: func(ctx context.Context, _ remotecommand.StreamOptions) error {
				<-ctx.Done()
				return nil
			}}, nil
		}
		sh, err := m.Open(t.Context(), "ctx", "ns", "pod", "c", "sh")
		testza.AssertNoError(t, err)
		time.Sleep(2 * attachTime)
		testza.AssertNoError(t, sh.ctx.Err())
		_, err = sh.Write([]byte("x"))
		testza.AssertNoError(t, err)
		sh.Close()
	})
}
