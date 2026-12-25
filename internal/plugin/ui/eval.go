package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/celenv"
)

// The evaluator (docs/PLUGIN_UI.md, sections 3, 4 and 5): a pure function
// from a loaded template and its inputs to the resolved view model of
// schemas/ui-model.v1.json. It reads no clock (host.now is an input), does
// no I/O and keeps no state between calls, so the same inputs give the same
// model byte for byte. Data sources are resolved before it runs
// (sources.go); views, paged windows, forms and actions are described as
// far as a renderer needs them, and their behaviour is the panel manager's
// and RunAction's.

// Bindings are what a template reads besides itself.
type Bindings struct {
	// Object is the panel's object (per-object slots), stripped as the cache
	// stores it; nil for global slots.
	Object map[string]any
	// Output is this plugin's enricher output for Object (plugins.<own>).
	Output Output
	Host   Host
	// Overview holds the overview fields of Object, for a template that shows
	// them (Deps.Overview).
	Overview []OverviewField
	// Params are a page's route params or a dialog's params.
	Params map[string]any
	// Forms holds what the window has put into its forms, by form id; "" for
	// the inputs of a dialog or a flow. A form with no entry is as it opens.
	Forms map[string]FormValues
	// Input holds the values the user submits with the action that is resolved
	// (ResolveAction), by input id. Forms does not count for its form then.
	Input map[string]any
	// Data holds the results of the template's fn and metric sources and of
	// its lookups (ResolveSources), by source name. A source with no entry
	// is pending. const sources need no entry.
	Data map[string]DataResult
	// Metrics holds what is known of the answers to the queries of charts, by
	// MetricQuery.Identity. One with no entry is pending.
	Metrics map[string]*MetricAnswer
	// Drew is the last Result.Drew of the window.
	Drew map[string]string
	// Reads holds what is known of the objects that trees and graphs walk
	// through, by SourceRequest.Key. One with no entry is pending.
	Reads map[string]DataResult
	// Views holds the declared views' summaries, by name; a declared view
	// with no entry is pending.
	Views map[string]ViewSummary
	// Tables holds the state of tables by their model key: a view table's
	// row count, a paged table's window, open rows.
	Tables map[string]TableState
	// Kept is what the evaluations over the same inputs and forms share of their
	// paged tables; nil for one that stands alone.
	Kept *Kept
	// Tabs holds what a window chose in blocks, by their model key: the tab of a
	// tabs block (else its first visible one), how many entries of a list to show
	// (MaxShown).
	Tabs map[string]string
	// Missing names the elements the renderer lacks (section 9.2): a block
	// of such a type is replaced by its fallback.
	Missing []string
	// Kinds resolves group and kind to a GVR and tells whether the cluster
	// serves a GVR (discovery); nil leaves refs as the template wrote them.
	Kinds Kinds
	// Rights says what the user may do on the cluster; nil if nobody asks. It
	// turns actions off for the eye: what an action does is judged by the cluster.
	Rights Rights
	// Spent is what the panel has cost before: Sources and Views add to it,
	// and an evaluation has what is left of the budget.
	Spent uint64
}

// Host is the host part of the bindings (section 3.3).
type Host struct {
	// ClusterID is the context id; ClusterName its display name.
	ClusterID, ClusterName string
	ReadOnly               bool
	Version                string
	Capabilities           []string
	Health                 map[string]any
	// GVR is the kind of a listBanner or createForm template's list.
	GVR        string
	Namespaces []string
	Now        time.Time
	Plugin     string
	// PluginVersion is the plugin's version.
	PluginVersion string
	Settings      map[string]any
	// SettingDefaults are those of the settings' schema, SecretsSaved the
	// sensitive settings that have a value. Both are for a settings form alone.
	SettingDefaults map[string]any
	SecretsSaved    []string
	Locale          string
}

// OutputState is what is known of the plugin's output for the object
// (plugin.OutputState, which this package cannot import).
type OutputState uint8

const (
	OutputAbsent OutputState = iota
	OutputPending
	OutputFresh
	OutputStale
	OutputError
	OutputUnavailable
)

