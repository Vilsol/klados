package podexec

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Runtime is how a container runtime tells that a program is not in the container:
// either with what the kubelet makes its answer to the request, or with what is written
// into the terminal, and an exit code.
type Runtime func(program string) (fails, writes string, code int)

// Runtimes are the forms that are known. Tests have klados tell each from other failures.
var Runtimes = map[string]Runtime{
	"containerd with runc": func(p string) (string, string, int) {
		return onNode(`OCI runtime exec failed: exec failed: unable to start container process: exec: "%s": executable file not found in $PATH: unknown`, p), "", 0
	},
	"containerd with an older runc": func(p string) (string, string, int) {
		return onNode(`OCI runtime exec failed: exec failed: container_linux.go:380: starting container process caused: exec: "%s": executable file not found in $PATH: unknown`, p), "", 0
	},
	"containerd with crun": func(p string) (string, string, int) {
		return onNode("OCI runtime exec failed: exec failed: executable file `%s` not found in $PATH: No such file or directory: unknown", p), "", 0
	},
	"a program without its loader": func(p string) (string, string, int) {
		return onNode(`OCI runtime exec failed: exec failed: unable to start container process: exec /usr/bin/%s: no such file or directory: unknown`, p), "", 0
	},
	"gVisor": func(p string) (string, string, int) {
		return onNode(`OCI runtime exec failed: error finding executable "%s" in PATH [/usr/local/bin /usr/bin /bin]: no such file or directory: unknown`, p), "", 0
	},
	"Kata Containers": func(p string) (string, string, int) {
		return onNode(`rpc error: code = Internal desc = the file %s was not found: unknown`, p), "", 0
	},
	"Windows": func(p string) (string, string, int) {
		return onNode(`hcs::System::CreateProcess: %s: The system cannot find the file specified.: unknown`, p), "", 0
	},
	"Docker": func(p string) (string, string, int) {
		return "", fmt.Sprintf(`OCI runtime exec failed: exec failed: unable to start container process: exec: "%s": executable file not found in $PATH: unknown`+"\r\n", p), 126
	},
	"a newer Docker": func(p string) (string, string, int) {
		return "", fmt.Sprintf(`OCI runtime exec failed: exec failed: unable to start container process: exec: "%s": executable file not found in $PATH`+"\r\n", p), 127
	},
	"CRI-O with runc": func(p string) (string, string, int) {
		return "", fmt.Sprintf(`time="2026-12-27T10:12:13Z" level=error msg="exec failed: unable to start container process: exec: \"%s\": executable file not found in $PATH"`+"\r\n", p), 255
	},
	"CRI-O with crun": func(p string) (string, string, int) {
		return "", fmt.Sprintf("executable file `%s` not found in $PATH: No such file or directory\r\n", p), 1
	},
	"an exit code alone": func(string) (string, string, int) { return "", "", 127 },
}

func onNode(form, program string) string {
	return `error executing command in container: failed to exec in container: failed to start exec "4f1c1b0e7a": ` + fmt.Sprintf(form, program)
}

// Image has the containers have these programs and no others. Before that they have bash
// and sh.
func (s *Shells) Image(programs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.image = programs
}

// Runtime has a program that is not there refused like that.
func (s *Shells) Runtime(r Runtime) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runtime = r
}

// Tried are the programs that klados wanted to run since the last call.
func (s *Shells) Tried() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	tried := s.tried
	s.tried = nil
	return tried
}

var (
	looksFor = regexp.MustCompile(`for s in ([^;]+);`)
	prints   = regexp.MustCompile(`printf '([^']+)'`)
)

// find is what runs in the end for a command, and what is written before that, or how it
// is refused. It knows the commands of klados alone: the name of a shell, one behind env,
// and the script that looks for one.
func (s *Shells) find(command []string) (program, writes, fails string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tried = append(s.tried, command[0])
	if len(command) == 3 && command[0] == "env" {
		if program = command[2]; slices.Contains(s.image, program) {
			return program, "", "", 0
		}
		if len(s.image) > 0 { // which has env, too
			return "", "env: can't execute '" + program + "': No such file or directory\r\n", "", 127
		}
		program = "env"
	} else {
		program = command[0]
	}
	if !slices.Contains(s.image, program) {
		fails, writes, code = s.runtime(program)
		return "", writes, fails, code
	}
	if len(command) == 3 && command[1] == "-c" {
		for _, name := range strings.Fields(looksFor.FindStringSubmatch(command[2])[1]) {
			if slices.Contains(s.image, name) {
				form := strings.NewReplacer(`\033`, "\x1b", `\\`, `\`).Replace(prints.FindStringSubmatch(command[2])[1])
				return name, fmt.Sprintf(form, name), "", 0
			}
		}
	}
	return program, "", "", 0
}
