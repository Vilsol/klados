package exec

import (
	"cmp"
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/Vilsol/klados/internal/cluster"
)

// Auto in place of the name of a shell is the first of Names that the container has.
const Auto = "auto"

// Names are the shells that Auto looks for, the best first.
var Names = []string{"zsh", "bash", "ash", "sh"}

// Auto takes one exec where there is an sh, which looks for the others itself and
// becomes the one it found. Where there is none the others are tried one after the other,
// each with the same script, and what began is remembered for the image, so that this
// happens once: the cluster logs every exec.
var (
	programs        = []string{"sh", "zsh", "bash", "ash"}
	windowsPrograms = []string{"pwsh", "powershell", "cmd"}

	// The script says which shell it becomes, in a sequence that terminals leave out (APC).
	// A zsh of a user without startup files begins with questions about them, each time,
	// but not with -f, which has it read none.
	script = `export TERM=xterm-256color; h=${ZDOTDIR:-$HOME}; for s in ` + strings.Join(Names, " ") +
		`; do command -v $s >/dev/null 2>&1 || continue; f=` +
		`; [ $s != zsh ] || [ -e "$h/.zshrc" ] || [ -e "$h/.zshenv" ] || [ -e "$h/.zprofile" ] || [ -e "$h/.zlogin" ] || f=-f` +
		`; printf '\033_klados:%s\033\\' $s && exec $s $f; done; exec $0`
	becomes = regexp.MustCompile(`\x1b_klados:(` + strings.Join(Names, "|") + `)\x1b\\`)
)

// NotFoundError ends a shell that is not in its container.
type NotFoundError struct {
	Container string
	// Shell is the one that was asked for, "" for Auto, which looked for Tried.
	Shell string
	Tried []string
}

func (e *NotFoundError) Error() string {
	if e.Shell != "" {
		return e.Container + " seems not to have " + e.Shell
	}
	last := len(e.Tried) - 1
	return e.Container + " has no shell in it (klados looked for " + strings.Join(e.Tried[:last], ", ") + " and " + e.Tried[last] + ")"
}

// absences are how it is said that a program is not in the container, without the quotes
// around names, which are of many kinds.
var absences = []string{
	`exec: NAME: executable file not found`,                  // runc: containerd, CRI-O and Docker
	`exec: NAME: (?:stat \S+: )?no such file or directory`,   // runc, of a path
	`exec (?:\S*/)?NAME: no such file or directory`,          // runc, of one whose loader is not there
	`executable file NAME not found`,                         // crun
	`finding executable NAME in PATH`,                        // gVisor
	`the file NAME was not found`,                            // Kata Containers
	`env: (?:cant execute )?NAME: No such file or directory`, // GNU, BusyBox
	`NAME: The system cannot find the file specified`,        // Windows
}

