package ui

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Objects that belong together (docs/PLUGIN_UI.md, 4.6.3): what an object owns,
// and those that it names. Trees and graphs walk from one to the next over what
// is known of them; what is not known yet they ask for (Result.Reads), and are
// drawn again when it is there.

const (
	// MaxOwnerLists bounds the lists of owned objects that one panel follows, one
	// for each owner and kind, and MaxFollowed the objects it reads by their names.
	MaxOwnerLists = 128
	MaxFollowed   = 64

	// NotReadYet is what a list lacks that is still being read (DataResult.Incomplete).
	NotReadYet = "Not everything was read yet."
)

// walked is an object that a walk came to.
type walked struct {
	key   string
	ref   *Ref
	obj   map[string]any // nil when there is none to show
	why   string         // the reason, "" while it is being read
	depth int
	// below are those that this one was the first to lead to.
	below []*walked
}

type walk struct {
	ev    *ev
	nodes []*walked
	edges [][2]int // each once
	most  int
	index map[string]int
	known map[[2]int]bool
	// left are the keys of those that there was no room for.
	left map[string]bool
}

// lookAt is what is known of an object, or of a list of them, which the panel
// manager follows from now on (Result.Reads).
func (ev *ev) lookAt(req SourceRequest) DataResult {
	key := req.Identity()
	if _, ok := ev.reads[key]; !ok {
		n := 0
		for _, r := range ev.reads {
			if r.Kind == req.Kind {
				n++
			}
		}
		switch {
		case req.Kind == "lookup" && n >= MaxFollowed:
			return DataResult{State: DataError, Error: fmt.Sprintf("Not read: a view reads at most %d objects by their names", MaxFollowed)}
		case req.Kind == "lookupAll" && n >= MaxOwnerLists:
			return DataResult{State: DataError, Error: fmt.Sprintf("Not everything was looked for: a view follows what objects own in at most %d lists.", MaxOwnerLists)}
		}
		if ev.reads == nil {
			ev.reads = map[string]SourceRequest{}
		}
		req.Name, req.Key = key, key
		ev.reads[key] = req
	}
	return ev.in.Reads[key]
}

// walkFrom goes from the root of src, an ownership or references source, level by
// level to at most most objects.
func (ev *ev) walkFrom(src *pnode, s *bind, most int) (*walk, res) {
	w := &walk{ev: ev, most: most, index: map[string]int{}, known: map[[2]int]bool{}, left: map[string]bool{}}
	from, follow, depth := src.child("ownership"), (*field)(nil), 5
	kinds := from.get("kinds").strsOrNil()
	if from != nil {
		depth = min(len(kinds), 4)
	} else {
		from = src.child("references")
		follow, kinds = from.get("follow"), from.get("owned").strsOrNil()
	}
	depth = from.litInt("depth", depth)
	f := from.get("root")
	r := ev.eval(f.expr, s)
	if !r.ok() || isEmpty(r.v) {
		return w, r
	}
	ref, err := ev.ref(f.expr, r.v)
	if err != nil {
		return w, ev.fail(f.expr, stError, err.Error(), "type")
	}
	if obj := r.v.(map[string]any); obj["metadata"] != nil {
		w.add(nil, ref, obj)
	} else {
		w.add(nil, ref, nil)
		if root := w.nodes[0]; root.obj == nil {
			if root.why != "" {
				return w, res{st: stError, msg: root.why}
			}
			return w, res{st: stPending}
		}
	}
	for i := 0; i < len(w.nodes) && !ev.cut && ev.stopMsg == ""; i++ {
		n := w.nodes[i]
		if n.obj == nil || n.depth >= depth {
			continue
		}
		if follow != nil {
			r := ev.eval(follow.expr, s.withItem(nItem, n.obj, i))
			if !r.ok() {
				return w, r
			}
			list, ok := r.v.([]any)
			if !ok && r.v != nil {
				return w, ev.fail(follow.expr, stError, fmt.Sprintf("follow needs a list, not %s", describeValue(r.v)), "type")
			}
			for _, x := range list {
				ref, err := ev.ref(follow.expr, x)
				if err != nil {
					return w, ev.fail(follow.expr, stError, err.Error(), "type")
				}
				w.add(n, ref, nil)
			}
		}
		for _, gvr := range kinds {
			w.owned(n, gvr)
		}
	}
	if len(w.left) > 0 {
		ev.notice(fmt.Sprintf("Only %d of at least %d objects are here.", len(w.nodes), len(w.nodes)+len(w.left)))
	}
	return w, res{}
}