// Output is the plugin's output for the panel's object.
type Output struct {
	State OutputState
	Value any
	// StaleSince: for OutputStale, since when the value is outdated. A
	// value is drawn stale once that is StaleAfter old at Host.Now (3.10).
	StaleSince time.Time
	Reason     string
}

// StaleAfter is how old outdated plugin output or data is before the values
// that read it are marked stale (section 3.10).
const StaleAfter = 2 * time.Second

// ViewSummary is views.<name> (section 4.6.1).
type ViewSummary struct {
	Count  int
	Facets map[string]map[string]int
	// Sums holds int64, float64, or a quantity's text; a map of value to such for
	// a sum by a value.
	Sums map[string]any
	// Missing is, for a facet or a sum, how many rows it leaves out: the cell
	// is not known, or is no number, or its value is not among the most
	// frequent (of a list: how many of its items). For one name of both, the
	// larger.
	Missing map[string]int
	// Pending names the facets and sums ("facets.ready") that are not known
	// at all yet: what reads them waits.
	Pending []string
	// State is the view's state word ("live", "syncing", …) as the engine
	// reports it.
	State string
}

// TableState is a table's state outside the template.
type TableState struct {
	// Total is a view table's row count, for total in its title and footer.
	Total *int
	// Offset and Count are a paged table's window (default 0 and 100) of the rows
	// that have the words of Search, in the order of a column's id, "-" before it
	// for descending. Keys are those that the rows of the window had: it goes with
	// them.
	Offset, Count int
	Sort, Search  string
	Keys          []string
	// Expanded holds the keys of the rows whose expand blocks are open.
	Expanded []string
}

// Rights is services.Rights.
type Rights interface {
	// Refused is why the user may not do action ("patch", "patch:<subresource>",
	// "delete", "edit", "exec" or a command of klados' own templates) to an
	// object, "" if they may or it is not known.
	Refused(action, gvr, namespace, name string) string
}

// Kinds is the cluster's discovery, as far as refs need it.
type Kinds interface {
	// Resolve gives the GVR of group and kind, when the cluster serves it.
	Resolve(group, kind string) (gvr string, ok bool)
	// Served tells whether the cluster serves gvr.
	Served(gvr string) bool
	// ClusterScoped tells whether gvr is known to have no namespaces.
	ClusterScoped(gvr string) bool
	// Kind is what the objects of gvr call themselves, "" when that is not known.
	Kind(gvr string) string
}

// Status is a panel's outcome (PanelState.status).
type Status uint8

const (
	StatusOK Status = iota
	StatusPending
	StatusError
	StatusUnavailable
)

// Result is one evaluation.
type Result struct {
	// Model is nil when the template is hidden or failed as a whole.
	Model *Model
	// JSON is Model as PanelState carries it, at most MaxModelBytes.
	JSON []byte
	// Hidden: the template's when is false; the contribution is absent.
	Hidden  bool
	Status  Status
	Message string
	// TooExpensive: the evaluation ran past the panel's cost budget (section
	// 5.6); the panel shows Message, naming the plugin, and the panel manager
	// counts it.
	TooExpensive bool
	// Late: it ran out of time within its budget, which a busy machine does
	// to any template. There is nothing to show of it.
	Late bool
	// Diagnostics lists each failed expression once, for the log and the
	// plugin page's problems.
	Diagnostics []Diagnostic
	// Cost is what the evaluation cost, in cost units (celenv.Usage.Total),
	// Bindings.Spent included.
	Cost uint64
	// Tables are the view tables, by their model key.
	Tables map[string]ViewTable
	// Metrics are the queries of its charts, by their identity.
	Metrics map[string]MetricQuery
	// Drew has the identities of the queries whose samples the charts show. Those of
	// another range than the user chose last are in no Metrics, and stay until there are
	// others.
	Drew map[string]string
	// Reads are the objects and lists that its trees and graphs walk through, by
	// their key. Their answers (Resolve) belong in Bindings.Reads, and may lead to
	// more.
	Reads map[string]SourceRequest
	// Windows are the paged tables, by their model key, as they were drawn.
	Windows map[string]TableState
	// Texts are the long texts, whole, by the key of their code block (size).
	Texts map[string]string
	// Secrets are the values of Secrets that the model offers to reveal, by name.
	Secrets []SecretKey
}

