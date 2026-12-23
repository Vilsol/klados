package panelview

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// objects are those of a view of the model, for a picker.
type objects struct {
	list  backend.List
	close func()
	base  backend.Query
	// The part of the list that the picker looks at.
	first, count, total int
	keys                []realtime.ObjectKey
}

// NewObjects opens the view that a model names (Input.view), searched by name in
// klados. changed runs when there is something new to draw.
func NewObjects(ctx context.Context, b backend.Backend, view map[string]any, changed func()) Choices {
	var q kladosv1.ViewQuery
	data, err := json.Marshal(view)
	if err == nil {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(data, &q)
	}
	if err != nil {
		return &Here{None: "The objects cannot be listed: " + Plain(err.Error())}
	}
	o := &objects{base: backend.Query{Namespaces: q.GetNamespaces(), FieldSelector: q.GetFieldSelector(), Filter: realtime.Filter{CEL: q.GetFilter().GetCel()}}, count: 1}
	for _, t := range q.GetFilter().GetTerms() {
		o.base.Filter.Terms = append(o.base.Filter.Terms, realtime.FilterTerm{Field: realtime.FilterField(t.GetField()), Value: t.GetValue(), Negated: t.GetNegated(), Key: t.GetKey(), Values: t.GetValues()})
	}
	ctx, o.close = context.WithCancel(ctx)
	o.list = b.OpenList(ctx, cluster.ContextID(q.GetContext()), q.GetGvr(), o.base, changed)
	return o
}

func (o *objects) Search(text string) {
	q := o.base
	if text = strings.TrimSpace(text); text != "" {
		q.Filter.Terms = append(slices.Clone(q.Filter.Terms), realtime.FilterTerm{Field: realtime.FilterName, Value: text})
	}
	o.first = 0
	o.list.SetQuery(q)
}

func (o *objects) See(first, count int) {
	o.first, o.count = first, count
	o.keys, o.total, _ = o.list.Keys(first, count)
}

func (o *objects) Len() int {
	o.See(o.first, o.count)
	return o.total
}

func (o *objects) At(i int) (Choice, bool) {
	if i -= o.first; i < 0 || i >= len(o.keys) {
		return Choice{}, false
	}
	k := o.keys[i]
	return Choice{Key: Object{Namespace: k.Namespace, Name: k.Name}.Key(), Label: k.Name, More: k.Namespace}, !o.list.Pending()
}

func (o *objects) Status() string {
	st := o.list.Status()
	switch {
	case o.list.Pending() || st.State == realtime.StateSyncing || st.State == realtime.StateUnspecified:
		return "Loading…"
	case st.State == realtime.StateLive:
		return "No objects match."
	case st.Message != "":
		return Plain(st.Message)
	}
	return "The objects cannot be listed now."
}

func (o *objects) Close() { o.close() }
