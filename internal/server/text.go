package server

import (
	"context"
	"slices"

	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/manifest"
)

// textPanel is what helps with writing YAML in the web app, for one editor and over a
// websocket (/ws/yaml): what is wrong with the text, what can stand at a place of it and
// what a field is, as the native client's editor has them. The text comes with each
// question. It goes where saving it does, and nothing of it is kept.
//
// The messages have the values of Secrets. They are not for logs.
type textPanel struct {
	*panelLoop
	help editor.Completer
	lint editor.Linter
	// learning: the cluster is still to say something that help needs.
	learning func() bool
	// learn asks the cluster for that, unless it is being asked or has said it. It is nil
	// where help does so by itself.
	learn func()

	// asked is the last question of a place, until there is an answer to it.
	asked, said *textMessage
	// text is the last one to be linted, told what was said of it, and marks are still
	// to be said. One look at it runs at a time, and again is whether there is a reason
	// for another one since it began.
	text           *textMessage
	looking, again bool
	marks, told    *textMessage
}

type textRequest struct {
	Context string `json:"context"`
	// Of is what the text is: an "object" of the Kind and GVR; "objects" of any, to be applied,
	// or with Create to be created; or a "value", with Schema or that of GVR.
	Of     string `json:"of"`
	GVR    string `json:"gvr"`
	Kind   string `json:"kind"`
	Create bool   `json:"create"`
	// Namespace is that of the objects that say none.
	Namespace string         `json:"namespace"`
	Schema    map[string]any `json:"schema"`
}

// panelTextMessage is a question; Seq says which one an answer is for. More than one may
// come for a "lint", as klados learns what the cluster has.
type panelTextMessage struct{ schema.Question }

type textMessage struct {
	Seq             int `json:"seq"`
	schema.Question `json:"-"`
	schema.Answer
}

func (s *Server) serveText(conn *websocket.Conn) {
	var req textRequest
	conn.SetReadLimit(draftRequestSize)
	if s.deps.Realtime == nil || s.deps.Resource == nil || s.deps.Schema == nil || asked(conn, &req) != nil {
		return
	}
	ctx, end := context.WithCancel(s.closing)
	defer end()
	p := &textPanel{panelLoop: newPanelLoop()}
	p.post(func() { p.open(ctx, s, req) })
	go func() {
		defer end()
		p.hear(conn, p.heard)
	}()
	p.run(ctx, conn.WriteJSON, func() bool { return false }, p.frame)
}

func (p *textPanel) open(ctx context.Context, s *Server, req textRequest) {
	if id, ok := s.deps.App.ContextID(req.Context); ok {
		req.Context = id
	}
	b := draftBackend{panelBackend{s: s, post: p.post, contextID: req.Context}}
	id := cluster.ContextID(req.Context)
	if req.Of != "object" && req.Of != "value" {
		opt := manifest.Options{
			Backend: b, Post: p.post, Window: s.closing, Context: id, Namespace: req.Namespace, Create: req.Create,
			Locked: func() string { return "" }, Changed: p.answer, Recheck: p.look,
		}
		if req.Create && req.GVR != "" {
			opt.Kind = backend.Kind{GVR: req.GVR}
			for _, k := range backend.KindsOf(s.deps.Realtime.Info.Resources(req.Context)) {
				if k.GVR == req.GVR {
					opt.Kind = k
				}
			}
		}
		d := manifest.Open(ctx, opt)
		p.help, p.lint, p.learning = d.Help(), d.Lint, d.Learning
		return
	}
	known, learning := req.Schema != nil, false
	of := schema.New(req.Schema)
	use := func() {
		p.help = &schema.Completer{Default: of}
		if p.lint = of.LintValue; req.Of == "object" {
			p.lint = of.LintObject
		}
	}
	use()
	p.learning = func() bool { return learning }
	p.learn = func() {
		if known || learning {
			return
		}
		learning = true
		b.Schema(ctx, id, backend.Kind{GVR: req.GVR, Kind: req.Kind}, func(got map[string]any, err error) {
			if learning = false; err == nil {
				known, of = true, schema.OfKind(got)
				use()
				p.look()
			}
			p.answer()
		})
	}
	p.learn()
}

func (p *textPanel) heard(msg panelMessage) {
	q := &textMessage{Seq: msg.Seq, Question: msg.Question}
	q.Type = msg.Type
	if p.learn != nil {
		p.learn()
	}
	switch msg.Type {
	case "lint":
		p.text = q
		p.look()
	case "complete", "hover":
		p.asked = q
		p.answer()
	}
}

// answer waits for the cluster if that may say more.
func (p *textPanel) answer() {
	q := p.asked
	if q == nil {
		return
	}
	if q.Answer = q.Of(p.help, p.lint); q.Offers == nil && q.Says == "" && p.learning() {
		return
	}
	p.said, p.asked = q, nil
}

// look finds what is wrong with the text.
func (p *textPanel) look() {
	if p.again = p.looking; p.again || p.text == nil {
		return
	}
	p.looking = true
	q, help, lint := *p.text, p.help, p.lint
	go func() {
		func() {
			defer caught.Panic(context.Background(), "checking a text", nil)
			q.Answer = q.Of(help, lint)
		}()
		p.post(func() {
			if q.Seq == p.text.Seq && (p.told == nil || p.told.Seq != q.Seq || !slices.Equal(p.told.Marks, q.Marks)) {
				p.marks, p.told = &q, &q
			}
			if p.looking = false; p.again {
				p.look()
			}
		})
	}()
}

func (p *textPanel) frame() (f any, news bool) {
	next := &p.said // somebody waits for that
	if p.said == nil {
		next = &p.marks
	}
	f, news = *next, *next != nil
	*next = nil
	return f, news
}
