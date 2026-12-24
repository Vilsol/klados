package podlogs

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/term"
)

const (
	podsGVR = "core.v1.pods"
	// mostPods is how many pods a set has, and mostGone how many of those that are
	// not there any more it still names.
	mostPods, mostGone = 1000, 50
)

// set finds the pods of a View by their labels.
type set struct {
	context, namespace string
	// what they belong to, for the user: "deployment web", or the selector.
	what     string
	selector labels.Selector
	stop     context.CancelFunc

	status realtime.Status
	listed bool // the pods are known
	total  int
	gone   bool // the workload is
	marks  int  // how many were given
	// begin is what the names of all pods begin with, up to a "-".
	begin string

	// off are the names of the pods and containers that the user switched off.
	off, offContainers map[string]bool
}

// OpenWorkload reads the logs of the pods that a workload selects, as they come
// and go, until ctx ends. what is the workload for the user: "deployment web".
func OpenWorkload(ctx context.Context, b backend.Backend, ref realtime.ObjectRef, what string, opt Options) *View {
	v := openSet(ctx, b, ref.Context, ref.Namespace, what, opt)
	b.WatchObject(ctx, ref, func(o backend.Object) {
		if o.Record == nil {
			v.set.gone = o.Status.State == realtime.StateLive
			opt.Changed()
			return
		}
		var workload struct {
			Spec struct {
				Selector *metav1.LabelSelector `json:"selector"`
			} `json:"spec"`
		}
		if json.Unmarshal(o.Record.Object.JSON(), &workload) != nil {
			return // stored without its JSON
		}
		v.set.gone = false
		if selector, err := metav1.LabelSelectorAsSelector(workload.Spec.Selector); err == nil {
			v.find(selector)
		}
	})
	return v
}

// OpenSelected reads the logs of the pods of a namespace that a selector finds.
func OpenSelected(ctx context.Context, b backend.Backend, id, namespace string, selector labels.Selector, opt Options) *View {
	v := openSet(ctx, b, id, namespace, "", opt)
	v.find(selector)
	return v
}

func openSet(ctx context.Context, b backend.Backend, id, namespace, what string, opt Options) *View {
	v := open(ctx, b, opt)
	v.set = &set{context: id, namespace: namespace, what: what, stop: func() {}, off: map[string]bool{}, offContainers: map[string]bool{}}
	v.watchContext(id)
	return v
}

// find lists the pods that a selector finds, instead of those it had found before.
func (v *View) find(selector labels.Selector) {
	set := v.set
	if set.selector != nil && set.selector.String() == selector.String() {
		return
	}
	set.stop()
	var ctx context.Context
	ctx, set.stop = context.WithCancel(v.ctx)
	set.selector, set.listed = selector, false
	// What the terms of a filter cannot say is looked at here.
	q := backend.Query{Namespaces: []string{set.namespace}}
	requirements, _ := selector.Requirements()
	for _, r := range requirements {
		if values := r.Values().List(); len(values) == 1 && (r.Operator() == selection.Equals || r.Operator() == selection.In) {
			q.Filter.Terms = append(q.Filter.Terms, realtime.FilterTerm{Field: realtime.FilterLabel, Value: r.Key() + "=" + values[0]})
		}
	}
	var l backend.List
	l = v.b.OpenList(ctx, cluster.ContextID(set.context), podsGVR, q, func() { v.found(l) })
	v.opt.Changed()
}