// owned adds what n owns of a kind.
func (w *walk) owned(n *walked, gvr string) {
	meta, _ := n.obj["metadata"].(map[string]any)
	uid, _ := meta["uid"].(string)
	if uid == "" {
		return
	}
	got := w.ev.lookAt(SourceRequest{Kind: "lookupAll", List: ListQuery{Context: w.ev.in.Host.ClusterID, GVR: gvr, Namespace: n.ref.Namespace, OwnerUID: uid, Max: MaxLookupAll}})
	switch got.State {
	case DataPending:
		w.ev.notice(NotReadYet)
	case DataError:
		w.ev.notice(got.Error)
	case DataReady:
		if got.Incomplete != "" {
			w.ev.notice(got.Incomplete)
		}
		list, _ := got.Value.([]any)
		for _, x := range list {
			obj, _ := x.(map[string]any)
			meta, _ := obj["metadata"].(map[string]any)
			ref := w.ev.objectRef(obj, meta)
			ref.GVR, ref.Group = gvr, ""
			w.add(n, ref, obj)
		}
	}
	// Of a kind that the cluster does not serve there is nothing.
}

// add puts the object that from leads to into the walk; obj is nil when it has
// to be read.
func (w *walk) add(from *walked, ref *Ref, obj map[string]any) {
	key := strings.Join([]string{orText(ref.GVR, ref.Group+"/"+ref.Kind), ref.Namespace, ref.Name}, "|")
	i, ok := w.index[key]
	if !ok {
		if len(w.nodes) >= w.most || !w.ev.node() {
			w.left[key] = true
			return
		}
		n := &walked{key: w.ev.ident(key), ref: ref, obj: obj}
		if from != nil {
			n.depth = from.depth + 1
			from.below = append(from.below, n)
		}
		if obj == nil {
			n.obj, n.why = w.get(ref)
		}
		i = len(w.nodes)
		w.index[key], w.nodes = i, append(w.nodes, n)
	}
	if from != nil {
		if e := [2]int{w.index[from.key], i}; !w.known[e] {
			w.known[e], w.edges = true, append(w.edges, e)
		}
	}
}

// get is the object of ref, or why there is none.
func (w *walk) get(ref *Ref) (obj map[string]any, why string) {
	if ref.GVR == "" || ref.Served != nil && !*ref.Served {
		return nil, "The cluster does not serve this kind"
	}
	got := w.ev.lookAt(SourceRequest{Kind: "lookup", Lookup: ObjectRef{Context: w.ev.in.Host.ClusterID, GVR: ref.GVR, Namespace: ref.Namespace, Name: ref.Name}})
	switch got.State {
	case DataPending:
		w.ev.notice(NotReadYet)
		return nil, ""
	case DataReady:
		if obj, _ = got.Value.(map[string]any); obj == nil {
			return nil, "Does not exist"
		}
		return obj, ""
	}
	return nil, got.Error
}

// nodeKind is what the object is called when no template says so.
func (ev *ev) nodeKind(n *walked) string {
	kind, _ := n.obj["kind"].(string)
	return cmp.Or(kind, n.ref.Kind, ev.kindOf(n.ref.GVR), resourceOf(n.ref.GVR))
}

func resourceOf(gvr string) string { return gvr[strings.LastIndexByte(gvr, '.')+1:] }

