package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

var fence = regexp.MustCompile("(?ms)^```(\\w+) ?([^\n]*)\n(.*?)^```$")

// docs/plugin-ui/first-plugin.md, followed step by step: what it has run runs, what it
// has written into a file is written, and each line that it says is printed is.
func TestFirstPluginGuide(t *testing.T) {
	src, err := os.ReadFile("../docs/plugin-ui/first-plugin.md")
	testza.AssertNoError(t, err)
	dir, printed, steps := t.TempDir(), "", 0
	env := append(os.Environ(), "XDG_DATA_HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir(), "PATH="+kladosIn(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, m := range fence.FindAllStringSubmatch(string(src), -1) {
		lang, what, body := m[1], m[2], m[3]
		switch {
		case lang == "sh" && what == "preview":
			// It serves until it is interrupted; TestPluginPreview_Serve does that.
		case lang == "sh":
			steps++
			at := filepath.Join(t.TempDir(), "at")
			cmd := exec.CommandContext(t.Context(), "sh", "-ec", body+"pwd > "+at)
			cmd.Dir, cmd.Env = dir, env
			out, err := cmd.CombinedOutput()
			testza.AssertEqual(t, what == "fails", err != nil, body, string(out))
			printed = string(out)
			if now, err := os.ReadFile(at); err == nil {
				dir = strings.TrimSpace(string(now))
			}
		case lang == "text":
			for line := range strings.Lines(body) {
				testza.AssertContains(t, printed, strings.TrimRight(line, "\n"))
			}
		default:
			testza.AssertNotEqual(t, "", what, "a file without a name: "+body)
			write(t, filepath.Join(dir, what), body)
		}
	}
	testza.AssertGreater(t, steps, 7)
}