// found takes in the pods that there are now.
func (v *View) found(l backend.List) {
	defer v.opt.Changed()
	set := v.set
	set.status = l.Status()
	rows := l.Window(realtime.WindowRequest{Limit: mostPods})
	known := set.status.State == realtime.StateLive || set.status.State == realtime.StatePolling
	if !known && (!set.listed || len(rows.Records) == 0) {
		return // of a pod that is found after the first ones, lines would be missing among theirs
	}
	set.total = rows.Total
	recs := slices.DeleteFunc(slices.Clone(rows.Records), func(r *realtime.Record) bool { return !set.selector.Matches(labels.Set(r.Labels)) })
	slices.SortFunc(recs, func(a, b *realtime.Record) int { return strings.Compare(a.Name, b.Name) })
	there := map[string]bool{}
	for _, rec := range recs {
		there[rec.Name] = true
		i := slices.IndexFunc(v.pods, func(m *member) bool { return m.ref.Name == rec.Name })
		if i < 0 {
			v.pods = append(v.pods, &member{ref: logs.Pod{Context: set.context, Namespace: rec.Namespace, Name: rec.Name}, mark: letters(set.marks), ink: podInks[set.marks%len(podInks)]})
			i, set.marks = len(v.pods)-1, set.marks+1
		}
		m := v.pods[i]
		if m.rec == rec {
			continue
		}
		m.rec = rec
		was := m.pod.UID
		if m.pod.Read(backend.Object{Record: rec}); m.pod.UID != was && was != "" && !v.previous {
			v.replaced(m)
		}
	}
	gone := 0
	for i := len(v.pods) - 1; known && i >= 0; i-- {
		m := v.pods[i]
		if there[m.ref.Name] {
			continue
		}
		m.pod.Gone, m.rec = true, nil
		if gone++; gone > mostGone {
			v.pods = slices.Delete(v.pods, i, i+1)
			v.sources = slices.DeleteFunc(v.sources, func(s *source) bool { return s.m == m })
		}
	}
	for i, m := range v.pods {
		if i == 0 {
			set.begin = m.ref.Name
		}
		for i == 0 && !strings.HasSuffix(set.begin, "-") && set.begin != "" || !strings.HasPrefix(m.ref.Name, set.begin) {
			set.begin = set.begin[:strings.LastIndexByte(strings.TrimSuffix(set.begin, "-"), '-')+1]
		}
	}
	if set.listed = true; v.run == nil {
		v.restart()
	} else {
		v.tend()
	}
}

// letters names the n-th pod: A to Z, AA and so on.
func letters(n int) string {
	if n < 26 {
		return string(rune('A' + n))
	}
	return letters(n/26-1) + string(rune('A'+n%26))
}

// podInks tell the names of pods apart beside their letters; none is that of an
// error.
var podInks = []term.Color{term.Indexed(14), term.Indexed(13), term.Indexed(11), term.Indexed(12), term.Indexed(10), term.Indexed(6), term.Indexed(5), term.Indexed(3)}

// label has every line say where it is from.
func (v *View) label() {
	containers := len(v.Containers())
	if v.set == nil {
		for _, s := range v.sources {
			o := logview.Origin{}
			if v.all && containers > 1 {
				o.Label = "[" + s.name + "] "
			}
			v.Log.SetOrigin(s.origin, o)
		}
		return
	}
	var pod, container int
	for _, s := range v.sources {
		pod, container = max(pod, len(s.m.mark)+1+len(v.short(s.m))), max(container, len(s.name))
	}
	for _, s := range v.sources {
		label := s.m.mark + " " + v.short(s.m)
		label += strings.Repeat(" ", pod-len(label)+1)
		if containers > 1 {
			label += s.name + strings.Repeat(" ", container-len(s.name)+1)
		}
		v.Log.SetOrigin(s.origin, logview.Origin{Label: label + "| ", Color: s.m.ink})
	}
}

// short is the name of a pod without what the names of all begin with.
func (v *View) short(m *member) string { return m.ref.Name[len(v.set.begin):] }

// Pod is one of a set.
type Pod struct {
	// Mark is the letters that its lines have, and Short its name there.
	Mark, Name, Short string
	Ink               term.Color
	Off, Gone         bool
}

// Set says whether the logs are those of a set of pods.
func (v *View) Set() bool { return v.set != nil }

// Pods are those of the set, in the order they came.
func (v *View) Pods() []Pod {
	out := make([]Pod, len(v.pods))
	for i, m := range v.pods {
		out[i] = Pod{Mark: m.mark, Name: m.ref.Name, Short: v.short(m), Ink: m.ink, Off: v.set.off[m.ref.Name], Gone: m.pod.Gone}
	}
	return out
}

// OffContainer says whether the containers of that name are switched off.
func (v *View) OffContainer(name string) bool { return v.set.offContainers[name] }

// Switch shows and reads the log of a pod, or no more. That of one that is
// switched on again goes on behind its last line.
func (v *View) Switch(pod string, on bool) { v.switched(v.set.off, on, pod) }

func (v *View) SwitchContainer(name string, on bool) { v.switched(v.set.offContainers, on, name) }

// SwitchAll switches all pods and containers on, or all pods off.
func (v *View) SwitchAll(on bool) {
	if on {
		clear(v.set.offContainers)
	}
	names := make([]string, len(v.pods))
	for i, m := range v.pods {
		names[i] = m.ref.Name
	}
	v.switched(v.set.off, on, names...)
}