// ViewTable is what the panel manager must know of a view table.
type ViewTable struct {
	// Query selects its rows, as ViewRequest.Query.
	Query map[string]any
	// Total: its title or footer reads total, so how many rows it has belongs
	// in Bindings.Tables, and changes the model.
	Total bool
}

// Diagnostic is one failed expression.
type Diagnostic struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Expr    string `json:"expr"`
	Kind    string `json:"kind"` // error, cost, budget, input, type, limit
	Message string `json:"message"`
}

// Failure is an expression that failed in a panel of the plugin's present
// load, and how many evaluations it failed in. It has no message, which may
// quote the object.
type Failure struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Expr   string `json:"expr"`
	Kind   string `json:"kind"`
	Count  int    `json:"count"`
}

// Limits of the resolved model (section 5.6).
const (
	MaxModelNodes  = 5_000
	MaxModelBytes  = 512 << 10
	MaxStringBytes = 64 << 10
	MaxCodeBytes   = 1 << 20
	// MaxRows is what a rows table shows until more is asked for, MaxPagedRows
	// caps a paged one (4.6.1).
	MaxRows      = 200
	MaxPagedRows = 10_000
	// DefaultWindow is a paged table's first window.
	DefaultWindow = 100
	// MaxListItems is what every other list shows until more is asked for, and
	// caps those without a "Show more" (steps, conditions, a tree's children at
	// one level).
	MaxListItems = 200
)

// ev is one evaluation.
type ev struct {
	ctx context.Context
	t   *Template
	p   *plan
	in  *Bindings
	// self is the panel's object without plugin output, whoever bound it: a
	// template reads its own plugin's output as plugins.<own> only.
	self map[string]any

	host    map[string]any
	plugins map[string]any
	data    map[string]any
	sources map[string]any
	views   map[string]any
	// pendingTallies are the facets and sums not known yet ("nodes.facets.ready").
	pendingTallies []string
	// dataSt holds the sources that did not resolve; dataOrder all names.
	dataSt    map[string]res
	dataOrder []string
	dataStale map[string]bool
	// queries are what its charts ask for.
	queries map[string]MetricQuery
	drew    map[string]string // Result.Drew
	// reads are what its trees and graphs walk through.
	reads map[string]SourceRequest
	// dots are the references whose objects' health is shown.
	dots []*Ref
	// outputBlocked is the state of expressions that read plugin output
	// that is not there; outputStale marks those that read outdated output.
	outputBlocked res
	// untold is why the last block could not tell whether it is shown.
	untold      string
	outputStale bool

	cost    uint64
	stopMsg string

	nodes, bytes int
	cut          bool
	notices      []string
	noticeSeen   map[string]bool
	truncated    bool
	// asked: some list shows more than the template's own number; noMore: none
	// may, because that was too expensive.
	asked, noMore bool
	// The whole of the texts that the model has the beginning of, their size, and
	// that of the texts in the model.
	texts        map[string]string
	kept, inline int

	tables   map[string]ViewTable
	windows  map[string]TableState
	made     *Draft // of a createForm
	diags    []Diagnostic
	diagSeen map[string]bool
	// letFailed has the failures of lets, and what to say of each when it has been
	// told (why): one mistake is one text, whatever reads the let.
	letFailed map[string]string
	letTold   map[string]bool
	printer   *message.Printer
	missing   map[string]bool
	live      map[*pnode]*formRun // the live forms, evaluated before the rest
	drawn     []string            // the ids of the forms drawn
	// untouched: forms are evaluated as if nobody had put anything in.
	untouched bool
	secrets   []SecretKey

	// For ResolveAction: the action looked for, and the view table row it
	// runs on, whose metadata tells it from other objects.
	want    *wanted
	check   *FormCheck // of the form whose submit is wanted
	rowRef  *Ref
	rowMeta map[string]any
}

// SecretKey names one value of a Secret.
type SecretKey struct{ Namespace, Name, Key string }

// Evaluate resolves template t with in. It never panics on any input, and
// errors stay in the element that failed.
func Evaluate(ctx context.Context, t *Template, in *Bindings) *Result {
	return evaluate(ctx, t, in, "", false)
}

