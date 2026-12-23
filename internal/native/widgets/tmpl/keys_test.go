package tmpl

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

var keyLine = regexp.MustCompile(`^([^\s*]+)(\*?)(?: (\w+) "(.*)")?$`)

var keyCodes = map[string]gui.KeyCode{
	"Enter": gui.KeyEnter, "Space": gui.KeySpace, "Escape": gui.KeyEscape, "Home": gui.KeyHome, "End": gui.KeyEnd,
	"ArrowDown": gui.KeyDown, "ArrowUp": gui.KeyUp, "ArrowLeft": gui.KeyLeft, "ArrowRight": gui.KeyRight,
}

// The keyboard scripts of the suite (keys.txt, PLUGIN_UI.md 14.5), which keys.ts of
// the web app plays, too: a line is a key and what has the focus after it, "Tab*" is
// Tab until that has it.
func TestKeyboardScripts(t *testing.T) {
	scripts := 0
	cases(t, func(name, dir string, data []byte) {
		src, err := os.ReadFile(filepath.Join(dir, "keys.txt"))
		if err != nil {
			return
		}
		scripts++
		t.Run(name, func(t *testing.T) {
			r := newRigIn(t, 1280, 4000, string(data), dir)
			for line := range strings.Lines(string(src)) {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				m := keyLine.FindStringSubmatch(line)
				testza.AssertNotNil(t, m, line)
				key, until, role, label := m[1], m[2] != "", m[3], m[4]
				there := func() bool {
					if role == "" || r.desk.focus < 0 {
						return role == ""
					}
					n := r.desk.nodes[r.desk.focus]
					return roleNames[n.Role] == toolkit[role] && n.Label == label
				}
				for i := 0; i < 1 || until && i < 200; i++ {
					if until && there() {
						break
					}
					if key == "Tab" {
						_, err := r.w.TestTab(gui.TabForward)
						testza.AssertNoError(t, err)
						r.frames(2)
					} else {
						r.key(r.w.FocusID(), keyCodes[key])
					}
				}
				if !there() {
					t.Fatalf("after %q the focus is on %s", line, r.w.FocusID())
				}
			}
		})
	})
	testza.AssertGreater(t, scripts, 5)
}