var unquote = strings.NewReplacer(`\`, "", `"`, "", `'`, "", "`", "", "‘", "", "’", "")

// absent says whether err is that the program is not in the container. said is what was
// written into the terminal: Docker and CRI-O say it there, and end with a code.
func absent(program, said string, err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	if exit, ok := errors.AsType[utilexec.CodeExitError](err); ok {
		if strings.TrimSpace(said) == "" {
			return exit.Code == 126 || exit.Code == 127
		}
		text = said
	}
	forms := strings.ReplaceAll(strings.Join(absences, "|"), "NAME", regexp.QuoteMeta(program))
	return regexp.MustCompile("(?i)" + forms).MatchString(unquote.Replace(text))
}

// image is a container of pods that are made alike.
type image struct{ id, container string }

// imageOf is that of the session, zero if the cluster does not say, and whether it is one
// for Windows.
func imageOf(ctx context.Context, kconn *cluster.Connection, s *execSession) (in image, windows bool) {
	pod, err := kconn.Clientset.CoreV1().Pods(s.ns).Get(ctx, s.podName, metav1.GetOptions{})
	if err != nil {
		return image{}, false // what the exec says is what counts
	}
	for _, c := range slices.Concat(pod.Status.ContainerStatuses, pod.Status.InitContainerStatuses, pod.Status.EphemeralContainerStatuses) {
		if c.Name == s.container {
			in = image{cmp.Or(c.ImageID, c.Image), c.Name}
		}
	}
	return in, pod.Spec.OS != nil && pod.Spec.OS.Name == corev1.Windows || pod.Spec.NodeSelector[corev1.LabelOSStable] == string(corev1.Windows)
}

// toTry are the programs to begin with in a container, in their order.
func (m *Manager) toTry(in image, windows bool) []string {
	all := programs
	if windows {
		all = windowsPrograms
	}
	m.mu.Lock()
	began, known := m.began[in]
	m.mu.Unlock()
	switch {
	case !known:
		return all
	case began == "": // nothing did, and somebody may have put one there
		return all[:1]
	}
	return append([]string{began}, slices.DeleteFunc(slices.Clone(all), func(p string) bool { return p == began })...)
}

func (m *Manager) remember(in image, program string) {
	if in.id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.began == nil {
		m.began = map[image]string{}
	}
	m.began[in] = program
}

// run is the shell from its beginning to its end.
func (sh *Shell) run(kconn *cluster.Connection) error {
	s := sh.session
	if s.shell != Auto {
		sh.begins(s.shell)
		said, err := sh.exec(kconn, &try{sh: sh, passes: true}, "env", "TERM=xterm-256color", s.shell)
		exit, exited := errors.AsType[utilexec.CodeExitError](err)
		gone := exited && (exit.Code == 126 || exit.Code == 127) || absent(s.shell, said, err) || absent("env", said, err)
		if gone && !sh.typed.Load() {
			return &NotFoundError{Container: s.container, Shell: s.shell}
		}
		return err
	}

	in, windows := imageOf(sh.ctx, kconn, s)
	for _, program := range sh.m.toTry(in, windows) {
		t := &try{sh: sh, began: func() { sh.m.remember(in, program) }}
		command := []string{program, "-c", script}
		if windows {
			t.program, command = program, command[:1]
		}
		said, err := sh.exec(kconn, t, command...)
		if t.passes {
			return err
		}
		if !absent(program, said, err) {
			_, _ = output{sh}.Write([]byte(said)) // it may say why
			return err
		}
		slox.Debug(sh.m.ctx, "not in the container", "id", s.id, "program", program)
	}
	sh.m.remember(in, "")
	looked := Names
	if windows {
		looked = windowsPrograms
	}
	return &NotFoundError{Container: s.container, Tried: looked}
}

// exec runs a command in the container until it ends. said is the beginning of what it wrote.
func (sh *Shell) exec(kconn *cluster.Connection, t *try, command ...string) (said string, err error) {
	executor, err := sh.m.newExecutor(kconn, sh.session, command)
	if err != nil {
		return "", err
	}
	ctx, end := context.WithCancel(sh.ctx)
	defer end()
	t.ctx = ctx
	output := heardWriter{t, kconn}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin: t, Stdout: output, Stderr: output, Tty: true, TerminalSizeQueue: sh.sizesFor(ctx),
	})
	return t.stop(), err
}

const (
	// maxHeld is how much a program may write before it is taken for a shell, and
	// patience how long it may take after the first of it.
	maxHeld  = 4 << 10
	patience = time.Second
)

// try is the terminal of a command that may turn out not to be there. Then what the
// runtime wrote is not for the user, and what they typed is for the next one: both wait
// until a shell is known to run.
type try struct {
	sh  *Shell
	ctx context.Context
	// program is the shell, "" if the script says which. began runs once it runs.
	program string
	began   func()

	mu      sync.Mutex
	passes  bool
	stopped bool
	said    []byte // before it passes, and the first maxHeld of all
	late    *time.Timer
}

func (t *try) Read(p []byte) (int, error) {
	select {
	case <-t.sh.began:
	case <-t.ctx.Done():
	}
	if err := t.ctx.Err(); err != nil {
		return 0, err
	}
	return t.sh.stdin.Read(p)
}

func (t *try) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return 0, io.ErrClosedPipe
	}
	if t.passes {
		t.said = append(t.said, p[:min(len(p), max(maxHeld-len(t.said), 0))]...)
		return output{t.sh}.Write(p)
	}
	t.said = append(t.said, p...)
	if at := becomes.FindSubmatchIndex(t.said); at != nil {
		name := string(t.said[at[2]:at[3]])
		t.said = slices.Delete(t.said, at[0], at[1])
		return len(p), t.pass(name)
	}
	if t.program != "" || len(t.said) > maxHeld {
		return len(p), t.pass(t.program)
	}
	if t.late == nil {
		t.late = time.AfterFunc(patience, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.passes && !t.stopped {
				_ = t.pass("")
			}
		})
	}
	return len(p), nil
}

// pass has the terminal be that of a shell from now on, "" for one without a name.
func (t *try) pass(name string) error {
	t.passes = true
	t.began()
	t.sh.begins(name)
	_, err := output{t.sh}.Write(t.said)
	return err
}

// stop is for the end of the command, and gives the beginning of what it wrote.
func (t *try) stop() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.late != nil {
		t.late.Stop()
	}
	return string(t.said)
}