// EvaluateDialog resolves dialog id of t as a panel of its own (9.5 13).
func EvaluateDialog(ctx context.Context, t *Template, id string, in *Bindings) *Result {
	return evaluate(ctx, t, in, id, false)
}

func evaluate(ctx context.Context, t *Template, in *Bindings, dialog string, noMore bool) (out *Result) {
	if in == nil {
		in = &Bindings{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev := newEv(ctx, t, in)
	ev.noMore = noMore
	defer func() {
		if r := recover(); r != nil {
			caught.Log(ctx, "evaluating a template", r)
			out = &Result{Status: StatusError, Message: fmt.Sprintf("%s: the evaluator failed: %v", t.File, caught.Err)}
		}
	}()
	res := ev.template(dialog)
	ev.health()
	res.Diagnostics, res.Cost, res.Tables = ev.diags, ev.cost, ev.tables
	res.Texts, res.Secrets, res.Metrics, res.Reads, res.Windows = ev.texts, ev.secrets, ev.queries, ev.reads, ev.windows
	res.Drew = ev.drew
	if ev.stopMsg != "" {
		late := ev.stopMsg == overTime
		if ev.asked && !late {
			return evaluate(ctx, t, in, dialog, true)
		}
		return &Result{Status: StatusError, TooExpensive: !late, Late: late, Message: capitalize(ev.stopMsg) + OfPlugin(in.Host.Plugin), Diagnostics: ev.diags, Cost: ev.cost}
	}
	if res.Model != nil {
		ev.fit(res)
	}
	return res
}

// withoutPlugins is an object as a template sees it whole.
func withoutPlugins(obj map[string]any) map[string]any {
	if _, ok := obj[nPlugins]; !ok {
		return obj
	}
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		if k != nPlugins {
			out[k] = v
		}
	}
	return out
}

func newEv(ctx context.Context, t *Template, in *Bindings) *ev {
	ev := &ev{ctx: ctx, t: t, p: t.getPlan(), in: in, self: withoutPlugins(in.Object), drew: map[string]string{}}
	h := in.Host
	ns := make([]any, len(h.Namespaces))
	for i, n := range h.Namespaces {
		ns[i] = n
	}
	caps := make([]any, len(h.Capabilities))
	for i, c := range h.Capabilities {
		caps[i] = c
	}
	health := h.Health
	if health == nil {
		health = map[string]any{}
	}
	settings := h.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	locale := h.Locale
	if locale == "" {
		locale = "en"
	}
	ev.host = map[string]any{
		"cluster":    map[string]any{"id": h.ClusterID, "name": h.ClusterName, "readOnly": h.ReadOnly, "version": h.Version, "capabilities": caps, "health": health},
		"gvr":        h.GVR,
		"namespaces": ns,
		"now":        h.Now.UTC(),
		"plugin":     map[string]any{"name": h.Plugin, "version": h.PluginVersion},
		"settings":   settings,
		"locale":     locale,
	}
	ev.bindOutput(in.Output, in.Object != nil)
	ev.views = map[string]any{}
	for name, v := range in.Views {
		facets := map[string]any{}
		for f, counts := range v.Facets {
			m := map[string]any{}
			for val, n := range counts {
				m[val] = int64(n)
			}
			facets[f] = m
		}
		missing := map[string]any{}
		for n, rows := range v.Missing {
			missing[n] = int64(rows)
		}
		sums := v.Sums
		if sums == nil {
			sums = map[string]any{}
		}
		ev.views[name] = map[string]any{"count": int64(v.Count), "facets": facets, "sums": sums, "missing": missing, "state": v.State}
		for _, p := range v.Pending {
			ev.pendingTallies = append(ev.pendingTallies, name+"."+p)
		}
	}
	if len(in.Missing) > 0 {
		ev.missing = map[string]bool{}
		for _, m := range in.Missing {
			ev.missing[m] = true
		}
	}
	ev.spend(in.Spent)
	return ev
}

// bindOutput binds plugins.<own> for the panel's object, or for a row.
func (ev *ev) bindOutput(out Output, hasObject bool) {
	h := ev.in.Host
	ev.plugins, ev.outputBlocked, ev.outputStale = nil, res{}, false
	switch out.State {
	case OutputFresh, OutputStale:
		ev.plugins = map[string]any{ev.t.ownKey(): out.Value}
		if out.State == OutputStale && !out.StaleSince.IsZero() && h.Now.Sub(out.StaleSince) >= StaleAfter {
			ev.outputStale = true
		}
	case OutputError:
		ev.outputBlocked = res{st: stError, msg: "the plugin's output for this object failed: " + orText(out.Reason, "unknown error"), source: true}
	case OutputUnavailable:
		ev.outputBlocked = res{st: stUnavailable, msg: fmt.Sprintf("plugin %s is unavailable for this kind", h.Plugin)}
	default:
		if hasObject {
			ev.outputBlocked = res{st: stPending}
		} else {
			ev.outputBlocked = res{st: stUnavailable, msg: "this place shows no object"}
		}
	}
}

// ownKey is the plugin's key under plugins, which the loader recorded in
// each expression's reads; the template keeps it for the evaluator.
func (t *Template) ownKey() string { return t.OwnKey }

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}

