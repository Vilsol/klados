package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
	"github.com/Vilsol/klados/internal/visible"
)

// draftRequestSize bounds the first message of the browser, which has the text.
const draftRequestSize = 32 << 20

// mostMarks is how many a text gets while it is written.
const mostMarks = 500

// draftPanel is what becomes of a text in the web app's dialogs that apply and create:
// the manifest.Draft of the native client, over a websocket (/ws/manifest). A connection
// is for one check of a text and for sending its objects after that, or, with Checks,
// for the marks in a text while it is written; it stays in the browser. When the
// connection ends, no more is sent than what is on its way.
//
// The messages have the values of Secrets. They are not for logs.
type draftPanel struct {
	*panelLoop
	d *manifest.Draft

	// seq counts the messages, and dirty is whether something may have changed since the
	// last one: what is sent is what the user saw.
	seq   int
	dirty bool
	// made is still to be said.
	made *draftMade
	// What the browser knows.
	page  *draftPage
	order []int
	items map[int]string
	all   string
	at    int // the ID of the item that it shows
	shown draftKey

	// checks: it only says what is wrong with a text that is being written. text is the
	// last one, marks are still to be said, and told were. One look at it runs at a time,
	// and again is whether there is a reason for another one since it began.
	checks         bool
	text           *panelDraftMessage
	looking, again bool
	marks, told    *draftMarks
}

type draftRequest struct {
	Context   string `json:"context"`
	Namespace string `json:"namespace"`
	Text      string `json:"text"`
	// Create the objects, and do not apply them.
	Create bool `json:"create"`
	// Checks: nothing is to be sent. What is wrong with a text is asked for while it is
	// written, again and again, with messages of the type "text".
	Checks bool `json:"checks"`
}

// panelDraftMessage is of the types "show" (an item), "choose" (what becomes of the
// fields of others in some), "send" (what message Seq has) and "stop"; or with Checks
// "text", to which draftMarks of the same Seq are the answer.
type panelDraftMessage struct {
	ID     int             `json:"id"`
	IDs    []int           `json:"ids"`
	Choice manifest.Choice `json:"choice"`
	Seq    int             `json:"seq"`
	Text   string          `json:"text"`
}

// draftMarks are what is wrong with a text, by line. More may come of the same one, as
// klados learns what the cluster has.
type draftMarks struct {
	Seq   int         `json:"seq"`
	Marks []draftMark `json:"marks"`
}

type draftMark struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

type draftFrame struct {
	Seq  int        `json:"seq"`
	Page *draftPage `json:"page,omitempty"`
	// Order has the IDs, and Items those that are not as the browser knows them.
	Order []int             `json:"order,omitempty"`
	Items []json.RawMessage `json:"items,omitempty"`
	Shown *draftShown       `json:"shown,omitempty"`
	// All are the answers for all of those asked at once, none if that is one.
	All json.RawMessage `json:"all,omitempty"`
	// Made is said once.
	Made *draftMade `json:"made,omitempty"`
	// Marks are all that there is with Checks.
	Marks *draftMarks `json:"marks,omitempty"`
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
	Diff   string       `json:"diff,omitempty"`
	Says   string       `json:"says,omitempty"`
	Fields []draftField `json:"fields,omitempty"`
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
	id    int
	asks  bool
	says  string
	lines *yamledit.Line
	field *string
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
		Changed: func() { p.dirty = true }, Recheck: p.look,
		Made: func(i *manifest.Item) {
			p.made = &draftMade{GVR: i.GVR, Namespace: i.Namespace, Name: i.Name, Says: i.Told()}
		},
	})
	if p.checks = req.Checks; p.checks {
		return
	}
	b.follow(ctx, b.topics("config:updated", "kubeconfigs:updated"), func() { p.dirty = true })
	p.d.Put(req.Text)
	p.d.Check()
	if why := p.d.Unready(); why != "" {
		p.d.Trouble = "This cannot be read: " + why
	}
}

// look finds what is wrong with the text that is being written.
func (p *draftPanel) look() {
	if p.again = p.looking; p.again || p.text == nil {
		return
	}
	p.looking = true
	of := *p.text
	go func() {
		out := &draftMarks{Seq: of.Seq, Marks: []draftMark{}}
		wrong := p.d.Wrong(of.Text)
		for _, e := range wrong[:min(len(wrong), mostMarks)] {
			out.Marks = append(out.Marks, draftMark{Line: e.Line, Text: editor.Brief(e.Text)})
		}
		p.post(func() {
			if of.Seq == p.text.Seq && (p.told == nil || p.told.Seq != out.Seq || !slices.Equal(p.told.Marks, out.Marks)) {
				p.marks, p.told = out, out
			}
			if p.looking = false; p.again {
				p.look()
			}
		})
	}()
}

func (p *draftPanel) heard(msg panelMessage) {
	if p.checks {
		if msg.Type == "text" {
			p.text = &msg.panelDraftMessage
			p.look()
		}
		return
	}
	switch msg.Type {
	case "show":
		p.at = msg.ID
	case "choose":
		var items []*manifest.Item
		for _, item := range p.d.Asked() {
			if slices.Contains(msg.IDs, item.ID) {
				items = append(items, item)
			}
		}
		p.d.Choose(msg.Choice, items...)
	case "send":
		if msg.Seq == p.seq && !p.dirty {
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
	if p.checks {
		f.Marks, p.marks = p.marks, nil
		return f, f.Marks != nil
	}
	d := p.d
	p.dirty = false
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
	if news = f.All != nil || f.Page != nil || f.Order != nil || f.Items != nil || f.Shown != nil || f.Made != nil; news {
		p.seq++
	}
	f.Seq = p.seq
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
	asks, changes, says := p.d.Detail(i)
	key := draftKey{id: i.ID, asks: asks, says: says}
	if changes != nil {
		key.lines = &changes[0]
	}
	if asks {
		key.field = &i.Fields()[0].Field
	}
	if key == p.shown {
		return nil
	}
	p.shown = key
	out := &draftShown{ID: i.ID, Says: says, Diff: diffText(changes)}
	if asks {
		for _, c := range i.Fields() {
			out.Fields = append(out.Fields, draftField{Field: visible.Name(c.Field), Manager: visible.Name(c.Manager), From: visible.Name(c.From), To: visible.Name(c.To), Why: manifest.Unshown(c)})
		}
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
		kept, err := backend.SendManifest(b.s.deps.Resource.For(ctx), string(id), m, ticket)
		b.deliver(ctx, func() { fn(kept, err) })
	}()
}

// Templates and Schema are for a text that is written in the native client.
func (b draftBackend) Templates(context.Context, cluster.ContextID, backend.Kind, func([]resource.Template, error)) {
}

func (b draftBackend) Schema(context.Context, cluster.ContextID, backend.Kind, func(map[string]any, error)) {
}
