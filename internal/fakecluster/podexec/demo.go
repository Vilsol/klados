package podexec

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"k8s.io/client-go/tools/remotecommand"
)

// Demo is a small shell to look at a terminal with: it edits a line and knows the
// commands that help lists.
func Demo(s *Shell) int {
	name := s.Command[len(s.Command)-1]
	if name != "bash" && name != "sh" {
		fmt.Fprintf(s.Out, "env: can't execute '%s': No such file or directory\r\n", name)
		return 127
	}
	keys := make(chan rune)
	go func() {
		defer close(keys)
		in := bufio.NewReader(s.In)
		for {
			r, _, err := in.ReadRune()
			if err != nil {
				return
			}
			select {
			case keys <- r:
			case <-s.Ctx.Done():
				return
			}
		}
	}()
	var size atomic.Pointer[remotecommand.TerminalSize]
	size.Store(&remotecommand.TerminalSize{})
	select {
	case now := <-s.Sizes:
		size.Store(&now)
	case <-time.After(time.Second):
	case <-s.Ctx.Done():
	}
	go func() {
		for {
			select {
			case now := <-s.Sizes:
				size.Store(&now)
			case <-s.Ctx.Done():
				return
			}
		}
	}()

	prompt := fmt.Sprintf("\x1b[32m%s@%s\x1b[0m:\x1b[34m/\x1b[0m$ ", s.Container, s.Pod)
	fmt.Fprint(s.Out, prompt)
	line, code := "", 0
	for r := range keys {
		switch {
		case r == 3:
			line = ""
			fmt.Fprint(s.Out, "^C\r\n"+prompt)
		case r == 4 && line == "":
			fmt.Fprint(s.Out, "exit\r\n")
			return code
		case r == 0x7f && line != "":
			line = string([]rune(line)[:len([]rune(line))-1])
			fmt.Fprint(s.Out, "\b \b")
		case r == '\r':
			fmt.Fprint(s.Out, "\r\n")
			words := strings.Fields(line)
			line, code = "", 0
			if len(words) > 0 {
				switch rest := strings.Join(words[1:], " "); words[0] {
				case "help":
					fmt.Fprint(s.Out, "This is a shell of the fake cluster. It knows: colors, echo, exit, link, size, yes\r\n")
				case "echo":
					fmt.Fprint(s.Out, rest, "\r\n")
				case "exit":
					code, _ = strconv.Atoi(rest)
					return code
				case "size":
					now := size.Load()
					fmt.Fprintf(s.Out, "%d %d\r\n", now.Height, now.Width)
				case "link":
					fmt.Fprint(s.Out, "\x1b]8;;https://kubernetes.io/docs\x1b\\the docs\x1b]8;;\x1b\\, https://example.com/page\r\n")
				case "colors":
					for c := range 16 {
						fmt.Fprintf(s.Out, "\x1b[48;5;%dm %2d \x1b[0m", c, c)
					}
					fmt.Fprint(s.Out, "\r\n")
				case "yes":
					flood(s, keys)
				default:
					code = 127
					fmt.Fprintf(s.Out, "%s: %s: command not found\r\n", name, words[0])
				}
			}
			fmt.Fprint(s.Out, prompt)
		case r >= ' ':
			line += string(r)
			fmt.Fprint(s.Out, string(r))
		}
	}
	return code
}

// flood writes as fast as it is read, until Ctrl+C.
func flood(s *Shell, keys <-chan rune) {
	many := []byte(strings.Repeat("y\r\n", 10_000))
	for {
		select {
		case r, ok := <-keys:
			if !ok || r == 3 {
				fmt.Fprint(s.Out, "^C\r\n")
				return
			}
		default:
			if _, err := s.Out.Write(many); err != nil {
				return
			}
		}
	}
}
