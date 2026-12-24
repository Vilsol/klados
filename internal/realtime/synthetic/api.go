package synthetic

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

// Connector serves the Cluster to reflector Sources in process, under any
// context name. Lists go through source.DecodeList, the decoder the real
// API uses, so decoding costs what it costs against a cluster.
func (c *Cluster) Connector() source.Connector { return connector{c} }

type connector struct{ c *Cluster }

func (n connector) API(key realtime.SourceKey) (source.API, error) {
	q, err := n.c.newQuery(key.GVR, key.Namespace, key.FieldSelector)
	if err != nil {
		if _, ok := kindOf(key.GVR); !ok {
			gvr, _ := realtime.ParseGVR(key.GVR)
			return nil, apierrors.NewNotFound(gvr.GroupResource(), "")
		}
		return nil, apierrors.NewBadRequest(err.Error())
	}
	return api{c: n.c, q: q}, nil
}

// Changed never fires: the Cluster has no connection to lose; SetDown fails
// calls instead, which the Sources retry with backoff.
func (connector) Changed(string) <-chan struct{} { return nil }

type api struct {
	c *Cluster
	q query
}

// apiError maps the Cluster's failures to what an API server returns.
func apiError(q query, err error) error {
	var forbidden errForbidden
	switch {
	case errors.As(err, &forbidden):
		k := kinds[forbidden.kind]
		return apierrors.NewForbidden(schema.GroupResource{Group: k.group, Resource: k.resource}, "", errors.New("synthetic RBAC"))
	case errors.Is(err, errExpired):
		return apierrors.NewResourceExpired(err.Error())
	default:
		return err
	}
}

// continueToken is "<resourceVersion of the first page>:<next index>".
func parseContinue(token string) (rv uint64, start int, err error) {
	a, b, ok := strings.Cut(token, ":")
	if !ok {
		return 0, 0, apierrors.NewBadRequest("invalid continue token")
	}
	rv, err1 := strconv.ParseUint(a, 10, 64)
	start, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil {
		return 0, 0, apierrors.NewBadRequest("invalid continue token")
	}
	return rv, start, nil
}

// listing is one page of a list, read at one resourceVersion; its objects
// are rendered only as it is written.
type listing struct {
	c    *Cluster
	q    query
	objs []object
	rv   uint64
	next int
	rest int
	// Written as a PartialObjectMetadataList; counted to ct.
	meta bool
	ct   *counter
}

// list reads one page. Like an API server's watch cache, it ignores the
// limit of a first-page list at resourceVersion "0" and returns every
// object.
func (c *Cluster) list(q query, opts metav1.ListOptions) (*listing, error) {
	start, listRV := 0, uint64(0)
	if opts.Continue != "" {
		var err error
		if listRV, start, err = parseContinue(opts.Continue); err != nil {
			return nil, err
		}
	} else if opts.ResourceVersion == "0" {
		opts.Limit = 0
	}
	objs, rv, next, rest, err := c.page(q, start, int(opts.Limit))
	if err != nil {
		return nil, apiError(q, err)
	}
	if listRV == 0 {
		listRV = rv
	}
	return &listing{c: c, q: q, objs: objs, rv: listRV, next: next, rest: rest}, nil
}

// writeTo writes the page as an API server's list body, rendering one
// object at a time, so a list of every object never sits in memory.
func (l *listing) writeTo(w io.Writer) error {
	k := kinds[l.q.kind]
	bw := bufio.NewWriterSize(w, 64<<10)
	b := make([]byte, 0, 16<<10)
	if l.meta {
		b = append(b, `{"kind":"PartialObjectMetadataList","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":"`...)
	} else {
		b = append(b, `{"kind":"`+k.kind+`List","apiVersion":"`+k.apiVersion()+`","metadata":{"resourceVersion":"`...)
	}
	b = strconv.AppendUint(b, l.rv, 10)
	b = append(b, '"')
	if l.next >= 0 {
		b = append(b, `,"continue":"`...)
		b = strconv.AppendUint(b, l.rv, 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(l.next), 10)
		b = append(b, '"')
		if len(l.q.sel) == 0 && (l.q.labels == nil || l.q.labels.Empty()) {
			b = append(b, `,"remainingItemCount":`...)
			b = strconv.AppendInt(b, int64(l.rest), 10)
		}
	}
	b = append(b, `},"items":[`...)
	if _, err := bw.Write(b); err != nil {
		return err
	}
	n := 0
	for _, o := range l.objs {
		b = b[:0]
		if n > 0 {
			b = append(b, ',')
		}
		at := len(b)
		var rendered counter
		b = l.c.render(b, o, l.meta, &rendered)
		if !l.q.labelsMatch(b[at:]) {
			continue
		}
		l.ct.sent(&rendered)
		n++
		if _, err := bw.Write(b); err != nil {
			return err
		}
	}
	if _, err := bw.WriteString("]}"); err != nil {
		return err
	}
	return bw.Flush()
}

