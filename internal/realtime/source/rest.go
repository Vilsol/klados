package source

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
)

// RESTAPI is the API of one key on a real cluster. Its List decodes the
// response body one item at a time, so a list the server sends whole (a
// resourceVersion="0" list from the watch cache ignores the page limit)
// never sits in memory as a whole (section 5.5).
type RESTAPI struct {
	client        rest.Interface
	watcher       dynamic.ResourceInterface
	resource      string
	namespace     string
	fieldSelector string
	apiVersion    string
	kind          string
}

// ParseGVR splits a dot-separated GVR ("core.v1.pods",
// "networking.k8s.io.v1.ingresses") from the right.
func ParseGVR(gvr string) (schema.GroupVersionResource, error) {
	i := strings.LastIndexByte(gvr, '.')
	if i <= 0 || i == len(gvr)-1 {
		return schema.GroupVersionResource{}, fmt.Errorf("malformed GVR %q", gvr)
	}
	j := strings.LastIndexByte(gvr[:i], '.')
	if j <= 0 || j == i-1 {
		return schema.GroupVersionResource{}, fmt.Errorf("malformed GVR %q", gvr)
	}
	group := gvr[:j]
	if group == "core" {
		group = ""
	}
	return schema.GroupVersionResource{Group: group, Version: gvr[j+1 : i], Resource: gvr[i+1:]}, nil
}

// NewRESTAPI builds the API for key. kind is the resource's kind from
// discovery, stamped on list items when the list does not name it.
func NewRESTAPI(cfg *rest.Config, dyn dynamic.Interface, key realtime.SourceKey, kind string) (*RESTAPI, error) {
	gvr, err := ParseGVR(key.GVR)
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
	client, err := rest.RESTClientFor(c)
	if err != nil {
		return nil, err
	}
	var watcher dynamic.ResourceInterface = dyn.Resource(gvr)
	if key.Namespace != "" {
		watcher = dyn.Resource(gvr).Namespace(key.Namespace)
	}
	return &RESTAPI{
		client:        client,
		watcher:       watcher,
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
	req := a.client.Get().Resource(a.resource).VersionedParams(&opts, metav1.ParameterCodec)
	if a.namespace != "" {
		req = req.Namespace(a.namespace)
	}
	body, err := req.Stream(ctx)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	defer body.Close()
	return DecodeList(body, a.apiVersion, a.kind, each)
}

func (a *RESTAPI) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	return a.watcher.Watch(ctx, a.options(opts))
}

// DecodeList reads a list response and calls each for every item as soon as
// it is decoded. Items lacking apiVersion or kind (built-in lists omit them)
// get the list's, or apiVersion and kind.
func DecodeList(r io.Reader, apiVersion, kind string, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	var meta metav1.ListMeta
	dec := json.NewDecoder(bufio.NewReaderSize(r, 64<<10))
	dec.UseNumber()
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
			if err := decodeItems(dec, &apiVersion, &kind, each); err != nil {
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

func decodeItems(dec *json.Decoder, apiVersion, kind *string, each func(*unstructured.Unstructured)) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return fmt.Errorf("list items: unexpected %v", tok)
	}
	// Only the split into items is serial; decoding each item into a map
	// (most of the cost) runs on decodeWorkers goroutines, and each is
	// called from one goroutine at a time in completion order. Items of one
	// list are distinct objects, so their order does not matter.
	raws := make(chan []byte, decodeQueue)
	objs := make(chan *unstructured.Unstructured, decodeQueue)
	var failed atomic.Pointer[error]
	var workers sync.WaitGroup
	for range decodeWorkers {
		workers.Go(func() {
			for raw := range raws {
				var m map[string]any
				if err := utiljson.Unmarshal(raw, &m); err != nil {
					failed.CompareAndSwap(nil, &err)
					continue
				}
				objs <- &unstructured.Unstructured{Object: m}
			}
		})
	}
	consumed := make(chan struct{})
	go func() {
		defer close(consumed)
		for u := range objs {
			if _, ok := u.Object["apiVersion"]; !ok && *apiVersion != "" {
				u.Object["apiVersion"] = *apiVersion
			}
			if _, ok := u.Object["kind"]; !ok && *kind != "" {
				u.Object["kind"] = *kind
			}
			each(u)
		}
	}()
	var scanErr error
	for dec.More() && failed.Load() == nil {
		var raw json.RawMessage
		if scanErr = dec.Decode(&raw); scanErr != nil {
			break
		}
		raws <- raw
	}
	close(raws)
	workers.Wait()
	close(objs)
	<-consumed
	if scanErr != nil {
		return scanErr
	}
	if err := failed.Load(); err != nil {
		return *err
	}
	return expectDelim(dec, ']')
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
