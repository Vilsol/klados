package look

import (
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"testing"
)

// aboutObjects are the files of the window about objects, the bottom panel and dialogs.
var aboutObjects = []string{
	"../app/detail.go", "../app/panel.go", "../app/paneltools.go", "../app/toolbar.go", "../app/bottom.go", "../app/windows.go", "../app/slots.go", "../app/draft.go",
	"../app/draftothers.go", "../app/draftform.go", "../app/dialog.go", "../app/sheet.go", "../app/change.go", "../app/unsaved.go", "../app/events.go", "../app/forwards.go",
	"../app/volume.go", "../app/terminal.go", "../app/safety.go", "../app/demos_object.go",
}

func init() { drawing = append(drawing, aboutObjects...) }

// Texts and icons have their sizes from the table, too, and what is left of a width is
// reckoned with those.
func TestSizes_NoNumbersAboutObjects(t *testing.T) {
	number := func(e ast.Expr) bool {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind == token.STRING {
			return false
		}
		n, _ := strconv.ParseFloat(lit.Value, 64)
		return n > 2
	}
	texts := []string{"Text", "Strong", "StrongStyle", "PlainStyle", "Cut", "CutMiddle", "TextWidth", "Icon", "Wrapped", "Size", "SomeF", "wrapped", "wrappedStrong"}
	sources(t, aboutObjects, func(files *token.FileSet, _ string, tree *ast.File) {
		ast.Inspect(tree, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				name := ""
				switch f := n.Fun.(type) {
				case *ast.SelectorExpr:
					name = f.Sel.Name
				case *ast.Ident:
					name = f.Name
				}
				if slices.Contains(texts, name) && slices.ContainsFunc(n.Args, number) {
					t.Errorf("%s: a size in a %s", files.Position(n.Pos()), name)
				}
			case *ast.BinaryExpr:
				if (n.Op == token.SUB || n.Op == token.ADD) && (number(n.X) || number(n.Y)) {
					t.Errorf("%s: a number of pixels in a sum", files.Position(n.Pos()))
				}
			}
			return true
		})
	})
}
