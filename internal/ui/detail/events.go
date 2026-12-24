package detail

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/tone"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Event is one that the cluster reported about an object.
type Event struct {
	UID, Namespace string
	Warning        bool
	Reason         string
	Message        string
	Count          int
	// First and Last are zero if it does not say.
	First, Last time.Time
	Source      string
	// Host is where the Source runs, "" if it does not say.
	Host string
	// Names are the objects that the message names, in its order.
	Names []Named
	// About is the object that the event is about, with the GVR "" if the
	// cluster does not serve its kind, and AboutUID which one of that name. Other
	// is one that it is also about, nil for none.
	About    Named
	AboutUID string
	Other    *Named

	version uint64
}

// Type is as the cluster has it.
func (e *Event) Type() string {
	if e.Warning {
		return "Warning"
	}
	return "Normal"
}

// Named is an object that an event names; From and To are where in its message.
type Named struct {
	From, To int
	Text     string
	Ref      realtime.ObjectRef
}

func (h *Host) readEvents(l backend.List) {
	h.EventsRest = restOf(l.Status())
	if _, total, _ := l.Keys(0, 1); !h.EventsRest.Known && total == 0 {
		return // what there was stays until there is an answer
	}
	win := l.Window(realtime.WindowRequest{Limit: most})
	known, out := make(map[string]*Event, len(win.Records)), make([]Event, 0, len(win.Records))
	for _, rec := range win.Records {
		if rec == nil || rec.Object.None() {
			continue
		}
		e := h.known[rec.UID]
		if e == nil || e.version != rec.Version {
			e = h.event(rec)
		}
		known[rec.UID] = e
		out = append(out, *e)
	}
	slices.SortStableFunc(out, func(a, b Event) int { return b.Last.Compare(a.Last) })
	h.known, h.Events, h.Total = known, out, win.Total
}

func (h *Host) event(rec *realtime.Record) *Event { return EventOf(h.to.Context, rec, h.site.Served) }

// EventOf reads an event of a context. served is Site.Served.
func EventOf(context string, rec *realtime.Record, served func(apiVersion, kind string) (backend.Kind, bool)) *Event {
	type reference struct{ APIVersion, Kind, Namespace, Name, UID string }
	var o struct {
		Metadata struct {
			CreationTimestamp string `json:"creationTimestamp"`
		} `json:"metadata"`
		Type, Reason, Message, FirstTimestamp, LastTimestamp, EventTime string
		ReportingComponent                                              string
		Count                                                           int
		Source                                                          struct{ Component, Host string }
		InvolvedObject                                                  reference
		Related                                                         *reference
		Series                                                          struct {
			Count            int
			LastObservedTime string
		}
	}
	_ = json.Unmarshal(rec.Object.JSON(), &o) // what cannot be read is not shown
	e := &Event{UID: rec.UID, Namespace: rec.Namespace, Warning: o.Type == "Warning", Reason: o.Reason, Message: o.Message, Count: cmp.Or(o.Series.Count, o.Count, 1), version: rec.Version}
	// As the columns have them (enrichers.EventEnricher).
	e.First = moment(o.FirstTimestamp, o.EventTime, o.Metadata.CreationTimestamp)
	if e.Last = moment(o.Series.LastObservedTime, o.LastTimestamp); e.Last.IsZero() {
		e.Last = e.First
	}
	if e.First.IsZero() {
		e.First = e.Last
	}
	e.Source, e.Host = cmp.Or(o.Source.Component, o.ReportingComponent), o.Source.Host
	e.Names = named(o.Message)
	for i := range e.Names {
		if e.Names[i].Ref.Context = context; e.Names[i].Ref.GVR != gvrNodes {
			e.Names[i].Ref.Namespace = rec.Namespace
		}
	}
	name := func(r reference) Named {
		return object(context, cmp.Or(r.Namespace, rec.Namespace), r.APIVersion, r.Kind, r.Name, served)
	}
	e.About, e.AboutUID = name(o.InvolvedObject), o.InvolvedObject.UID
	if r := o.Related; r != nil && r.Name != "" {
		if other := name(*r); other.Ref.GVR != "" {
			e.Other = &other
		}
	}
	return e
}

// object is one that a reference names, with the GVR "" if its kind is not
// served.
func object(context, namespace, apiVersion, kind, name string, served func(apiVersion, kind string) (backend.Kind, bool)) Named {
	n := Named{Text: kind + "/" + name, Ref: realtime.ObjectRef{Context: context, Name: name}}
	if k, ok := served(apiVersion, kind); ok {
		if n.Ref.GVR = k.GVR; k.Namespaced {
			n.Ref.Namespace = namespace
		}
	}
	return n
}

func moment(texts ...string) time.Time {
	for _, s := range texts {
		if at, err := time.Parse(time.RFC3339, s); err == nil {
			return at
		}
	}
	return time.Time{}
}

const gvrNodes = "core.v1.nodes"