// template evaluates the template's own fields, its data and let, and its
// content.
func (ev *ev) template(dialog string) *Result {
	root := ev.p.root
	in := ev.in
	base := &bind{ev: ev, self: ev.self}
	if in.Params != nil || ev.t.Slot == "page" || dialog != "" {
		base.params = in.Params
		if base.params == nil {
			base.params = map[string]any{}
		}
		base.has |= hasParams
	}
	if f := root.get("when"); f != nil && f.expr != nil {
		r := ev.eval(f.expr, base)
		switch {
		case r.st == stPending:
			return &Result{Status: StatusPending}
		case r.st == stUnavailable:
			return &Result{Status: StatusUnavailable, Message: r.msg}
		case r.st == stError:
			return &Result{Status: StatusError, Message: r.msg}
		case r.v != true:
			return &Result{Hidden: true}
		}
	}
	ev.bindData(root, base)
	var sc *bind
	if dialog == "" {
		sc = ev.bindLive(ev.p.live[""], root.child("let"), base)
	} else {
		sc = ev.bindDialog(dialog, root.child("let"), base)
	}
	m := &Model{Model: ModelVersion, Slot: ev.t.Slot, Template: ev.t.ID}
	if r := ev.text(root.get("label"), base); r.ok() {
		m.Label = ev.out(r.str())
	}
	if in.Host.ReadOnly {
		m.ReadOnly = ev.readOnly()
	}
	defer func() { m.Draft = ev.made }()
	if dialog != "" {
		m.Template = ev.t.ID + "#" + dialog
		d := root.child("dialogs").child(dialog)
		if d == nil {
			return &Result{Status: StatusError, Message: fmt.Sprintf("%s: there is no dialog %s", ev.t.File, dialog)}
		}
		m.Dialog = ev.dialog(d, sc, "dialog:"+dialog, nil)
		return &Result{Model: m}
	}
	switch {
	case root.has("blocks"):
		m.Blocks = ev.blocks(root.list("blocks"), sc, "")
	case root.has("steps"):
		m.Dialog = ev.dialog(root, sc, "flow", root.get("submit"))
		if m.Dialog.Title == "" {
			m.Dialog.Title = m.Label
		}
	case root.has("value"):
		m.Value = ev.value(root.get("value"), sc, valueCtx{key: "value"})
		if f := root.get("onClick"); f != nil && f.node != nil {
			m.OnClick = ev.action(f.node, sc, "onClick", actionCtx{})
		}
	case root.has("action"):
		m.Action = ev.action(root.child("action"), sc, "action", actionCtx{})
	case root.has("actions"):
		m.Actions = ev.actions(root.list("actions"), sc, "actions", actionCtx{})
	case root.has("entry"):
		m.Entry = ev.entry(root.child("entry"), sc)
	}
	return &Result{Model: m}
}

func (ev *ev) readOnly() *ReadOnly {
	h := ev.in.Host
	name := orText(h.ClusterName, h.ClusterID)
	return &ReadOnly{Cluster: name, Reason: "Read-only mode is on for " + name}
}

