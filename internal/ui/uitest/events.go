//go:build !release

package uitest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
)

// Event is one to write: a Normal one about a pod of ns-000 that was seen once,
// now, if it does not say otherwise.
type Event struct {
	Name, Namespace, Type, Reason, Message string
	// Object is "Pod/web-1", UID that of it.
	Object, UID string
	Count       int32
	First, Last time.Time
}

// Events are those of a cluster whose API server has no others: those of a
// synthetic cluster are all of one day long ago.
type Events struct {
	mu   sync.Mutex
	rv   int
	all  map[string]*corev1.Event
	log  []change
	wake chan struct{}
}

type change struct {
	rv    int
	typ   string
	event *corev1.Event
}

// WriteEvents has the cluster serve what is put into the Events.
func (c *Cluster) WriteEvents(first ...Event) *Events {
	e := &Events{all: map[string]*corev1.Event{}, wake: make(chan struct{})}
	e.Put(first...)
	c.Wrap(e.handler)
	return e
}

// Put writes events, in place of those of the same name.
func (e *Events) Put(events ...Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range events {
		ev.Last = cmp.Or(ev.Last, time.Now())
		ev.First = cmp.Or(ev.First, ev.Last)
		e.rv++
		kind, name, _ := strings.Cut(cmp.Or(ev.Object, "Pod/pod-0000000"), "/")
		out := &corev1.Event{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Event"},
			ObjectMeta: metav1.ObjectMeta{
				Name: ev.Name, Namespace: cmp.Or(ev.Namespace, "ns-000"), UID: types.UID("uid-of-" + ev.Name), ResourceVersion: strconv.Itoa(e.rv), CreationTimestamp: metav1.NewTime(ev.First),
			},
			Type: cmp.Or(ev.Type, "Normal"), Reason: cmp.Or(ev.Reason, "Pulled"), Message: ev.Message, Count: max(ev.Count, 1),
			FirstTimestamp: metav1.NewTime(ev.First), LastTimestamp: metav1.NewTime(ev.Last), Source: corev1.EventSource{Component: "kubelet", Host: "node-0000"},
		}
		out.InvolvedObject = corev1.ObjectReference{APIVersion: map[string]string{"Deployment": "apps/v1"}[kind], Kind: kind, Name: name, Namespace: out.Namespace, UID: types.UID(ev.UID)}
		if out.InvolvedObject.APIVersion == "" {
			out.InvolvedObject.APIVersion = "v1"
		}
		typ := "ADDED"
		if e.all[ev.Name] != nil {
			typ = "MODIFIED"
		}
		e.all[ev.Name] = out
		e.tell(typ, out)
	}
}

// Forget takes events away, as an API server does after a while.
func (e *Events) Forget(names ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, name := range names {
		e.rv++
		last := e.all[name].DeepCopy()
		last.ResourceVersion = strconv.Itoa(e.rv)
		delete(e.all, name)
		e.tell("DELETED", last)
	}
}

func (e *Events) tell(typ string, event *corev1.Event) {
	e.log = append(e.log, change{e.rv, typ, event})
	close(e.wake)
	e.wake = make(chan struct{})
}

func (e *Events) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
		namespace := ""
		if len(parts) > 2 && parts[0] == "namespaces" {
			namespace, parts = parts[1], parts[2:]
		}
		if r.Method != http.MethodGet || parts[0] != "events" || !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		selector, err := fields.ParseSelector(r.URL.Query().Get("fieldSelector"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		matches := func(ev *corev1.Event) bool {
			return (namespace == "" || ev.Namespace == namespace) &&
				selector.Matches(fields.Set{"metadata.name": ev.Name, "metadata.namespace": ev.Namespace, "involvedObject.uid": string(ev.InvolvedObject.UID)})
		}
		w.Header().Set("Content-Type", "application/json")
		send := json.NewEncoder(w)
		if r.URL.Query().Get("watch") != "" {
			since, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
			e.watch(w, r, since, matches)
			return
		}
		e.mu.Lock()
		list, rv := make([]*corev1.Event, 0, len(e.all)), e.rv
		for _, ev := range e.all {
			if matches(ev) && (len(parts) == 1 || ev.Name == parts[1]) {
				list = append(list, ev)
			}
		}
		e.mu.Unlock()
		if len(parts) > 1 {
			if len(list) == 0 {
				w.WriteHeader(http.StatusNotFound)
				_ = send.Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound, Message: fmt.Sprintf("events %q not found", parts[1])})
				return
			}
			_ = send.Encode(list[0])
			return
		}
		slices.SortFunc(list, func(a, b *corev1.Event) int { return strings.Compare(a.Name, b.Name) })
		_ = send.Encode(map[string]any{"kind": "EventList", "apiVersion": "v1", "metadata": map[string]any{"resourceVersion": strconv.Itoa(rv)}, "items": list})
	})
}

func (e *Events) watch(w http.ResponseWriter, r *http.Request, since int, matches func(*corev1.Event) bool) {
	w.WriteHeader(http.StatusOK)
	send, at := json.NewEncoder(w), 0
	for {
		e.mu.Lock()
		news, wake := e.log[at:], e.wake
		at = len(e.log)
		e.mu.Unlock()
		for _, c := range news {
			if c.rv > since && matches(c.event) {
				if send.Encode(map[string]any{"type": c.typ, "object": c.event}) != nil {
					return
				}
			}
		}
		w.(http.Flusher).Flush()
		select {
		case <-wake:
		case <-r.Context().Done():
			return
		}
	}
}
