package detail

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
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
	// Names are the objects that the message names, in its order.
	Names []Named
	// Other is the object that the event is also about, nil for none.
	Other *Named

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
		if rec == nil || rec.Object == nil {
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

func (h *Host) event(rec *realtime.Record) *Event {
	var o struct {
		Metadata struct {
			CreationTimestamp string `json:"creationTimestamp"`
		} `json:"metadata"`
		Type, Reason, Message, FirstTimestamp, LastTimestamp, EventTime string
		ReportingController                                             string
		Count                                                           *int
		Source                                                          struct{ Component string }
		Related                                                         *struct{ APIVersion, Kind, Namespace, Name string }
	}
	_ = json.Unmarshal(rec.Object, &o) // what cannot be read is not shown
	e := &Event{UID: rec.UID, Namespace: rec.Namespace, Warning: o.Type == "Warning", Reason: o.Reason, Message: o.Message, Count: 1, version: rec.Version}
	if o.Count != nil {
		e.Count = *o.Count
	}
	e.Last = moment(o.LastTimestamp, o.EventTime, o.Metadata.CreationTimestamp)
	if e.First = moment(o.FirstTimestamp); e.First.IsZero() {
		e.First = e.Last
	}
	if e.Source = o.Source.Component; e.Source == "" {
		e.Source = o.ReportingController
	}
	e.Names = named(o.Message)
	for i := range e.Names {
		if e.Names[i].Ref.Context = h.to.Context; e.Names[i].Ref.GVR != gvrNodes {
			e.Names[i].Ref.Namespace = rec.Namespace
		}
	}
	if r := o.Related; r != nil && r.Name != "" {
		if kind, ok := h.site.Served(r.APIVersion, r.Kind); ok {
			e.Other = &Named{Text: r.Kind + "/" + r.Name, Ref: realtime.ObjectRef{Context: h.to.Context, GVR: kind.GVR, Name: r.Name}}
			if kind.Namespaced {
				e.Other.Ref.Namespace = r.Namespace
			}
		}
	}
	return e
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

// Chosen are the events of some types ("Warning", "Normal"), all without any.
func (h *Host) Chosen(types ...string) []Event {
	if len(types) == 0 {
		return h.Events
	}
	return slices.DeleteFunc(slices.Clone(h.Events), func(e Event) bool { return !slices.Contains(types, e.Type()) })
}
