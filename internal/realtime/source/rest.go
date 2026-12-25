package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/objectjson"
)

// RESTAPI is the API of one key on a real cluster. Its List decodes the
// response body one item at a time, so a list the server sends whole (a
// resourceVersion="0" list from the watch cache ignores the page limit)
// never sits in memory as a whole (section 5.5).
//
// For a step of a load plan (ForStep) it ANDs the step's selector into its
// requests and, for a metadata step, asks for PartialObjectMetadata.
type RESTAPI struct {
	client        rest.Interface
	resource      string
	namespace     string
	fieldSelector string
	apiVersion    string
	kind          string
	// Set for a metadata step.
	cut *metadataCut
	// The APIs of this one's steps, by stepKey.
	steps sync.Map
}

var _ StepAPI = (*RESTAPI)(nil)

type stepKey struct {
	selector string
	fidelity realtime.Fidelity
}

// ForStep returns the API of one step of the key's load plan: the key's
// selector ANDed with the step's and, for a metadata step, metadata
// requests whose items are rewritten as section 22.5 says.
func (a *RESTAPI) ForStep(step realtime.LoadStep) API {
	if isDefaultStep(step) {
		return a
	}
	k := stepKey{step.FieldSelector, step.Fidelity}
	if v, ok := a.steps.Load(k); ok {
		return v.(*RESTAPI)
	}
	s := &RESTAPI{client: a.client, resource: a.resource, namespace: a.namespace,
		fieldSelector: andSelector(a.fieldSelector, step.FieldSelector), apiVersion: a.apiVersion, kind: a.kind}
	if step.Fidelity == realtime.FidelityMetadata {
		s.cut = newMetadataCut(step, true)
	}
	v, _ := a.steps.LoadOrStore(k, s)
	return v.(*RESTAPI)
}

// NewRESTAPI builds the API for key. kind is the resource's kind from
// discovery, stamped on list items when the list does not name it.
func NewRESTAPI(cfg *rest.Config, key realtime.SourceKey, kind string) (*RESTAPI, error) {
	gvr, err := realtime.ParseGVR(key.GVR)
	if err != nil {
		return nil, err
	}
	c := rest.CopyConfig(cfg)
	c.GroupVersion = &schema.GroupVersion{Group: gvr.Group, Version: gvr.Version}
	c.APIPath = "/apis"
	if gvr.Group == "" {
		c.APIPath = "/api"
	}
	c.NegotiatedSerializer = scheme.Codecs.WithoutConversion()
	c.ContentType = "application/json"
	c.AcceptContentTypes = "application/json"
	if c.RateLimiter != nil {
		c.RateLimiter = timedLimiter{c.RateLimiter}
	}
	if !c.DisableCompression {
		c.Wrap(func(rt http.RoundTripper) http.RoundTripper { return gzipTransport{rt} })
	}
	client, err := rest.RESTClientFor(c)
	if err != nil {
		return nil, err
	}
	return &RESTAPI{
		client:        client,
		resource:      gvr.Resource,
		namespace:     key.Namespace,
		fieldSelector: key.FieldSelector,
		apiVersion:    c.GroupVersion.String(),
		kind:          kind,
	}, nil
}

func (a *RESTAPI) options(opts metav1.ListOptions) metav1.ListOptions {
	if a.fieldSelector != "" {
		if opts.FieldSelector == "" {
			opts.FieldSelector = a.fieldSelector
		} else {
			opts.FieldSelector += "," + a.fieldSelector
		}
	}
	return opts
}

func (a *RESTAPI) List(ctx context.Context, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	opts = a.options(opts)
	// The Reflector retries, and says why. client-go would first repeat what the
	// API server answers with a Retry-After ten times by itself: a busy one's
	// 429, and the 504 to a resourceVersion of before a restore of etcd, on
	// which the Reflector lists anew. A later page is worth repeating: for the
	// Reflector it is the list from its beginning.
	req := a.client.Get().Resource(a.resource).VersionedParams(&opts, metav1.ParameterCodec)
	if opts.Continue == "" {
		req = req.MaxRetries(0)
	}
	if a.namespace != "" {
		req = req.Namespace(a.namespace)
	}
	st := reqStatsOf(ctx)
	if c := a.cut; c != nil {
		req = req.SetHeader("Accept", metadataListAccept)
		next := each
		each = func(u *unstructured.Unstructured) {
			c.apply(ctx, u.Object, a.apiVersion, a.kind, st)
			next(u)
		}
	}
	body, err := stream(ctx, req, st)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	defer body.Close()
	return decodeList(body, a.apiVersion, a.kind, each, st)
}

// stream sends req; with st (debug logging) it measures the time to the
// response headers and counts the body.
func stream(ctx context.Context, req *rest.Request, st *reqStats) (io.ReadCloser, error) {
	if st == nil {
		return req.Stream(ctx)
	}
	t := time.Now()
	body, err := req.Stream(ctx)
	st.ttfb = time.Since(t) - st.rateLimit
	if err != nil {
		return nil, err
	}
	return countingBody{body, st}, nil
}

func (a *RESTAPI) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	opts = a.options(opts)
	opts.Watch = true
	req := a.client.Get().Resource(a.resource).VersionedParams(&opts, metav1.ParameterCodec)
	if a.namespace != "" {
		req = req.Namespace(a.namespace)
	}
	st := reqStatsOf(ctx)
	var fix func(map[string]any)
	if c := a.cut; c != nil {
		req = req.SetHeader("Accept", metadataWatchAccept)
		fix = func(obj map[string]any) { c.apply(ctx, obj, a.apiVersion, a.kind, nil) }
	}
	body, err := stream(ctx, req, st)
	if err != nil {
		return nil, err
	}
	return decodeWatch(ctx, body, st, fix), nil
}