// labelsMatch reports whether a rendered object carries the query's labels.
func (q query) labelsMatch(rendered []byte) bool {
	if q.labels == nil || q.labels.Empty() {
		return true
	}
	var o struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	if utiljson.Unmarshal(rendered, &o) != nil {
		return false
	}
	return q.labels.Matches(labels.Set(o.Metadata.Labels))
}

// withSelector is q with the terms of an options' field selector ANDed in
// (the selector of a load plan's step).
func (q query) withSelector(fieldSelector string) (query, error) {
	extra, err := parseSelector(q.kind, fieldSelector)
	if err != nil {
		return query{}, apierrors.NewBadRequest(err.Error())
	}
	q.sel = append(slices.Clip(q.sel), extra...)
	return q, nil
}

func (a api) List(_ context.Context, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	q, err := a.q.withSelector(opts.FieldSelector)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	l, err := a.c.list(q, opts)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	l.ct = a.c.counter(q.kind, "list", false)
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(l.writeTo(countingWriter{pw, &l.ct.bytes})) }()
	k := kinds[a.q.kind]
	return source.DecodeList(pr, k.apiVersion(), k.kind, each)
}

func (a api) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	if opts.SendInitialEvents != nil && *opts.SendInitialEvents {
		return nil, apierrors.NewBadRequest("sendInitialEvents is not supported")
	}
	q, err := a.q.withSelector(opts.FieldSelector)
	if err != nil {
		return nil, err
	}
	s, err := a.c.watch(q, opts.ResourceVersion)
	if err != nil {
		return nil, apiError(q, err)
	}
	var cancel context.CancelFunc
	if opts.TimeoutSeconds != nil {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(*opts.TimeoutSeconds)*time.Second)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	w := &watcher{ch: make(chan watch.Event, 64), cancel: cancel}
	go w.run(ctx, a.c, s, opts.AllowWatchBookmarks, a.c.counter(q.kind, "watch", false))
	return w, nil
}

type watcher struct {
	ch     chan watch.Event
	cancel context.CancelFunc
}

func (w *watcher) Stop()                          { w.cancel() }
func (w *watcher) ResultChan() <-chan watch.Event { return w.ch }

func (w *watcher) run(ctx context.Context, c *Cluster, s *stream, bookmarks bool, ct *counter) {
	defer close(w.ch)
	defer w.cancel()
	send := func(ev watch.Event) bool {
		select {
		case w.ch <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	k := kinds[s.q.kind]
	var buf []byte
	for {
		next := ctx
		var stop context.CancelFunc = func() {}
		if bookmarks {
			next, stop = context.WithTimeout(ctx, time.Second)
		}
		typ, o, err := s.next(next)
		stop()
		switch {
		case err == nil:
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
			b := &unstructured.Unstructured{Object: map[string]any{"apiVersion": k.apiVersion(), "kind": k.kind}}
			b.SetResourceVersion(strconv.FormatUint(s.progress(), 10))
			if !send(watch.Event{Type: watch.Bookmark, Object: b}) {
				return
			}
			continue
		case errors.Is(err, errExpired):
			send(watch.Event{Type: watch.Error, Object: &apierrors.NewResourceExpired(err.Error()).ErrStatus})
			return
		default:
			return
		}
		buf = c.render(buf[:0], o, false, ct)
		ct.bytes.Add(int64(len(buf)))
		m := map[string]any{}
		if err := utiljson.Unmarshal(buf, &m); err != nil {
			return
		}
		if !send(watch.Event{Type: typ, Object: &unstructured.Unstructured{Object: m}}) {
			return
		}
	}
}

// progress is the resourceVersion the stream has seen everything up to.
func (s *stream) progress() uint64 {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return min(s.cursor, s.c.rv+1) - 1
}
