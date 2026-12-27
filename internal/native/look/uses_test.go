package look

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// drawing are the folders whose components have all their sizes in sizes.go, and the files
// of ../app with the frame of the window. Those with the object follow.
var drawing = append([]string{".", "../widgets"}, frame...)

var frame = []string{
	"../app/header.go", "../app/side.go", "../app/view.go", "../app/namespaces.go", "../app/overlay.go", "../app/help.go", "../app/shortcuts.go", "../app/clusters.go", "../app/clustercolumns.go",
	"../app/kubeconfigs.go", "../app/content.go", "../app/toolbar.go", "../app/settings.go", "../app/settinglists.go", "../app/filters.go", "../app/plugins.go", "../app/pluginsettings.go",
	"../app/licences.go", "../app/cpudraw.go", "../app/components.go", "../app/demos_window.go",
}

func sources(t *testing.T, dirs []string, visit func(file *token.FileSet, name string, tree *ast.File)) {
	t.Helper()
	for _, dir := range dirs {
		testza.AssertNoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				if d != nil && d.IsDir() && dir == "." && path != "." {
					return fs.SkipDir
				}
				return err
			}
			files := token.NewFileSet()
			tree, err := parser.ParseFile(files, path, nil, 0)
			if err == nil {
				visit(files, path, tree)
			}
			return err
		}))
	}
}

// A size that is written where it is used would neither grow with the text nor be the
// user's to change: it is one of sizes.go, or goes through Px.
func TestSizes_NobodyWritesTheirOwn(t *testing.T) {
	number := func(e ast.Expr) float64 {
		if u, ok := e.(*ast.UnaryExpr); ok {
			e = u.X
		}
		lit, ok := e.(*ast.BasicLit)
		if !ok {
			return 0
		}
		n, _ := strconv.ParseFloat(lit.Value, 64)
		return n
	}
	calls := []string{"NewPadding", "PadAll", "PadVH", "SpacingPx", "RadiusPx", "BorderPx"}
	// texts take the size of a text, or of an icon or a dot, as at the usual text size.
	texts := []string{"Text", "Strong", "PlainStyle", "StrongStyle", "Icon", "Dot", "Cut", "CutMiddle", "TextWidth", "Size", "wrapped", "wrappedStrong"}
	fields := []string{"Width", "Height", "MinWidth", "MinHeight", "MaxWidth", "MaxHeight", "FloatOffsetX", "FloatOffsetY", "Radius", "Gap"}
	sources(t, drawing, func(files *token.FileSet, name string, tree *ast.File) {
		wrong := func(at ast.Node, what string) { t.Errorf("%s: %s", files.Position(at.Pos()), what) }
		ast.Inspect(tree, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				f, ok := n.Fun.(*ast.SelectorExpr)
				if own, plain := n.Fun.(*ast.Ident); plain && slices.Contains(texts, own.Name) || ok && slices.Contains(texts, f.Sel.Name) {
					for _, arg := range n.Args {
						if number(arg) > 1 {
							wrong(arg, "the size of a text")
						}
					}
				}
				if !ok {
					return true
				}
				of, _ := f.X.(*ast.Ident)
				if of != nil && of.Name == "gui" && slices.Contains(calls, f.Sel.Name) {
					for _, arg := range n.Args {
						if number(arg) > 1 {
							wrong(arg, "a size in a "+f.Sel.Name)
						}
					}
				}
				if of != nil && of.Name == "look" && f.Sel.Name == "Room" {
					wrong(n, "Room, which is for what has no size of its own yet")
				}
			case *ast.CompositeLit:
				if of, ok := n.Type.(*ast.SelectorExpr); ok && of.Sel.Name == "Button" {
					return true // its MinWidth is as at the usual text size
				}
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						if key, ok := kv.Key.(*ast.Ident); ok && slices.Contains(fields, key.Name) && number(kv.Value) > 2 {
							wrong(kv, "a size as "+key.Name)
						}
					}
				}
			}
			return true
		})
	})
}

func TestSizes_AllAreUsed(t *testing.T) {
	names, used := map[string]string{}, map[string]bool{}
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, "sizes.go", nil, 0)
	testza.AssertNoError(t, err)
	for _, d := range tree.Decls {
		for _, s := range d.(*ast.GenDecl).Specs {
			if v, ok := s.(*ast.ValueSpec); ok && v.Names[0].IsExported() {
				names[v.Names[0].Name] = files.Position(v.Pos()).String()
			}
		}
	}
	testza.AssertEqual(t, len(lengths), len(names))
	sources(t, append(drawing, "../app"), func(_ *token.FileSet, name string, tree *ast.File) {
		if name != "sizes.go" {
			ast.Inspect(tree, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					used[id.Name] = true
				}
				return true
			})
		}
	})
	for name, at := range names {
		if !used[name] {
			t.Errorf("%s: nothing is drawn with %s", at, name)
		}
	}
}