// shapes are messages of well-known controllers; the group is the name of an
// object. They are those of event-refs.ts.
var shapes = []struct {
	re  *regexp.Regexp
	gvr string
}{
	{regexp.MustCompile(`(?i)\b(?:Created|Deleted) pod: ?([a-z0-9][a-z0-9.-]*)`), "core.v1.pods"},
	{regexp.MustCompile(`\b(?:create|delete) Pod ([a-z0-9][a-z0-9.-]*) in StatefulSet`), "core.v1.pods"},
	{regexp.MustCompile(`(?i)\bScaled (?:up|down) replica set (?:[a-z0-9.-]+/)?([a-z0-9][a-z0-9.-]*)`), "apps.v1.replicasets"},
	{regexp.MustCompile(`(?i)\b(?:Created|Deleted|Saw completed) job:? ([a-z0-9][a-z0-9.-]*)`), "batch.v1.jobs"},
	{regexp.MustCompile(`\bSuccessfully assigned [a-z0-9.-]+/[a-z0-9.-]+ to ([a-z0-9][a-z0-9.-]*)`), gvrNodes},
}

func named(message string) []Named {
	var all []Named
	for _, s := range shapes {
		for _, m := range s.re.FindAllStringSubmatchIndex(message, -1) {
			// A name never ends in the punctuation of a sentence.
			name := strings.TrimRight(message[m[2]:m[3]], ".-")
			if name != "" {
				all = append(all, Named{From: m[2], To: m[2] + len(name), Text: name, Ref: realtime.ObjectRef{GVR: s.gvr, Name: name}})
			}
		}
	}
	slices.SortFunc(all, func(a, b Named) int { return a.From - b.From })
	return slices.CompactFunc(all, func(a, b Named) bool { return b.From < a.To })
}

// EventModel is the page of an event as a panel's model. about is the object that
// the event is about, as far as it is known, and served is Site.Served.
func EventModel(ref realtime.ObjectRef, rec *realtime.Record, about Followed, served func(apiVersion, kind string) (backend.Kind, bool)) []byte {
	e := EventOf(ref.Context, rec, served)
	link := func(n Named) node {
		if n.Ref.GVR == "" {
			return text(n.Text)
		}
		to := node{"gvr": n.Ref.GVR, "name": n.Ref.Name}
		if n.Ref.Namespace != "" {
			to["namespace"] = n.Ref.Namespace
		}
		return node{"t": "ref", "ref": to, "text": n.Text, "copy": n.Ref.Name}
	}
	when := func(at time.Time) node { return node{"t": "time", "at": at.Format(time.RFC3339)} }
	items := []node{
		{"label": "Type", "value": node{"t": "badge", "text": e.Type(), "tone": map[bool]string{true: tone.Error, false: "neutral"}[e.Warning]}},
		{"label": "Reason", "value": text(e.Reason)},
		{"label": "Object", "value": link(e.About)},
	}
	add := func(label string, value node) { items = append(items, node{"label": label, "value": value}) }
	var blocks []node
	is := about.Record != nil && (e.AboutUID == "" || about.Record.UID == e.AboutUID)
	if is {
		for _, o := range MetaOf(about.Record).Owners {
			if o.Controller {
				add("Controlled By", link(object(ref.Context, about.Record.Namespace, o.APIVersion, o.Kind, o.Name, served)))
			}
		}
	}
	gone := ""
	switch phase, _ := about.State(false); {
	case about.Record != nil && !is:
		gone = "This is about another " + e.About.Text + ", which is gone. The one in the cluster now has only its name."
	case phase == Gone || phase == Missing:
		gone = e.About.Text + " is not in the cluster any more."
	}
	if gone != "" {
		blocks = append(blocks, node{"t": "callout", "k": "gone", "body": gone, "tone": "info", "live": true})
	}
	if e.Other != nil {
		add("Also about", link(*e.Other))
	}
	for _, n := range e.Names {
		add("In the message", link(n))
	}
	add("Namespace", link(Named{Text: e.Namespace, Ref: realtime.ObjectRef{GVR: "core.v1.namespaces", Name: e.Namespace}}))
	add("Count", text(strconv.Itoa(e.Count)))
	add("Last seen", when(e.Last))
	add("First seen", when(e.First))
	if e.Source != "" {
		add("Source", text(e.Source))
	}
	if e.Host != "" {
		add("Host", text(e.Host))
	}
	blocks = append(blocks, section("message", "Message", node{"t": "code", "k": "text", "text": e.Message, "wrap": true}), section("details", "Details", node{"t": "fields", "k": "fields", "items": items}))
	out, _ := json.Marshal(node{"model": "model/1.0", "slot": "detailTab", "template": Overview, "blocks": blocks})
	return out
}

// Chosen are the events of some types ("Warning", "Normal"), all without any.
func (h *Host) Chosen(types ...string) []Event {
	if len(types) == 0 {
		return h.Events
	}
	return slices.DeleteFunc(slices.Clone(h.Events), func(e Event) bool { return !slices.Contains(types, e.Type()) })
}