// DecodeList reads a list response and calls each for every item as soon as
// it is decoded. Items lacking apiVersion or kind (built-in lists omit them)
// get the list's, or apiVersion and kind.
func DecodeList(r io.Reader, apiVersion, kind string, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	return decodeList(r, apiVersion, kind, each, nil)
}

// decodeList is DecodeList; st, when set, collects split and decode times.
func decodeList(r io.Reader, apiVersion, kind string, each func(*unstructured.Unstructured), st *reqStats) (metav1.ListMeta, error) {
	var meta metav1.ListMeta
	dec := json.NewDecoder(r)
	if err := expectDelim(dec, '{'); err != nil {
		return meta, err
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return meta, err
		}
		switch tok {
		case "kind":
			var listKind string
			if err := dec.Decode(&listKind); err != nil {
				return meta, err
			}
			if k, ok := strings.CutSuffix(listKind, "List"); ok && k != "" {
				kind = k
			}
		case "apiVersion":
			if err := dec.Decode(&apiVersion); err != nil {
				return meta, err
			}
		case "metadata":
			if err := dec.Decode(&meta); err != nil {
				return meta, err
			}
		case "items":
			if dec, err = decodeItems(dec, r, &apiVersion, &kind, each, st); err != nil {
				return meta, err
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return meta, err
			}
		}
	}
	return meta, expectDelim(dec, '}')
}

// decodeItems decodes the items of the list that dec, over r, has come to,
// and returns a decoder of what follows them.
func decodeItems(dec *json.Decoder, r io.Reader, apiVersion, kind *string, each func(*unstructured.Unstructured), st *reqStats) (*json.Decoder, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return dec, nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, fmt.Errorf("list items: unexpected %v", tok)
	}
	// Only the split into items is serial; decoding each item into a map
	// (most of the cost) runs on decodeWorkers goroutines, and each is
	// called from one goroutine, in the order the items arrived: the split
	// queues one result slot per item in arrival order and the consumer
	// waits on the slots in that order, as decodeWatch does for frames.
	type item struct {
		raw  []byte
		done chan *unstructured.Unstructured
	}
	const where = "reading a list of a cluster"
	raws := make(chan item, decodeQueue)
	used := make(chan []byte, decodeQueue)
	ordered := make(chan chan *unstructured.Unstructured, decodeQueue)
	var failed atomic.Pointer[error]
	fail := func(err error) { failed.CompareAndSwap(nil, &err) }
	var workers sync.WaitGroup
	for range decodeWorkers {
		workers.Go(func() {
			var t time.Time
			var objects objectjson.Decoder
			decode := func(raw []byte) (m map[string]any, err error) {
				defer caught.Panic(context.Background(), where, fail)
				return objects.Object(raw)
			}
			for it := range raws {
				if st != nil {
					t = time.Now()
				}
				m, err := decode(it.raw)
				if cap(it.raw) <= 64<<10 {
					select {
					case used <- it.raw:
					default:
					}
				}
				if st != nil {
					st.decodeNs.Add(int64(time.Since(t)))
				}
				if err != nil {
					failed.CompareAndSwap(nil, &err)
					it.done <- nil
					continue
				}
				if m == nil {
					it.done <- nil // failed has why
					continue
				}
				it.done <- &unstructured.Unstructured{Object: m}
			}
		})
	}
	consumed := make(chan struct{})
	go func() {
		defer close(consumed)
		each := func(u *unstructured.Unstructured) {
			defer caught.Panic(context.Background(), where, fail)
			each(u)
		}
		for done := range ordered {
			u := <-done
			if u == nil || failed.Load() != nil {
				continue
			}
			if _, ok := u.Object["apiVersion"]; !ok && *apiVersion != "" {
				u.Object["apiVersion"] = *apiVersion
			}
			if _, ok := u.Object["kind"]; !ok && *kind != "" {
				u.Object["kind"] = *kind
			}
			each(u)
		}
	}()
	items := objectjson.NewItems(io.MultiReader(dec.Buffered(), r))
	var scanErr error
	for failed.Load() == nil {
		var raw []byte
		select {
		case raw = <-used:
		default:
		}
		if st != nil {
			// The split includes blocking reads, which countingBody times;
			// split_ms is reported without them.
			t, read := time.Now(), st.readNs.Load()
			raw, scanErr = items.Next(raw)
			st.splitNs.Add(int64(time.Since(t)) - (st.readNs.Load() - read))
		} else {
			raw, scanErr = items.Next(raw)
		}
		if raw == nil {
			break
		}
		done := make(chan *unstructured.Unstructured, 1)
		ordered <- done
		raws <- item{raw: raw, done: done}
	}
	close(raws)
	close(ordered)
	workers.Wait()
	<-consumed
	if scanErr != nil {
		return nil, scanErr
	}
	if err := failed.Load(); err != nil {
		return nil, *err
	}
	// The list's other fields, as an object that begins with one of no name.
	dec = json.NewDecoder(io.MultiReader(strings.NewReader(`{"":0`), items.Rest()))
	return dec, expectDelim(dec, '{')
}

var decodeWorkers = max(1, min(runtime.GOMAXPROCS(0)/2, 4))

const decodeQueue = 64

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return fmt.Errorf("list: expected %q, got %v", want, tok)
	}
	return nil
}
