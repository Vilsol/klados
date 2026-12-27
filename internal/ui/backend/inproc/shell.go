package inproc

import (
	"context"
	"io"
	"sync"

	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// shell is a backend.Shell.
type shell struct {
	mu sync.Mutex
	// open is nil until it is.
	open       *exec.Shell
	input      []byte
	cols, rows int
}

func (b *Backend) OpenShell(ctx context.Context, in backend.Container, name string, out io.Writer, began func(string), ended func(error)) backend.Shell {
	s := &shell{}
	once(ctx, b, func(ctx context.Context) error {
		sh, err := b.exec.OpenShell(ctx, string(in.Context), in.Namespace, in.Pod, in.Name, name)
		if err != nil {
			return err
		}
		defer sh.Close()
		s.begin(sh)
		if name, ok := sh.Began(); ok {
			b.deliver(ctx, func() { began(name) })
		}
		_, err = io.Copy(out, sh)
		return err
	}, ended)
	return s
}

func (s *shell) begin(sh *exec.Shell) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = sh
	if s.cols > 0 {
		sh.Resize(uint16(s.cols), uint16(s.rows))
	}
	if len(s.input) > 0 {
		s.send(sh.Write, s.input)
		s.input = nil
	}
}

// send leaves out what fails: that the shell has ended is told by ended.
func (s *shell) send(to func([]byte) (int, error), p []byte) { _, _ = to(p) }

func (s *shell) Input(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.input = append(s.input, p...)
		return
	}
	s.send(s.open.Write, p)
}

func (s *shell) Answer(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open != nil {
		s.send(s.open.Answer, p)
	}
}

func (s *shell) Resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cols, s.rows = cols, rows; s.open != nil {
		s.open.Resize(uint16(cols), uint16(rows))
	}
}
