package panelview

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

func treeOf(t *testing.T, block string) *Tree {
	t.Helper()
	m, err := Decode([]byte(`{"blocks":[` + block + `]}`))
	testza.AssertNoError(t, err)
	return NewTree(m.Blocks[0].(*Block).V.(*model.BlockTree))
}

func TestTree(t *testing.T) {
	const block = `{"t":"tree","k":"0","nodes":[
		{"k":"a","label":"web","children":[{"k":"a.0","label":"web-1","children":[{"k":"a.0.0","label":"pod"}]},{"k":"a.1","label":"web-2"}]},{"k":"b","label":"db"}]}`
	tree, s := treeOf(t, block), NewTreeState()
	names := func() string {
		var out []string
		for _, i := range s.Lines(tree) {
			out = append(out, strings.Repeat(">", tree.Branches[i].Depth)+tree.Branches[i].Name)
		}
		return strings.Join(out, " ")
	}
	testza.AssertEqual(t, "a >a.0 >a.1 b", names(), "one level is open")
	s.SetOpen(tree, tree.Find("a.0"), true)
	testza.AssertEqual(t, "a >a.0 >>a.0.0 >a.1 b", names())
	s.SetOpen(tree, tree.Find("a"), false)
	testza.AssertEqual(t, "a b", names())
	s.SetOpen(tree, tree.Find("a"), true)
	testza.AssertEqual(t, "a >a.0 >>a.0.0 >a.1 b", names(), "what is below stays as it was")
	testza.AssertEqual(t, tree.Find("a.0"), tree.Branches[tree.Find("a.0.0")].Parent)
	testza.AssertEqual(t, -1, tree.Find("x"))

	tree, s = treeOf(t, strings.Replace(block, `"nodes"`, `"expandDepth":0,"nodes"`, 1)), NewTreeState()
	testza.AssertEqual(t, "a b", names())
}
