package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CRDServer serves a few custom resources next to the synthetic cluster,
// which only knows built-in kinds and never serves a PUT body through its
// watches. It keeps objects in memory and implements what klados' realtime
// Source, cluster Manager and the plugin host's k8s.get/k8s.update use:
// discovery, list, watch (with WatchList's initial events), get and put,
// with resourceVersions and conflicts. Every other path goes to next.
type CRDServer struct {
	next  http.Handler
	kinds []CRDKind

	mu      sync.Mutex
	rv      uint64
	objects map[string]map[string]any // by kind resource, then ns/name
	history []crdEvent
	changed chan struct{} // closed and replaced on every change
}

// CRDKind is one served custom resource.
type CRDKind struct {
	Group, Version, Resource, Kind string
}

func (k CRDKind) GVR() string { return k.Group + "." + k.Version + "." + k.Resource }

type crdEvent struct {
	typ      string
	resource string
	rv       uint64
	obj      []byte
	ns, name string
}

func NewCRDServer(next http.Handler, kinds ...CRDKind) *CRDServer {
	return &CRDServer{next: next, kinds: kinds, objects: map[string]map[string]any{}, changed: make(chan struct{})}
}

// Put stores obj (created or replaced) as the API server would, bumping its
// resourceVersion, and tells watches. It is also how tests change an
// object "at the source".
func (s *CRDServer) Put(resource string, obj map[string]any) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(resource, obj, false)
}

// Get returns a copy of the stored object.
func (s *CRDServer) Get(resource, ns, name string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[resource][ns+"/"+name]
	if !ok {
		return nil, false
	}
	return clone(o.(map[string]any)), true
}

// Mutate applies fn to a copy of the stored object and stores the result.
func (s *CRDServer) Mutate(resource, ns, name string, fn func(map[string]any)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[resource][ns+"/"+name]
	if !ok {
		return fmt.Errorf("%s %s/%s not found", resource, ns, name)
	}
	c := clone(o.(map[string]any))
	fn(c)
	_, err := s.putLocked(resource, c, false)
	return err
}

var errConflict = errors.New("the object has been modified; please apply your changes to the latest version and try again")

func (s *CRDServer) putLocked(resource string, obj map[string]any, checkRV bool) (map[string]any, error) {
	meta, _ := obj["metadata"].(map[string]any)
	if meta == nil {
		return nil, errors.New("no metadata")
	}
	ns, _ := meta["namespace"].(string)
	name, _ := meta["name"].(string)
	key := ns + "/" + name
	byKey := s.objects[resource]
	if byKey == nil {
		byKey = map[string]any{}
		s.objects[resource] = byKey
	}
	typ := "ADDED"
	if old, ok := byKey[key].(map[string]any); ok {
		typ = "MODIFIED"
		if checkRV && meta["resourceVersion"] != old["metadata"].(map[string]any)["resourceVersion"] {
			return nil, errConflict
		}
		meta["uid"] = old["metadata"].(map[string]any)["uid"]
		meta["creationTimestamp"] = old["metadata"].(map[string]any)["creationTimestamp"]
	} else if meta["uid"] == nil {
		meta["uid"] = fmt.Sprintf("c7d00000-0000-4000-8000-%012d", s.rv+1)
	}
	s.rv++
	meta["resourceVersion"] = strconv.FormatUint(s.rv, 10)
	stored := clone(obj)
	byKey[key] = stored
	b, _ := json.Marshal(stored)
	s.history = append(s.history, crdEvent{typ: typ, resource: resource, rv: s.rv, obj: b, ns: ns, name: name})
	close(s.changed)
	s.changed = make(chan struct{})
	return clone(stored), nil
}