func (v *View) switched(off map[string]bool, on bool, names ...string) {
	for _, name := range names {
		if on {
			delete(off, name)
		} else {
			off[name] = true
		}
	}
	hidden := map[int]bool{}
	for _, s := range v.sources {
		if v.off(s) {
			hidden[s.origin] = true
			v.end(s)
		}
	}
	v.Log.Hide(hidden)
	v.tend()
}

// Says is what the set is, in a few words: "3 pods, 2 of them on".
func (v *View) Says() string {
	there, on := 0, 0
	for _, m := range v.pods {
		if m.pod.Gone {
			continue
		}
		if there++; !v.set.off[m.ref.Name] {
			on++
		}
	}
	says := counted(there, "pod")
	if on < there {
		says += ", " + strconv.Itoa(on) + " on"
	}
	if gone := len(v.pods) - there; gone > 0 {
		says += ", " + strconv.Itoa(gone) + " gone"
	}
	return says
}

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

// noticeOfSet is the worst there is to say, and of how many containers.
func (v *View) noticeOfSet() Notice {
	set, empty := v.set, v.Log.S.Len() == 0
	switch {
	case v.cut:
		return Notice{Tone: Bad, Text: "The cluster does not answer. The logs go on when it is back"}
	case !set.listed && set.status.State == realtime.StateForbidden:
		return Notice{Tone: Bad, Text: "You may not list the pods of " + set.namespace + ": " + set.status.Message}
	case !set.listed && set.gone:
		return Notice{Tone: Bad, Text: "The " + set.what + " is not there any more"}
	case !set.listed:
		return Notice{Text: "Looking for the pods…"}
	case len(v.pods) == 0:
		return Notice{Text: "There is no pod with " + set.selector.String() + " in " + set.namespace}
	}
	var out Notice
	more := 0
	worse := func(n Notice) {
		if out.Text != "" {
			more++
		}
		if out.Text == "" || n.Tone > out.Tone {
			out = n
		}
	}
	wait, wanted, reading, full := 0, 0, false, v.reading() >= mostStreams
	for _, s := range v.sources {
		c, ok := s.m.pod.Container(s.name)
		if v.off(s) {
			continue
		}
		wanted++
		if reading = reading || s.opening; s.m.pod.Gone || !ok {
			continue
		}
		whose := s.name + " in " + s.m.mark + " " + v.short(s.m)
		says, bad := c.Says()
		switch {
		case s.state == broken && apierrors.IsForbidden(s.err):
			worse(Notice{Tone: Bad, Text: "You may not read the logs of " + s.m.ref.Name + ": " + s.err.Error(), Retry: true})
		case s.state == broken && hopeless(s.err):
			worse(Notice{Tone: Bad, Text: "The log of " + whose + " cannot be read: " + s.err.Error(), Retry: true})
		case s.state == broken && s.err != nil && !apierrors.IsBadRequest(s.err):
			worse(Notice{Tone: Warn, Text: "The log of " + whose + " broke off, and is read again soon: " + s.err.Error(), Retry: true})
		case (s.state == idle || s.state == broken) && c.Started() && full:
			wait++
		case bad && !v.previous:
			worse(Notice{Tone: Warn, Text: s.m.mark + " " + v.short(s.m) + ": " + says})
		}
	}
	if wait > 0 {
		worse(Notice{Tone: Warn, Text: "Klados reads " + strconv.Itoa(mostStreams) + " containers at once, and " + strconv.Itoa(wait) + " more wait: switch off what you do not need"})
	}
	if set.total > mostPods {
		worse(Notice{Tone: Warn, Text: "Only " + strconv.Itoa(mostPods) + " of " + strconv.Itoa(set.total) + " pods are here"})
	}
	if more > 0 {
		out.Text += " (and " + strconv.Itoa(more) + " more like it)"
	}
	switch {
	case wanted == 0 && len(set.off)+len(set.offContainers) > 0:
		return Notice{Tone: Warn, Text: "All of them are switched off"}
	case out.Text != "" || !empty:
	case reading:
		out.Text = "Reading the logs…"
	case v.previous:
		out.Text = "None of the containers was restarted: there are no logs of before"
	default:
		out.Text = "None of the containers has written anything yet"
	}
	return out
}
