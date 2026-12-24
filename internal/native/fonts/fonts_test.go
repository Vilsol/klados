package fonts_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/fonts"
)

// with runs the rest of the calling test in a process of its own, as each reads
// the system's fonts once: data is its XDG_DATA_DIRS, conf its fontconfig file.
func with(t *testing.T, data, conf string) (inside bool) {
	t.Helper()
	if os.Getenv("FONTS_TEST") != "" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	home := t.TempDir()
	cmd.Env = append(os.Environ(), "FONTS_TEST=1", "HOME="+home, "XDG_DATA_HOME="+home, "XDG_DATA_DIRS="+data, "FONTCONFIG_FILE="+conf)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("%v:\n%s", err, out)
	}
	return false
}

// draw is black text on white in the test window, and the kinds of characters
// that no font had.
func draw(t *testing.T, text, family string) (img *image.RGBA, missing []string) {
	t.Helper()
	fonts.OnMissing(func(kind string) { missing = append(missing, kind) })
	return drawn(t, text, family), missing
}

func drawn(t *testing.T, text, family string) *image.RGBA {
	t.Helper()
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 200, Height: 40, OnInit: func(w *gui.Window) {
		w.SetView(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Width: 200, Height: 40, Sizing: gui.FixedFixed, Color: gui.White, Padding: gui.PadAll(4), Content: []gui.View{
				gui.Text(gui.TextCfg{Text: text, TextStyle: gui.TextStyle{Family: family, Size: 16, Color: gui.Black}}),
			}})
		})
	}})
	img, err := soft.RenderToImage(w, 1)
	testza.AssertNoError(t, err)
	return img
}

// ink counts the pixels that are dark.
func ink(img *image.RGBA) (n int) {
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 128 {
			n++
		}
	}
	return n
}

func TestTextWithoutFontsOnTheSystem(t *testing.T) {
	if !with(t, t.TempDir(), "/none") {
		return
	}
	for _, family := range []string{fonts.Sans, fonts.Mono, "", "monospace", "Not There"} {
		img, missing := draw(t, "Pods ▸ Привет ─", family)
		testza.AssertGreater(t, ink(img), 150, family)
		testza.AssertLen(t, missing, 0, family)
	}
	img, missing := draw(t, "中", fonts.Sans)
	testza.AssertLess(t, ink(img), 150)
	testza.AssertEqual(t, []string{"Han"}, missing)
	_, missing = draw(t, "\uf8f0", fonts.Mono)
	testza.AssertEqual(t, []string{"icons of a Nerd Font"}, missing)
	_, missing = draw(t, "a\x01\x7f\u0378", fonts.Sans)
	testza.AssertLen(t, missing, 0, "bytes that are no text")
}

// The square of testdata/square.ttf stands for the one character it has.
func TestFontsOfTheSystem_FillGaps(t *testing.T) {
	data, err := filepath.Abs("testdata")
	testza.AssertNoError(t, err)
	// A directory of links, as a profile of Nix is.
	links := t.TempDir()
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(links, "fonts"), 0o755))
	testza.AssertNoError(t, os.Symlink(data, filepath.Join(links, "fonts", "truetype")))
	testza.AssertNoError(t, os.Symlink(links, filepath.Join(links, "fonts", "circle")))
	conf := filepath.Join(t.TempDir(), "fonts.conf")
	testza.AssertNoError(t, os.WriteFile(conf, []byte(`<?xml version="1.0"?><fontconfig><dir prefix="xdg">fonts</dir><dir>`+data+`</dir></fontconfig>`), 0o644))
	for name, where := range map[string][2]string{"XDG_DATA_DIRS": {links, "/none"}, "fontconfig": {t.TempDir(), conf}} {
		t.Run(name, func(t *testing.T) {
			if !with(t, where[0], where[1]) {
				return
			}
			img, missing := draw(t, "中", fonts.Sans)
			testza.AssertGreater(t, ink(img), 150)
			testza.AssertLen(t, missing, 0)
		})
	}
}

// Everything that the client itself writes, and the icons that it uses, can be
// drawn without a font of the system.
func TestWhatTheClientWrites_IsInItsFonts(t *testing.T) {
	if os.Getenv("FONTS_GUI") == "" { // before HOME is another one, in which go would find no module
		dir, err := exec.Command("go", "list", "-f", "{{.Dir}}", reflect.TypeFor[gui.Window]().PkgPath()).Output()
		testza.AssertNoError(t, err)
		t.Setenv("FONTS_GUI", strings.TrimSpace(string(dir)))
	}
	if !with(t, t.TempDir(), "/none") {
		return
	}
	icons := map[string]string{}
	source := func(file string, visit func(ast.Node) bool) {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		testza.AssertNoError(t, err)
		ast.Inspect(f, visit)
	}
	source(filepath.Join(os.Getenv("FONTS_GUI"), "fonts.go"), func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Values) == 1 {
			if lit, ok := v.Values[0].(*ast.BasicLit); ok {
				icons[v.Names[0].Name], _ = strconv.Unquote(lit.Value)
			}
		}
		return true
	})
	texts, used := map[string]bool{}, map[string]bool{}
	keep := func(s string) {
		for _, r := range s {
			// But for the scan lines of a VT100, for which a terminal may ask.
			if r > 127 && !strings.ContainsRune("⎺⎻⎼⎽", r) {
				texts[string(r)] = true
			}
		}
	}
	for _, dir := range []string{"..", "../../ui", "../../plugin/ui/builtin"} {
		testza.AssertNoError(t, filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			switch {
			case e.Name() == "sample" || e.Name() == "testdata":
				return fs.SkipDir
			case strings.HasSuffix(path, ".yaml"):
				data, err := os.ReadFile(path)
				testza.AssertNoError(t, err)
				keep(string(data))
			case strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"):
				source(path, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.BasicLit:
						if text, err := strconv.Unquote(n.Value); err == nil {
							keep(text)
						}
					case *ast.SelectorExpr:
						if icon := icons[n.Sel.Name]; icon != "" {
							used[icon] = true
						}
					}
					return true
				})
			}
			return err
		}))
	}
	testza.AssertGreater(t, len(texts), 5)
	testza.AssertGreater(t, len(used), 20)
	for family, all := range map[string]map[string]bool{fonts.Sans: texts, fonts.Mono: texts, gui.IconFontName: used} {
		for text := range all {
			glyph.OnMissingGlyph = func(string) { t.Errorf("%s: no glyph for %+q", family, text) }
			drawn(t, text, family)
		}
	}
}
