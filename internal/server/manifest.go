package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
	"github.com/Vilsol/klados/internal/visible"
)

// draftRequestSize bounds the first message of the browser, which has the text.
const draftRequestSize = 32 << 20

// draftPanel is what becomes of a text in the web app's dialogs that apply and create:
// the manifest.Draft of the native client, over a websocket (/ws/manifest). A connection
// is for one check of a text and for sending its objects after that; it stays in the
// browser, and a textPanel helps with writing it. When the connection ends, no more
// is sent than what is on its way.
//
// The text has the values of Secrets, and so have the messages about one whose values the
// browser asked for, and no other. They are not for logs.
type draftPanel struct {
	*panelLoop
	d *manifest.Draft

	// seq counts the messages, and since is the last one that came after a change of what
	// is sent; dirty is whether there was one since. What is sent is what the user saw.
	seq, since int
	dirty      bool
	// choices counts those of the user, and told those that the browser knows to be in
	// what it has.
	choices, told int
	// made is still to be said.
	made *draftMade
	// What the browser knows.
	page  *draftPage
	order []int
	items map[int]string
	all   string
	at    int // the ID of the item that it shows
	shown draftKey
}

type draftRequest struct {
	Context   string `json:"context"`
	Namespace string `json:"namespace"`
	Text      string `json:"text"`
	// Create the objects, and do not apply them.
	Create bool `json:"create"`
}

// panelDraftMessage is of the types "show" (an item), "values" (of a Secret, shown if On),
// "choose" (what becomes of the fields of others in some), "send" (what message Seq has)
// and "stop".
type panelDraftMessage struct {
	ID     int             `json:"id"`
	IDs    []int           `json:"ids"`
	Choice manifest.Choice `json:"choice"`
	Seq    int             `json:"seq"`
	On     bool            `json:"on"`
}

type draftFrame struct {
	Seq int `json:"seq"`
	// Choices is how many messages "choose" the rest goes by. Until that is all of them, the
	// browser has its button off: a "send" that comes before the answer to a choice does nothing.
	Choices int        `json:"choices,omitempty"`
	Page    *draftPage `json:"page,omitempty"`
	// Order has the IDs, and Items those that are not as the browser knows them.
	Order []int             `json:"order,omitempty"`
	Items []json.RawMessage `json:"items,omitempty"`
	Shown *draftShown       `json:"shown,omitempty"`
	// All are the answers for all of those asked at once, none if that is one.
	All json.RawMessage `json:"all,omitempty"`
	// Made is said once.
	Made *draftMade `json:"made,omitempty"`
}

// draftMade is the one object that was created, which is to be opened.
type draftMade struct {
	GVR       string `json:"gvr"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Says      string `json:"says"`
}

type draftPage struct {
	Stage   string `json:"stage"`
	Trouble string `json:"trouble,omitempty"`
	manifest.Page
	// Complete: all of the text was sent and taken.
	Complete bool `json:"complete,omitempty"`
}

type draftItem struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Says  string `json:"says"`
	Sign  string `json:"sign"`
	Tone  string `json:"tone,omitempty"`
	// Line is that of what is wrong with it, or where it begins.
	Line int `json:"line"`
	// Asked: the user is to say what becomes of its fields of others, or did.
	Asked   bool              `json:"asked,omitempty"`
	Answers []manifest.Answer `json:"answers,omitempty"`
}

// draftShown is what there is to see of an item.
type draftShown struct {
	ID int `json:"id"`
	// Diff has a line for each, which begins with "+", "-", " ", or "@" for a gap.
	Diff   string           `json:"diff,omitempty"`
	Says   string           `json:"says,omitempty"`
	Fields []draftField     `json:"fields,omitempty"`
	Values *manifest.Values `json:"values,omitempty"`
}

type draftField struct {
	Field   string `json:"field"`
	Manager string `json:"manager"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	// Why the values are not shown.
	Why string `json:"why,omitempty"`
}

// draftKey tells one draftShown from another.
type draftKey struct {
	id      int
	reveals bool
	says    string
	lines   *yamledit.Line
	field   *string
}

func (s *Server) serveManifest(conn *websocket.Conn) {
	var req draftRequest
	conn.SetReadLimit(draftRequestSize)
	if s.deps.Realtime == nil || s.deps.Resource == nil || asked(conn, &req) != nil {
		return
	}
	ctx, end := context.WithCancel(s.closing)
	defer end()
	p := &draftPanel{panelLoop: newPanelLoop(), items: map[int]string{}}
	p.post(func() { p.open(ctx, s, req) })
	go func() {
		defer end()
		p.hear(conn, p.heard)
	}()
	p.run(ctx, conn.WriteJSON, func() bool { return false }, func() (any, bool) { return p.frame() })
}

