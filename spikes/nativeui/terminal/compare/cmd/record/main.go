// Command record records sessions of real full-screen programs (vim, less,
// htop, vttest, nested tmux, a colourful shell) for the conformance
// comparison: each program runs in a PTY of a fixed size with
// TERM=xterm-256color, is driven by a fixed key script, and everything it
// writes is saved to testdata/sessions/<name>.bin. The klados emulator
// answers the program's queries (device attributes, cursor position) as a
// terminal would. compare/cmd/golden -sessions then asks tmux for the
// final screen of each recording.
//
// Run it in the sandbox (throwaway HOME, no display) with the programs on
// PATH:
//
//	../sandbox.sh nix shell --inputs-from path:../.. nixpkgs#{vim,less,htop,vttest,tmux,bash,coreutils} -c go run ./cmd/record
//
// htop is limited to its own process (-p) so no other process of the
// machine shows in a recording.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/internal/corpus"
)

type step struct {
	send string
	wait time.Duration
}

type session struct {
	name       string
	cols, rows int
	argv       []string
	steps      []step
	after      []string // run once the session is killed (stop a daemon it started)
}

func keys(s string) step         { return step{send: s, wait: 400 * time.Millisecond} }
func pause(d time.Duration) step { return step{wait: d} }

func sessions(dir string) []session {
	yaml := filepath.Join(dir, "deploy.yaml")
	logf := filepath.Join(dir, "app.log")
	vttest := func(name string, menu string, enters int) session {
		s := session{name: name, cols: 80, rows: 24, argv: []string{"vttest"}, steps: []step{pause(time.Second), keys(menu + "\r"), pause(500 * time.Millisecond)}}
		for range enters {
			s.steps = append(s.steps, keys("\r"))
		}
		return s
	}
	return []session{
		{name: "vim", cols: 100, rows: 30, argv: []string{"vim", "-u", "NONE", "-N", "-i", "NONE", "-n", yaml}, steps: []step{
			pause(time.Second), keys(":syntax on\r"), keys(":set number\r"), keys(":set hlsearch\r"), keys("/replicas\r"),
			keys("Onew line typed in insert mode\x1b"), keys(":vsplit\r"), keys("\x17l"), keys("G"), keys("\x17h"), keys("10j"),
			pause(500 * time.Millisecond),
		}},
		{name: "vim-wide", cols: 80, rows: 24, argv: []string{"vim", "-u", "NONE", "-N", "-i", "NONE", "-n", filepath.Join(dir, "wide.txt")}, steps: []step{
			pause(time.Second), keys(":set number\r"), keys("jjA appended\x1b"), keys("gg"), pause(300 * time.Millisecond),
		}},
		{name: "less", cols: 100, rows: 30, argv: []string{"less", "-R", logf}, steps: []step{
			pause(time.Second), keys(" "), keys(" "), keys("/ERROR\r"), keys("n"), pause(300 * time.Millisecond),
		}},
		{name: "htop", cols: 120, rows: 35, argv: []string{"sh", "-c", "exec htop -p $$"}, steps: []step{
			pause(2 * time.Second), keys("\x1b[B"), pause(1500 * time.Millisecond),
		}},
		{name: "tmux-nested", cols: 100, rows: 30, argv: []string{"tmux", "-f", "/dev/null", "-S", filepath.Join(dir, "nested.sock"), "new-session", "seq 1 60; exec sh"}, steps: []step{
			pause(1500 * time.Millisecond), keys("\x02%"), pause(time.Second), keys("printf '\\033[1;32mgreen\\033[0m and \\033[7mreverse\\033[0m\\n'\r"),
			keys("\x02\""), pause(time.Second), keys("echo bottom pane\r"), pause(500 * time.Millisecond),
		}, after: []string{"tmux", "-S", filepath.Join(dir, "nested.sock"), "kill-server"}},
		{name: "shell-colors", cols: 100, rows: 30, argv: []string{"bash", "--norc", "--noprofile", "-i"}, steps: []step{
			pause(500 * time.Millisecond),
			keys("PS1='\\[\\e[1;34m\\]sandbox\\[\\e[0m\\]:\\[\\e[33m\\]\\w\\[\\e[0m\\]$ '\r"),
			keys("for i in $(seq 0 15); do printf '\\e[48;5;%dm  ' $i; done; printf '\\e[0m\\n'\r"),
			keys("for i in $(seq 0 7); do printf '\\e[38;2;%d;100;200mtrue%d ' $((i*32)) $i; done; printf '\\e[0m\\n'\r"),
			keys("seq 1 40 | paste -sd' '\r"),
			keys("cat " + filepath.Join(dir, "wide.txt") + "\r"),
			keys("printf 'tab\\tstop\\tend\\n\\e[4munder\\e[24m \\e[9mstrike\\e[29m \\e[3mitalic\\e[23m\\n'\r"),
			pause(300 * time.Millisecond),
		}},
		vttest("vttest-1-cursor", "1", 0),
		vttest("vttest-1-cursor-2", "1", 2),
		vttest("vttest-2-screen", "2", 0),
		vttest("vttest-2-screen-2", "2", 1),
		vttest("vttest-2-screen-4", "2", 3),
		vttest("vttest-8-vt102", "8", 0),
		vttest("vttest-8-vt102-2", "8", 1),
	}
}