// refused is why the user may not do action to an object, "" if they may.
func (ev *ev) refused(action string, of *Ref) string {
	if action == "" || ev.in.Rights == nil || of == nil || of.GVR == "" || of.Name == "" {
		return ""
	}
	return ev.in.Rights.Refused(action, of.GVR, of.Namespace, of.Name)
}

// locked is why nothing can be done here by action, nil if it can.
func (ev *ev) locked(action string, of *Ref) *ReadOnly {
	if ev.in.Host.ReadOnly {
		return ev.readOnly()
	}
	if why := ev.refused(action, of); why != "" {
		return &ReadOnly{Cluster: ev.readOnly().Cluster, Reason: ev.out(why)}
	}
	return nil
}

// lets evaluates a let map in order: each name reads the names before it.
// A name that fails is recorded, and expressions that read it take its
// state.
func (ev *ev) lets(n *pnode, s *bind) *bind {
	if n == nil || len(n.f) == 0 {
		return s
	}
	c := *s
	c.lets = make(map[string]any, len(s.lets)+len(n.f))
	for k, v := range s.lets {
		c.lets[k] = v
	}
	if len(s.letSt) > 0 {
		c.letSt = make(map[string]res, len(s.letSt))
		for k, v := range s.letSt {
			c.letSt[k] = v
		}
	}
	for _, name := range n.lets {
		r := ev.evalVal(n.f[name].expr, &c, true)
		if !r.ok() {
			if c.letSt == nil {
				c.letSt = map[string]res{}
			}
			if _, relayed := ev.letFailed[r.msg]; r.st == stError && !r.source && !relayed {
				r.msg = "let." + name + ": " + r.msg
				if ev.letFailed == nil {
					ev.letFailed = map[string]string{}
				}
				ev.letFailed[r.msg] = fmt.Sprintf("let.%s failed: %s", name, n.f[name].expr.place())
			}
			c.letSt[name] = r
			delete(c.lets, name)
			continue
		}
		delete(c.letSt, name)
		c.lets[name] = r.v
	}
	return &c
}

// why is the text of an element that failed. That of a failed let is told once.
func (ev *ev) why(msg string) string {
	if short, ok := ev.letFailed[msg]; ok {
		if ev.letTold[msg] {
			return ev.out(short)
		}
		if ev.letTold == nil {
			ev.letTold = map[string]bool{}
		}
		ev.letTold[msg] = true
	}
	return ev.out(msg)
}

// out accounts a model string against the model's limits and truncates it
// at MaxStringBytes.
func (ev *ev) out(s string) string {
	return ev.outLimit(s, MaxStringBytes)
}

func (ev *ev) outLimit(s string, limit int) string {
	if len(s) > limit {
		s = cutString(s, limit)
		ev.notice(fmt.Sprintf("A text longer than %d KiB was cut.", limit>>10))
	}
	n := jsonLen(s)
	if ev.bytes+n > MaxModelBytes-modelSlack {
		// The model is full: this string gets what is left, escaped at worst.
		ev.full()
		s = cutString(s, max(0, MaxModelBytes-modelSlack-ev.bytes)/6)
		n = jsonLen(s)
	}
	ev.bytes += n
	return s
}

// modelSlack keeps room under MaxModelBytes for what the running count
// does not see exactly (the notices, the last nodes' punctuation).
const modelSlack = 16 << 10

func (ev *ev) full() {
	if !ev.cut {
		ev.cut = true
		ev.notice(fmt.Sprintf("Content past %d KiB is not shown.", MaxModelBytes>>10))
	}
}

// cutString cuts s to at most n bytes at a character boundary and marks it
// with "…".
func cutString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

// nodeBytes is what a node's field names and punctuation take, about,
// beside its strings; fit corrects the rest.
const nodeBytes = 48

// jsonLen is s's length as JSON writes it: quotes, control characters and
// <, > and & are escaped.
func jsonLen(s string) int {
	n := len(s) + 2
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c < 0x20 || c == '<' || c == '>' || c == '&':
			n += 5
		case c == '"' || c == '\\':
			n++
		}
	}
	return n
}

// node accounts one model node; false when the model is full.
func (ev *ev) node() bool {
	if ev.cut {
		return false
	}
	ev.nodes++
	ev.bytes += nodeBytes
	if ev.bytes > MaxModelBytes-modelSlack {
		ev.full()
		return false
	}
	if ev.nodes > MaxModelNodes {
		ev.cut = true
		ev.notice(fmt.Sprintf("Content past %d elements is not shown.", MaxModelNodes))
		return false
	}
	return true
}