func (p *draftPanel) open(ctx context.Context, s *Server, req draftRequest) {
	app := s.deps.App
	if id, ok := app.ContextID(req.Context); ok {
		req.Context = id
	}
	b := panelBackend{s: s, post: p.post, contextID: req.Context}
	name := app.ClusterManager().DisplayName(req.Context)
	p.d = manifest.Open(ctx, manifest.Options{
		Backend: draftBackend{b}, Post: p.post, Window: s.closing, Context: cluster.ContextID(req.Context), Cluster: name, Namespace: req.Namespace, Create: req.Create,
		Locked: func() string {
			if _, listed := app.ContextID(req.Context); !listed {
				return name + " is no longer listed"
			} else if app.ReadOnly(req.Context) {
				return "cluster " + name + " is read-only in your settings"
			}
			return ""
		},
		Changed: func() { p.dirty = true }, Recheck: func() {},
		Made: func(i *manifest.Item) {
			p.made = &draftMade{GVR: i.GVR, Namespace: i.Namespace, Name: i.Name, Says: i.Told()}
		},
	})
	b.follow(ctx, b.topics("config:updated", "kubeconfigs:updated"), func() { p.dirty = true })
	p.d.Put(req.Text)
	p.d.Check()
	if why := p.d.Unready(); why != "" {
		p.d.Trouble = "This cannot be read: " + why
	}
}

func (p *draftPanel) heard(msg panelMessage) {
	switch msg.Type {
	case "show":
		p.at = msg.ID
	case "values": // which changes nothing of what is sent
		dirty := p.dirty
		for _, item := range p.d.Items {
			if item.ID == msg.ID {
				p.d.Reveal(item, msg.On)
			}
		}
		p.dirty = dirty
	case "choose":
		p.choices++
		var items []*manifest.Item
		for _, item := range p.d.Asked() {
			if slices.Contains(msg.IDs, item.ID) {
				items = append(items, item)
			}
		}
		p.d.Choose(msg.Choice, items...)
	case "send":
		if msg.Seq >= p.since && !p.dirty {
			p.d.Send()
		}
	case "stop":
		p.d.Stop()
	}
}

var (
	draftStages = map[manifest.Stage]string{manifest.Writing: "writing", manifest.Trying: "trying", manifest.Asking: "asking", manifest.Sending: "sending", manifest.Done: "done"}
	draftTones  = map[list.Tone]string{list.OK: "ok", list.Info: "info", list.Warn: "warn", list.Bad: "bad"}
)

func (p *draftPanel) frame() (f draftFrame, news bool) {
	d := p.d
	f.Made, p.made = p.made, nil
	page := draftPage{Stage: draftStages[d.Stage], Trouble: d.Trouble, Page: d.Page(), Complete: d.Complete()}
	if p.page == nil || *p.page != page {
		p.page, f.Page = &page, &page
	}
	asked := d.Asked()
	order := make([]int, len(d.Items))
	for n, item := range d.Items {
		order[n] = item.ID
		if data := itemJSON(item, d.Stage == manifest.Asking && slices.Contains(asked, item)); p.items[item.ID] != string(data) {
			p.items[item.ID] = string(data)
			f.Items = append(f.Items, data)
		}
		if item.ID == p.at {
			f.Shown = p.detail(item)
		}
	}
	if !slices.Equal(order, p.order) {
		p.order, f.Order = order, order
	}
	var forAll []manifest.Answer
	if d.Stage == manifest.Asking && len(asked) > 1 {
		forAll = manifest.Answers(asked)
	}
	if all, _ := json.Marshal(forAll); string(all) != p.all {
		p.all, f.All = string(all), all
	}
	if news = f.All != nil || f.Page != nil || f.Order != nil || f.Items != nil || f.Shown != nil || f.Made != nil || p.choices != p.told; news {
		p.seq++
		if p.dirty {
			p.since = p.seq
		}
	}
	p.dirty, p.told = false, p.choices
	f.Seq, f.Choices = p.seq, p.choices
	return f, news
}