func main() {
	out := flag.String("out", "../testdata/sessions", "output directory")
	only := flag.String("only", "", "record only this session")
	flag.Parse()
	dir, err := os.MkdirTemp("", "record-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := writeFixtures(dir); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	var manifest []corpus.Case
	defer func() {
		if *only != "" {
			return
		}
		f, err := os.Create(filepath.Join(*out, "..", "sessions.in"))
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		fmt.Fprintln(f, "# Recorded by compare/cmd/record; compare/cmd/golden -in sessions.in -out sessions.txt adds tmux's final screens.")
		if err := corpus.Write(f, manifest); err != nil {
			log.Fatal(err)
		}
	}()
	for _, s := range sessions(dir) {
		manifest = append(manifest, corpus.Case{Name: s.name, Cols: s.cols, Rows: s.rows, File: "sessions/" + s.name + ".bin"})
		if *only != "" && s.name != *only {
			continue
		}
		b, err := record(s, dir)
		if err != nil {
			log.Printf("%s: %v", s.name, err)
			continue
		}
		path := filepath.Join(*out, s.name+".bin")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("%s: %d bytes", s.name, len(b))
	}
}

func record(s session, dir string) ([]byte, error) {
	cmd := exec.Command(s.argv[0], s.argv[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TERM=xterm-256color", "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"TMUX_TMPDIR=" + dir, "SHELL=/bin/sh", "TZ=UTC",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Cols: uint16(s.cols), Rows: uint16(s.rows)}, cmd.SysProcAttr)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var buf []byte
	term := terminal.New(terminal.Options{Cols: s.cols, Rows: s.rows, Reply: func(b []byte) {
		go f.Write(append([]byte(nil), b...))
	}})
	done := make(chan struct{})
	go func() {
		defer close(done)
		p := make([]byte, 32<<10)
		for {
			n, err := f.Read(p)
			if n > 0 {
				mu.Lock()
				buf = append(buf, p[:n]...)
				mu.Unlock()
				term.Write(p[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	for _, st := range s.steps {
		if st.send != "" {
			if _, err := io.WriteString(f, st.send); err != nil {
				break
			}
		}
		time.Sleep(st.wait)
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Wait()
	if len(s.after) > 0 {
		a := exec.Command(s.after[0], s.after[1:]...)
		a.Env = cmd.Env
		_ = a.Run()
	}
	_ = f.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		return nil, fmt.Errorf("reader did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	return buf, nil
}

func writeFixtures(dir string) error {
	var y strings.Builder
	for i := range 40 {
		fmt.Fprintf(&y, "---\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web-%d\n  labels:\n    app: web # a comment\nspec:\n  replicas: %d\n  template:\n    spec:\n      containers:\n        - name: app\n          image: \"registry.example.com/web:1.%d.0\"\n", i, i%5+1, i)
	}
	var l strings.Builder
	levels := []string{"\x1b[32mINFO\x1b[0m", "\x1b[33mWARN\x1b[0m", "\x1b[1;31mERROR\x1b[0m", "\x1b[36mDEBUG\x1b[0m"}
	for i := range 400 {
		fmt.Fprintf(&l, "2026-12-15T10:%02d:%02d.%03dZ %s request id=%05d path=/api/v1/items/%d took=%dms\n", i/60%60, i%60, i*7%1000, levels[i*7%4], i, i%37, i*13%900)
	}
	wide := "plain ascii line\n中文字符 and 日本語 mixed\nemoji 👩‍💻 🇩🇪 ❤️ done\ncombining: é ä ñ\nbox ┌─┬─┐ │a│b│ └─┴─┘\n"
	for name, content := range map[string]string{"deploy.yaml": y.String(), "app.log": l.String(), "wide.txt": wide} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