func (ev *ev) notice(n string) {
	if ev.noticeSeen[n] {
		return
	}
	if ev.noticeSeen == nil {
		ev.noticeSeen = map[string]bool{}
	}
	ev.noticeSeen[n] = true
	ev.notices = append(ev.notices, n)
}

// ident accounts a string that names something (an object, a kind, a
// filter): it is never cut, because a name cut short is another name. Its
// length is checked where it is read (checkNames).
func (ev *ev) ident(s string) string {
	if ev.bytes += jsonLen(s); ev.bytes > MaxModelBytes-modelSlack {
		ev.full()
	}
	return s
}

// maxName is longer than any name, namespace, label or kind of Kubernetes.
const maxName = 512

func checkNames(what string, names ...string) error {
	for _, n := range names {
		if len(n) > maxName {
			return fmt.Errorf("%s: %s is no name: it has %d characters", what, describeValue(n), len(n))
		}
	}
	return nil
}

// jsonValue is a value of an expression as the model carries it in JSON (dialog
// params, a form's value); false when it does not fit.
func (ev *ev) jsonValue(v any) (any, bool) {
	left := int64(max(0, MaxModelBytes-modelSlack-ev.bytes))
	n := celenv.SizeOf(v, left)
	if n > left {
		ev.full()
		return nil, false
	}
	ev.bytes += int(n)
	return jsonSafe(v, 0), true
}

// points is how many of n points of a series the model has room for, each
// taking size bytes.
func (ev *ev) points(n, size int) int {
	room := max(0, MaxModelBytes-modelSlack-ev.bytes) / size
	if n > room {
		n = room
		ev.full()
	}
	ev.bytes += n * size
	return n
}

// fit adds the notices, serialises the model and makes sure it is within
// MaxModelBytes: the running count is close, and blocks are dropped from
// the end for what it missed.
func (ev *ev) fit(r *Result) {
	m := r.Model
	m.Notices = ev.notices
	if modelBytes(m, 2*MaxModelBytes) >= 2*MaxModelBytes {
		// Not worth writing to find out where it could be cut.
		ev.drop(m)
	}
	b, err := json.Marshal(m)
	if err == nil && len(b) > MaxModelBytes {
		if b, err = ev.trim(m); err == nil && len(b) > MaxModelBytes {
			ev.drop(m)
			b, err = json.Marshal(m)
		}
	}
	if err != nil {
		*r = Result{Status: StatusError, Message: fmt.Sprintf("%s: the view cannot be drawn: %v", ev.t.File, err), Diagnostics: r.Diagnostics, Cost: r.Cost}
		return
	}
	r.JSON = b
}

// trim keeps the blocks that fit, in order.
func (ev *ev) trim(m *Model) ([]byte, error) {
	blocks := m.Blocks
	m.Blocks = nil
	if n := fmt.Sprintf("Content past %d KiB is not shown.", MaxModelBytes>>10); !containsString(m.Notices, n) {
		m.Notices = append(m.Notices, n)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	size, keep := len(b)+len(`"blocks":[],`), 0
	for _, bl := range blocks {
		b, err := json.Marshal(bl)
		if err != nil {
			return nil, err
		}
		if size += len(b) + 1; size > MaxModelBytes {
			break
		}
		keep++
	}
	m.Blocks = blocks[:keep]
	return json.Marshal(m)
}

// drop leaves a model without its content.
func (ev *ev) drop(m *Model) {
	*m = Model{Model: m.Model, Slot: m.Slot, Template: m.Template, ReadOnly: m.ReadOnly,
		Notices: []string{fmt.Sprintf("The content is larger than %d KiB and is not shown.", MaxModelBytes>>10)}}
}

func (ev *ev) print() *message.Printer {
	if ev.printer == nil {
		tag, err := language.Parse(orText(ev.in.Host.Locale, "en"))
		if err != nil {
			tag = language.English
		}
		ev.printer = message.NewPrinter(tag)
	}
	return ev.printer
}