func itemJSON(i *manifest.Item, asked bool) json.RawMessage {
	mark, tone := i.Sign()
	out := draftItem{ID: i.ID, Title: i.Title(), Says: i.Says(), Sign: mark, Tone: draftTones[tone], Line: i.LineOfTrouble(), Asked: asked}
	if asked {
		out.Answers = manifest.Answers([]*manifest.Item{i})
	}
	data, _ := json.Marshal(out)
	return data
}

// detail is nil if the browser has it.
func (p *draftPanel) detail(i *manifest.Item) *draftShown {
	now := p.d.Detail(i)
	key := draftKey{id: i.ID, reveals: now.Values != nil && now.Values.Shown, says: now.Says}
	if now.Changes != nil {
		key.lines = &now.Changes[0]
	}
	if now.Fields != nil {
		key.field = &now.Fields[0].Field
	}
	if key == p.shown {
		return nil
	}
	p.shown = key
	out := &draftShown{ID: i.ID, Says: now.Says, Diff: diffText(now.Changes), Values: now.Values}
	for _, c := range now.Fields {
		out.Fields = append(out.Fields, draftField{Field: visible.Name(c.Field), Manager: visible.Name(c.Manager), From: visible.Name(c.From), To: visible.Name(c.To), Why: manifest.Unshown(c)})
	}
	return out
}

func diffText(lines []yamledit.Line) string {
	var out strings.Builder
	for _, l := range lines {
		if sign := l.Sign(); sign == 0 {
			fmt.Fprintf(&out, "@ %d lines that stay the same\n", l.Same)
		} else {
			fmt.Fprintf(&out, "%c %s\n", sign, l.Text)
		}
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// draftBackend is the manifest.Backend of a panel.
type draftBackend struct{ panelBackend }

func (b draftBackend) WatchKinds(ctx context.Context, id cluster.ContextID, fn func([]backend.Kind)) {
	info := b.s.deps.Realtime.Info
	b.follow(ctx, func(tell func()) func() {
		return info.OnChange(func(changed string) {
			if changed == string(id) {
				tell()
			}
		})
	}, func() { fn(backend.KindsOf(info.Resources(string(id)))) })
}

func (b draftBackend) Server(id cluster.ContextID) string {
	return b.s.deps.App.ClusterManager().ServerURL(string(id))
}

func (b draftBackend) WatchNamespaces(ctx context.Context, id cluster.ContextID, fn func(backend.Namespaces)) {
	view, release, err := b.s.deps.Realtime.Views.Acquire(b.s.ctx, realtime.Query{Scope: realtime.Scope{Context: string(id), GVR: "core.v1.namespaces"}})
	if err != nil {
		b.deliver(ctx, func() { fn(backend.Namespaces{Status: refused(err)}) })
		return
	}
	context.AfterFunc(ctx, release)
	b.follow(ctx, view.Subscribe, func() { fn(backend.NamespacesOf(view)) })
}

func (b draftBackend) FindKinds(ctx context.Context, id cluster.ContextID, names []backend.KindName, fn func(map[backend.KindName]backend.Found, error)) {
	askPanel(ctx, b.panelBackend, string(id), func(ctx context.Context, id string) (map[backend.KindName]backend.Found, error) {
		return backend.FindKinds(b.s.deps.Resource.For(ctx), id, names)
	}, fn)
}

func (b draftBackend) Try(ctx context.Context, id cluster.ContextID, m backend.Manifest, fn func(backend.Trial, error)) {
	askPanel(ctx, b.panelBackend, string(id), func(ctx context.Context, id string) (backend.Trial, error) {
		return backend.TryManifest(b.s.deps.Resource.For(ctx), id, m)
	}, fn)
}

func (b draftBackend) Send(ctx context.Context, id cluster.ContextID, m backend.Manifest, ticket string, fn func(backend.Kept, error)) {
	go func() {
		kept, err := caught.Do(ctx, "sending a manifest", func() (backend.Kept, error) {
			return backend.SendManifest(b.s.deps.Resource.For(ctx), string(id), m, ticket)
		})
		b.deliver(ctx, func() { fn(kept, err) })
	}()
}

// Templates are for a text that is written in the native client.
func (b draftBackend) Templates(context.Context, cluster.ContextID, backend.Kind, func([]resource.Template, error)) {
}

func (b draftBackend) Schema(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func(map[string]any, error)) {
	askPanel(ctx, b.panelBackend, string(id), func(ctx context.Context, id string) (map[string]any, error) {
		return b.s.deps.Schema.For(ctx).GetSchema(id, kind.GVR, kind.Kind)
	}, fn)
}