func clone(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *CRDServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/apis" {
		s.serveGroups(w)
		return
	}
	for _, k := range s.kinds {
		prefix := "/apis/" + k.Group + "/" + k.Version
		if r.URL.Path == prefix && r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": k.Group + "/" + k.Version,
				"resources": []any{
					map[string]any{"name": k.Resource, "singularName": strings.ToLower(k.Kind), "kind": k.Kind, "namespaced": true, "verbs": []string{"get", "list", "watch", "update", "patch"}},
					map[string]any{"name": k.Resource + "/status", "singularName": "", "kind": k.Kind, "namespaced": true, "verbs": []string{"patch"}},
				}})
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, prefix+"/"); ok {
			s.serveResource(w, r, k, rest)
			return
		}
	}
	s.next.ServeHTTP(w, r)
}

func (s *CRDServer) serveGroups(w http.ResponseWriter) {
	group := func(name, version string) map[string]any {
		gv := map[string]string{"groupVersion": name + "/" + version, "version": version}
		return map[string]any{"name": name, "versions": []any{gv}, "preferredVersion": gv}
	}
	groups := []any{group("apps", "v1"), group("authorization.k8s.io", "v1")}
	for _, k := range s.kinds {
		groups = append(groups, group(k.Group, k.Version))
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": groups})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func status(w http.ResponseWriter, code int, reason, msg string) {
	writeJSON(w, code, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": msg, "code": code})
}

// patchStatus is a merge patch that names whole fields of the status.
func (s *CRDServer) patchStatus(w http.ResponseWriter, r *http.Request, k CRDKind, ns, name string) {
	var body struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
		Status map[string]any `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		status(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	s.mu.Lock()
	old, exists := s.objects[k.Resource][ns+"/"+name]
	var out map[string]any
	var err error
	if exists {
		obj := clone(old.(map[string]any))
		if v := body.Metadata.ResourceVersion; v != "" {
			obj["metadata"].(map[string]any)["resourceVersion"] = v
		}
		st, _ := obj["status"].(map[string]any)
		if st == nil {
			st = map[string]any{}
			obj["status"] = st
		}
		maps.Copy(st, body.Status)
		out, err = s.putLocked(k.Resource, obj, true)
	}
	s.mu.Unlock()
	switch {
	case !exists:
		status(w, http.StatusNotFound, "NotFound", fmt.Sprintf("%s %q not found", k.Resource, name))
	case err != nil:
		status(w, http.StatusConflict, "Conflict", err.Error())
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// serveResource handles [namespaces/<ns>/]<resource>[/<name>[/status]].
func (s *CRDServer) serveResource(w http.ResponseWriter, r *http.Request, k CRDKind, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	ns := ""
	if len(parts) >= 3 && parts[0] == "namespaces" {
		ns, parts = parts[1], parts[2:]
	}
	if len(parts) == 0 || parts[0] != k.Resource || len(parts) > 3 || len(parts) == 3 && (parts[2] != "status" || r.Method != http.MethodPatch) {
		status(w, http.StatusNotFound, "NotFound", "not found")
		return
	}
	name := ""
	if len(parts) >= 2 {
		name = parts[1]
	}
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && name != "":
		o, ok := s.Get(k.Resource, ns, name)
		if !ok {
			status(w, http.StatusNotFound, "NotFound", fmt.Sprintf("%s %q not found", k.Resource, name))
			return
		}
		writeJSON(w, http.StatusOK, o)
	case r.Method == http.MethodPut && name != "":
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			status(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		s.mu.Lock()
		_, exists := s.objects[k.Resource][ns+"/"+name]
		var out map[string]any
		var err error
		if exists {
			out, err = s.putLocked(k.Resource, body, true)
		}
		s.mu.Unlock()
		switch {
		case !exists:
			status(w, http.StatusNotFound, "NotFound", fmt.Sprintf("%s %q not found", k.Resource, name))
		case errors.Is(err, errConflict):
			status(w, http.StatusConflict, "Conflict", err.Error())
		case err != nil:
			status(w, http.StatusBadRequest, "BadRequest", err.Error())
		default:
			writeJSON(w, http.StatusOK, out)
		}
	case r.Method == http.MethodPatch && len(parts) == 3:
		s.patchStatus(w, r, k, ns, name)
	case r.Method == http.MethodGet && (q.Get("watch") == "true" || q.Get("watch") == "1"):
		s.serveWatch(w, r, k, ns)
	case r.Method == http.MethodGet:
		s.mu.Lock()
		items := s.listLocked(k.Resource, ns, nameSelector(q.Get("fieldSelector")))
		rv := s.rv
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"kind": k.Kind + "List", "apiVersion": k.Group + "/" + k.Version,
			"metadata": map[string]any{"resourceVersion": strconv.FormatUint(rv, 10)}, "items": items})
	default:
		status(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}

// nameSelector is the name a fieldSelector "metadata.name=<name>" fixes
// (klados' single-object Stores); other selectors are not served.
func nameSelector(fs string) string {
	for _, term := range strings.Split(fs, ",") {
		if v, ok := strings.CutPrefix(term, "metadata.name="); ok {
			return v
		}
	}
	return ""
}

func (s *CRDServer) listLocked(resource, ns, name string) []any {
	items := []any{}
	for _, o := range s.objects[resource] {
		m := o.(map[string]any)
		if ns != "" && m["metadata"].(map[string]any)["namespace"] != ns {
			continue
		}
		if name != "" && m["metadata"].(map[string]any)["name"] != name {
			continue
		}
		items = append(items, clone(m))
	}
	return items
}

func (s *CRDServer) serveWatch(w http.ResponseWriter, r *http.Request, k CRDKind, ns string) {
	q := r.URL.Query()
	ctx := r.Context()
	if t, err := strconv.Atoi(q.Get("timeoutSeconds")); err == nil && t > 0 {
		var cancel func()
		ctx, cancel = context.WithTimeout(ctx, time.Duration(t)*time.Second)
		defer cancel()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(typ string, raw json.RawMessage) bool {
		if err := enc.Encode(map[string]any{"type": typ, "object": raw}); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	only := nameSelector(q.Get("fieldSelector"))
	s.mu.Lock()
	from, _ := strconv.ParseUint(q.Get("resourceVersion"), 10, 64)
	if q.Get("sendInitialEvents") == "true" {
		items := s.listLocked(k.Resource, ns, only)
		from = s.rv
		s.mu.Unlock()
		for _, it := range items {
			b, _ := json.Marshal(it)
			if !send("ADDED", b) {
				return
			}
		}
		bm, _ := json.Marshal(map[string]any{"kind": k.Kind, "apiVersion": k.Group + "/" + k.Version, "metadata": map[string]any{
			"resourceVersion": strconv.FormatUint(from, 10), "annotations": map[string]string{"k8s.io/initial-events-end": "true"}}})
		if !send("BOOKMARK", bm) {
			return
		}
		s.mu.Lock()
	} else if q.Get("resourceVersion") == "" || q.Get("resourceVersion") == "0" {
		from = s.rv
	}
	for {
		var pending []crdEvent
		for _, e := range s.history {
			if e.rv > from && e.resource == k.Resource && (ns == "" || e.ns == ns) && (only == "" || e.name == only) {
				pending = append(pending, e)
			}
		}
		from = s.rv
		changed := s.changed
		s.mu.Unlock()
		for _, e := range pending {
			if !send(e.typ, e.obj) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-time.After(5 * time.Second):
			if q.Get("allowWatchBookmarks") == "true" {
				s.mu.Lock()
				rv := s.rv
				s.mu.Unlock()
				bm, _ := json.Marshal(map[string]any{"kind": k.Kind, "apiVersion": k.Group + "/" + k.Version,
					"metadata": map[string]any{"resourceVersion": strconv.FormatUint(rv, 10)}})
				if !send("BOOKMARK", bm) {
					return
				}
			}
		}
		s.mu.Lock()
	}
}
