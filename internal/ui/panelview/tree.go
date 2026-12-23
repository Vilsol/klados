package panelview

import "github.com/Vilsol/klados/internal/plugin/ui/model"

// Branch is a node of a tree with its place in it.
type Branch struct {
	*model.TreeNode
	// Name is unique in the tree.
	Name string
	// Depth is that of the roots 0, and Parent -1 for them.
	Depth, Parent int
	// end is the next branch that is not below this one.
	end int
}

// Tree is a tree whose nodes are in the model, each before what is below it.
type Tree struct {
	Branches []Branch
	at       map[string]int
	depth    int
}

// NewTree reads one.
func NewTree(d *model.BlockTree) *Tree {
	t := &Tree{at: map[string]int{}, depth: Or(d.ExpandDepth, 1)}
	var add func(nodes []model.TreeNode, depth, parent int)
	add = func(nodes []model.TreeNode, depth, parent int) {
		for i := range nodes {
			n := len(t.Branches)
			t.Branches = append(t.Branches, Branch{TreeNode: &nodes[i], Depth: depth, Parent: parent})
			add(nodes[i].Children, depth+1, n)
			t.Branches[n].end = len(t.Branches)
		}
	}
	add(d.Nodes, 0, -1)
	for i, name := range Names(len(t.Branches), func(i int) string { return string(t.Branches[i].K) }) {
		t.Branches[i].Name, t.at[name] = name, i
	}
	return t
}

// Opens says whether there is anything below it, here or for the asking.
func (b *Branch) Opens() bool { return len(b.Children) > 0 || b.More != nil }

// Find is the branch of that name, -1 for none.
func (t *Tree) Find(name string) int {
	if i, ok := t.at[name]; ok {
		return i
	}
	return -1
}

// TreeState is what the user opened and closed of a tree, until its panel
// closes.
type TreeState struct {
	open map[string]bool
	// Node is where the keyboard is or was, Index its line.
	Node  string
	Index int
}

// NewTreeState is that of a tree as the template has it.
func NewTreeState() *TreeState { return &TreeState{open: map[string]bool{}} }

// Open says whether what is below branch i is shown.
func (s *TreeState) Open(t *Tree, i int) bool {
	b := &t.Branches[i]
	if open, ok := s.open[b.Name]; ok {
		return open && len(b.Children) > 0
	}
	return b.Depth < t.depth && len(b.Children) > 0
}

// SetOpen shows or hides it.
func (s *TreeState) SetOpen(t *Tree, i int, open bool) { s.open[t.Branches[i].Name] = open }

// Lines are the branches to be seen.
func (s *TreeState) Lines(t *Tree) []int {
	var out []int
	for i := 0; i < len(t.Branches); {
		out = append(out, i)
		if s.Open(t, i) {
			i++
		} else {
			i = t.Branches[i].end
		}
	}
	return out
}