// nodeLook is what trees and graphs draw of every node: its label, tone and the
// object it opens.
func (ev *ev) nodeLook(n *pnode, s *bind, e *el) (label, tone string, ref *Ref) {
	if r := ev.text(n.get("label"), s); e.take(r) {
		label = ev.out(r.str())
	}
	if t, r := ev.tone(n.get("tone"), s); e.take(r) {
		tone = t
	}
	if f := n.get("ref"); f != nil {
		if r := ev.eval(f.expr, s); e.take(r) && !isEmpty(r.v) {
			var err error
			if ref, err = ev.ref(f.expr, r.v); err != nil {
				e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			}
		}
	}
	return label, tone, ref
}

// beside is the value of a node, nil for an empty one: of nodes of several kinds
// not all have one.
func (ev *ev) beside(f *field, s *bind, key string) *Value {
	if v := ev.value(f, s, valueCtx{key: key}); v != nil && v.State != stateEmpty {
		return v
	}
	return nil
}

// accessories are the values of a node or an item beside its own, those that are
// not empty.
func (ev *ev) accessories(n *pnode, s *bind, key string) (out []*Value) {
	for i, a := range n.get("accessories").listOrNil() {
		if v := ev.value(a, s, valueCtx{key: key + ".accessories[" + strconv.Itoa(i) + "]"}); v != nil && v.State != stateEmpty {
			out = append(out, v)
		}
	}
	return out
}

// walkTree draws the walk of a tree's source: each object once, below the first
// that leads to it.
func (ev *ev) walkTree(b *Block, t *pnode, s *bind, budget int) *Block {
	var e el
	w, r := ev.walkFrom(t.child("source"), s, budget)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	nodeN := t.child("node")
	var draw func(n *walked) *TreeNode
	draw = func(n *walked) *TreeNode {
		tn := &TreeNode{K: n.key, Ref: n.ref, Icon: nodeN.litString("icon")}
		if nodeN == nil || n.obj == nil {
			tn.Label = ev.out(strings.TrimSpace(ev.nodeKind(n) + " " + n.ref.Name))
		} else {
			is := s.withItem(nItem, n.obj, w.index[n.key])
			var ref *Ref
			if tn.Label, tn.Tone, ref = ev.nodeLook(nodeN, is, &e); ref != nil {
				tn.Ref = ref
			}
			if e.failed() {
				return tn
			}
			tn.Value = ev.beside(nodeN.get("value"), is, b.K+"["+n.key+"]")
			tn.Accessories = ev.accessories(nodeN, is, b.K+"["+n.key+"]")
		}
		if n.why != "" {
			tn.Detail, tn.Tone = ev.out(n.why), "warn"
		}
		for _, c := range n.below {
			if e.failed() || ev.cut || ev.stopMsg != "" {
				break
			}
			tn.Children = append(tn.Children, draw(c))
		}
		return tn
	}
	b.Nodes, b.Truncated = []*TreeNode{}, len(w.left) > 0
	switch {
	case len(w.nodes) == 0:
	case t.litBool("showRoot", true):
		b.Nodes = append(b.Nodes, draw(w.nodes[0]))
	default:
		for _, n := range w.nodes[0].below {
			b.Nodes = append(b.Nodes, draw(n))
		}
	}
	return ev.failed(b, &e)
}

// WithReads evaluates again and again, as long as r gives what the trees and
// graphs of the last model came to know of. b is what evaluate reads.
func WithReads(ctx context.Context, b *Bindings, r Resolver, perms Permissions, evaluate func() *Result) *Result {
	for {
		out, more := evaluate(), false
		if out.Late {
			return out
		}
		for key, req := range out.Reads {
			if _, ok := b.Reads[key]; ok {
				continue
			}
			if b.Reads == nil {
				b.Reads = map[string]DataResult{}
			}
			got := Resolve(ctx, req, r, perms)
			b.Reads[key], more = got, more || got.State != DataPending
		}
		if !more {
			return out
		}
	}
}
