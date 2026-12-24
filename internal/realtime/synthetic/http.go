package synthetic

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

// ServerVersion is what the fake API server reports, so it is recognisable
// in the cluster overview.
const ServerVersion = "v1.35.0-klados-synthetic"

// Handler serves the Cluster as a Kubernetes API server, enough for the
// cluster Manager (version, discovery, permissions, health) and for every
// list, watch, get and delete klados makes. Anyone may do anything: the
// permissions review grants every verb.
func (c *Cluster) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"/healthz", "/livez", "/readyz"} {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	}
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"major": "1", "minor": "35", "gitVersion": ServerVersion, "platform": "linux/amd64"})
	})
	mux.HandleFunc("GET /api", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIVersions", "versions": []string{"v1"},
			"serverAddressByClientCIDRs": []map[string]string{{"clientCIDR": "0.0.0.0/0", "serverAddress": "127.0.0.1"}}})
	})
	mux.HandleFunc("GET /apis", func(w http.ResponseWriter, _ *http.Request) {
		group := func(name, version string) map[string]any {
			gv := map[string]string{"groupVersion": name + "/" + version, "version": version}
			return map[string]any{"name": name, "versions": []any{gv}, "preferredVersion": gv}
		}
		groups := []any{group("apps", "v1"), group("authorization.k8s.io", "v1")}
		for _, k := range c.bareGroups() {
			groups = append(groups, group(k.group, k.version))
		}
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": groups})
	})
	// The index of the schemas; a test that wants one serves the document.
	mux.HandleFunc("GET /openapi/v3", func(w http.ResponseWriter, _ *http.Request) {
		paths := map[string]any{}
		for i, k := range kinds {
			path := "api/" + k.version
			if k.group != "" {
				path = "apis/" + k.apiVersion()
			}
			if c.serves(i) {
				paths[path] = map[string]string{"serverRelativeURL": "/openapi/v3/" + path + "?hash=0"}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
	})
	for _, k := range c.bareGroups() {
		mux.HandleFunc("GET /apis/"+k.apiVersion(), func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, c.resourceList(k.apiVersion(), k.group))
		})
		mux.HandleFunc("/apis/"+k.apiVersion()+"/", c.serveResource)
	}
	mux.HandleFunc("GET /openapi/v3/", c.openAPI)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pods/{name}/eviction", c.evict)
	mux.HandleFunc("GET /api/v1", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, c.resourceList("v1", "")) })
	mux.HandleFunc("GET /apis/apps/v1", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, c.resourceList("apps/v1", "apps"))
	})
	mux.HandleFunc("GET /apis/authorization.k8s.io/v1", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIResourceList", "groupVersion": "authorization.k8s.io/v1", "resources": []any{
			map[string]any{"name": "selfsubjectrulesreviews", "kind": "SelfSubjectRulesReview", "namespaced": false, "verbs": []string{"create"}},
			map[string]any{"name": "selfsubjectaccessreviews", "kind": "SelfSubjectAccessReview", "namespaced": false, "verbs": []string{"create"}},
		}})
	})
	mux.HandleFunc("POST /apis/authorization.k8s.io/v1/selfsubjectrulesreviews", func(w http.ResponseWriter, r *http.Request) {
		review := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&review)
		review["status"] = map[string]any{
			"resourceRules":    []any{map[string]any{"verbs": []string{"*"}, "apiGroups": []string{"*"}, "resources": []string{"*"}}},
			"nonResourceRules": []any{map[string]any{"verbs": []string{"*"}, "nonResourceURLs": []string{"*"}}},
			"incomplete":       false,
		}
		writeJSON(w, http.StatusCreated, review)
	})
	mux.HandleFunc("POST /apis/authorization.k8s.io/v1/selfsubjectaccessreviews", func(w http.ResponseWriter, r *http.Request) {
		review := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&review)
		review["status"] = map[string]any{"allowed": true}
		writeJSON(w, http.StatusCreated, review)
	})
	mux.HandleFunc("/api/v1/", c.serveResource)
	mux.HandleFunc("/apis/apps/v1/", c.serveResource)
	mux.HandleFunc("/", http.NotFound)
	return c.wire(mux)
}

// serves tells whether the cluster has that kind at all.
func (c *Cluster) serves(kind int) bool { return kind < kindBare || c.cfg.BareKinds > 0 }

// bareGroups is a kind of each API group that only bare kinds are of.
func (c *Cluster) bareGroups() []kindInfo {
	var out []kindInfo
	for i, k := range kinds {
		if i >= kindBare && c.serves(i) && k.group != "" && k.group != "apps" && !slices.ContainsFunc(out, func(o kindInfo) bool { return o.group == k.group }) {
			out = append(out, k)
		}
	}
	return out
}

func (c *Cluster) resourceList(groupVersion, group string) map[string]any {
	var resources []any
	for i, k := range kinds {
		if k.group != group || !c.serves(i) {
			continue
		}
		resources = append(resources, map[string]any{
			"name": k.resource, "singularName": strings.ToLower(k.kind), "kind": k.kind, "namespaced": k.namespaced,
			"verbs": []string{"get", "list", "watch", "delete"},
		})
	}
	if groupVersion == "v1" {
		resources = append(resources, map[string]any{"name": "pods/eviction", "singularName": "", "kind": "Eviction", "group": "policy", "version": "v1", "namespaced": true, "verbs": []string{"create"}})
	}
	return map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": groupVersion, "resources": resources}
}

// openAPI is the document of a group and version. It has no schemas, and says of each
// kind that the server checks the fields of what it is sent: else Helm wants the
// schemas, to do it by itself.
func (c *Cluster) openAPI(w http.ResponseWriter, r *http.Request) {
	paths := map[string]any{}
	for i, k := range kinds {
		at := "/api/" + k.version
		if k.group != "" {
			at = "/apis/" + k.apiVersion()
		}
		if c.serves(i) && r.URL.Path == "/openapi/v3"+at {
			paths[at+"/"+k.resource+"/{name}"] = map[string]any{"patch": map[string]any{
				"parameters":                      []any{map[string]string{"name": "fieldValidation", "in": "query"}},
				"x-kubernetes-group-version-kind": map[string]string{"group": k.group, "version": k.version, "kind": k.kind},
			}}
		}
	}
	if len(paths) == 0 {
		writeStatus(w, apierrors.NewNotFound(schemaGR(r.URL.Path), ""))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"openapi": "3.0.0", "paths": paths})
}

// refusedBody says why obj cannot be one of k in namespace, nil if it can.
func (c *Cluster) refusedBody(k kindInfo, namespace string, obj map[string]any) error {
	if obj["kind"] != nil && obj["kind"] != k.kind || obj["apiVersion"] != nil && obj["apiVersion"] != k.apiVersion() {
		return apierrors.NewBadRequest(fmt.Sprintf("the object is no %s of %s", k.kind, k.apiVersion()))
	}
	meta, _ := obj["metadata"].(map[string]any)
	if ns, _ := meta["namespace"].(string); ns != "" && k.namespaced && ns != namespace {
		return apierrors.NewBadRequest("the namespace of the provided object does not match the namespace sent on the request")
	}
	if data, _ := obj["data"].(map[string]any); k.kind == "Secret" {
		size := 0
		for _, v := range data {
			v, _ := v.(string)
			size += base64.StdEncoding.DecodedLen(len(v))
		}
		if size > corev1.MaxSecretSize+3*len(data) { // but for the padding
			name, _ := meta["name"].(string)
			return apierrors.NewInvalid(schema.GroupKind{Kind: k.kind}, name, field.ErrorList{field.TooLong(field.NewPath("data"), "", corev1.MaxSecretSize)})
		}
	}
	return nil
}

// refusedOptions says why no list or watch can have the options q, nil if one can.
func (c *Cluster) refusedOptions(q url.Values) error {
	invalid := func(name, why string) error {
		return apierrors.NewInvalid(schema.GroupKind{Group: "meta.k8s.io", Kind: "ListOptions"}, "", field.ErrorList{field.Forbidden(field.NewPath(name), why)})
	}
	rv, match, initial := q.Get("resourceVersion"), q.Get("resourceVersionMatch"), q.Get("sendInitialEvents") != ""
	switch {
	case initial && match != string(metav1.ResourceVersionMatchNotOlderThan):
		return invalid("resourceVersionMatch", "sendInitialEvents requires setting resourceVersionMatch to NotOlderThan")
	case match != "" && rv == "" && !initial:
		return invalid("resourceVersionMatch", "resourceVersionMatch is forbidden unless resourceVersion is provided")
	}
	if limit := q.Get("limit"); limit != "" {
		if _, err := strconv.ParseInt(limit, 10, 64); err != nil {
			return apierrors.NewBadRequest(err.Error())
		}
	}
	if rv == "" || q.Get("watch") != "" {
		return nil
	}
	asked, err := strconv.ParseUint(rv, 10, 64)
	if err != nil {
		return apierrors.NewBadRequest("invalid resource version " + strconv.Quote(rv))
	}
	c.mu.Lock()
	now := c.rv
	c.mu.Unlock()
	if asked > now {
		err := apierrors.NewTimeoutError(fmt.Sprintf("Too large resource version: %d, current: %d", asked, now), 1)
		err.ErrStatus.Details.Causes = []metav1.StatusCause{{Type: metav1.CauseTypeResourceVersionTooLarge, Message: "Too large resource version"}}
		return err
	}
	return nil
}

// evict has a pod leave at once: no budget is asked, and none has a grace period.
func (c *Cluster) evict(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	o, found := c.get(kindPods, r.PathValue("namespace"), name)
	if !found {
		writeStatus(w, apierrors.NewNotFound(schemaGR("pods"), name))
		return
	}
	var eviction struct {
		DeleteOptions *metav1.DeleteOptions `json:"deleteOptions"`
	}
	if _ = json.NewDecoder(r.Body).Decode(&eviction); eviction.DeleteOptions == nil || len(eviction.DeleteOptions.DryRun) == 0 {
		_ = c.Delete(GVRPods, o.index)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeStatus(w http.ResponseWriter, err error) {
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		status = apierrors.NewInternalError(err)
	}
	s := status.Status()
	s.Kind, s.APIVersion = "Status", "v1"
	if s.Details != nil && s.Details.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(s.Details.RetryAfterSeconds)))
	}
	writeJSON(w, int(s.Code), s)
}

func schemaGR(resource string) schema.GroupResource { return schema.GroupResource{Resource: resource} }

// route splits /api/v1/[namespaces/<ns>/]<resource>[/<name>] and what is under
// /apis/<group>/<version>/. A namespace object is /api/v1/namespaces/<name>.
func route(path string) (group, namespace, resource, name string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/v1/")
	if !found {
		if rest, found = strings.CutPrefix(path, "/apis/"); !found {
			return "", "", "", "", false
		}
		group, rest, _ = strings.Cut(rest, "/")
		_, rest, _ = strings.Cut(rest, "/")
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) >= 3 && parts[0] == "namespaces" {
		namespace, parts = parts[1], parts[2:]
	}
	switch len(parts) {
	case 1:
		return group, namespace, parts[0], "", true
	case 2:
		return group, namespace, parts[0], parts[1], true
	}
	return "", "", "", "", false
}

func (c *Cluster) serveResource(w http.ResponseWriter, r *http.Request) {
	group, namespace, resource, name, ok := route(r.URL.Path)
	kind := -1
	for i, k := range kinds {
		if ok && k.group == group && k.resource == resource && c.serves(i) {
			kind = i
		}
	}
	if kind < 0 {
		writeStatus(w, apierrors.NewNotFound(schemaGR(r.URL.Path), ""))
		return
	}
	k := kinds[kind]
	if !k.namespaced && namespace != "" {
		writeStatus(w, apierrors.NewNotFound(schemaGR(r.URL.Path), name))
		return
	}
	if k.namespaced && namespace == "" {
		// Over all namespaces there are only lists.
		switch {
		case name != "":
			writeStatus(w, apierrors.NewNotFound(schemaGR(r.URL.Path), ""))
			return
		case r.Method != http.MethodGet:
			writeStatus(w, apierrors.NewMethodNotSupported(schemaGR(k.resource), r.Method))
			return
		}
	}
	q := r.URL.Query()
	fields := q.Get("fieldSelector")
	if name != "" {
		fields = strings.Trim(fields+",metadata.name="+name, ",")
	}
	query, err := c.newQuery(k.gvr, namespace, fields)
	if err == nil {
		query.labels, err = labels.Parse(q.Get("labelSelector"))
	}
	if err != nil {
		writeStatus(w, apierrors.NewBadRequest(err.Error()))
		return
	}
	if r.Method == http.MethodGet && name == "" {
		if err := c.refusedOptions(q); err != nil {
			writeStatus(w, err)
			return
		}
	}
	dryRun := q.Get("dryRun") != ""
	watching := q.Get("watch") == "true" || q.Get("watch") == "1"
	verb := "list"
	switch {
	case watching:
		verb = "watch"
	case name != "":
		verb = "get"
	}
	// A metadata request (section 22.5) is answered as one, unless the
	// Cluster ignores them as some aggregated API servers do.
	asked := r.Method == http.MethodGet && wantsMetadata(r.Header.Get("Accept"), verb == "list")
	meta := asked && !c.cfg.IgnoreMetadata
	full := r.Method == http.MethodGet && !asked && verb != "get" && !strings.Contains(fields, "metadata.name=")
	if full && c.cfg.FailFull == k.resource {
		writeStatus(w, errors.New("synthetic outage of full requests"))
		return
	}
	if full && c.cfg.HoldFull == k.resource {
		select {
		case <-c.released:
		case <-r.Context().Done():
			return
		}
	}
	var ct *counter
	if r.Method == http.MethodGet {
		ct = c.counter(kind, verb, asked)
		if t := tapOf(r.Context()); t != nil {
			t.ct.Store(ct)
		}
		w = &bodyCounted{ResponseWriter: w, ct: ct}
	}
	switch {
	case r.Method == http.MethodGet && verb == "get":
		o, found := c.get(kind, namespace, name)
		if !found {
			writeStatus(w, apierrors.NewNotFound(schemaGR(k.resource), name))
			return
		}
		if b, ok := c.replacement(o); ok && !meta {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(c.render(nil, o, meta, ct))
	case r.Method == http.MethodPut && name != "":
		o, found := c.get(kind, namespace, name)
		if !found {
			writeStatus(w, apierrors.NewNotFound(schemaGR(k.resource), name))
			return
		}
		body, err := objectOf(r)
		if err != nil {
			writeStatus(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		if err := c.refusedBody(k, namespace, body); err != nil {
			writeStatus(w, err)
			return
		}
		if meta, _ := body["metadata"].(map[string]any); meta != nil && meta["resourceVersion"] == nil {
			// Whatever is there.
			meta["resourceVersion"] = strconv.FormatUint(o.rv, 10)
		}
		if dryRun {
			writeJSON(w, http.StatusOK, body)
			return
		}
		stored, err := c.replace(o, name, body)
		if err != nil {
			writeStatus(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(stored)
	case r.Method == http.MethodPost && name == "":
		body, err := objectOf(r)
		if err != nil {
			writeStatus(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		if err := c.refusedBody(k, namespace, body); err != nil {
			writeStatus(w, err)
			return
		}
		stored, err := c.create(kind, namespace, body, dryRun)
		if err != nil {
			writeStatus(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, stored)
	case r.Method == http.MethodPatch && name != "" && slices.Contains([]string{string(types.MergePatchType), string(types.StrategicMergePatchType)}, r.Header.Get("Content-Type")):
		// A strategic one is that of a cordon, which has no lists.
		o, found := c.get(kind, namespace, name)
		if !found {
			writeStatus(w, apierrors.NewNotFound(schemaGR(k.resource), name))
			return
		}
		current, ok := c.replacement(o)
		if !ok {
			current = c.render(nil, o, false, nil)
		}
		var body, patch map[string]any
		if err := errors.Join(json.Unmarshal(current, &body), json.NewDecoder(r.Body).Decode(&patch)); err != nil {
			writeStatus(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		if meta, _ := patch["metadata"].(map[string]any); meta["uid"] != nil && meta["uid"] != uid(kind, o.index, int(o.inc)) {
			writeStatus(w, apierrors.NewInvalid(schema.GroupKind{Group: k.group, Kind: k.kind}, name, field.ErrorList{field.Invalid(field.NewPath("metadata", "uid"), meta["uid"], "field is immutable")}))
			return
		}
		mergePatch(body, patch)
		if dryRun {
			writeJSON(w, http.StatusOK, body)
			return
		}
		stored, err := c.replace(o, name, body)
		if err != nil {
			writeStatus(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(stored)
	case r.Method == http.MethodPatch && name != "" && r.Header.Get("Content-Type") == string(types.ApplyPatchType):
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeStatus(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		meta, _ := body["metadata"].(map[string]any)
		if err := c.refusedBody(k, namespace, body); err != nil {
			writeStatus(w, err)
			return
		}
		switch {
		case q.Get("fieldManager") == "":
			writeStatus(w, apierrors.NewInvalid(schema.GroupKind{Group: "meta.k8s.io", Kind: "PatchOptions"}, "", field.ErrorList{field.Required(field.NewPath("fieldManager"), "is required for apply patch")}))
			return
		case meta["managedFields"] != nil:
			writeStatus(w, apierrors.NewBadRequest("metadata.managedFields must be nil"))
			return
		case meta["name"] != name:
			writeStatus(w, apierrors.NewBadRequest("the name of the object does not match the name on the URL"))
			return
		}
		stored, created, err := c.apply(kind, namespace, name, body, dryRun, q.Get("force") == "true")
		switch {
		case err != nil:
			writeStatus(w, err)
		case created:
			writeJSON(w, http.StatusCreated, stored)
		default:
			writeJSON(w, http.StatusOK, stored)
		}
	case r.Method == http.MethodDelete && name != "":
		o, found := c.get(kind, namespace, name)
		if !found {
			writeStatus(w, apierrors.NewNotFound(schemaGR(k.resource), name))
			return
		}
		var opts metav1.DeleteOptions
		_ = json.NewDecoder(r.Body).Decode(&opts)
		if want := uidPrecondition(opts); want != "" && want != uid(kind, o.index, int(o.inc)) {
			writeStatus(w, apierrors.NewConflict(schemaGR(k.resource), name, errors.New("the UID in the precondition does not match")))
			return
		}
		if !dryRun && len(opts.DryRun) == 0 {
			_ = c.Delete(k.gvr, o.index)
		}
		writeJSON(w, http.StatusOK, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
	case r.Method == http.MethodGet && watching:
		c.serveWatch(w, r, query, meta, ct)
	case r.Method == http.MethodGet:
		opts := metav1.ListOptions{Continue: q.Get("continue"), ResourceVersion: q.Get("resourceVersion")}
		if l, err := strconv.ParseInt(q.Get("limit"), 10, 64); err == nil {
			opts.Limit = l
		}
		l, err := c.list(query, opts)
		if err != nil {
			writeStatus(w, err)
			return
		}
		l.meta, l.ct = meta, ct
		w.Header().Set("Content-Type", "application/json")
		_ = l.writeTo(w)
	case r.Method == http.MethodPatch && name != "":
		// A JSON patch too, which the real one takes.
		writeStatus(w, &apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: http.StatusUnsupportedMediaType,
			Reason: metav1.StatusReasonUnsupportedMediaType, Message: "the body of the request was in an unknown format"}})
	default:
		writeStatus(w, apierrors.NewMethodNotSupported(schemaGR(k.resource), r.Method))
	}
}

// objectOf is the object that a POST or a PUT brings: as protobuf from Helm.
func objectOf(r *http.Request) (map[string]any, error) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if r.Header.Get("Content-Type") == runtime.ContentTypeProtobuf {
		obj, _, err := scheme.Codecs.UniversalDeserializer().Decode(b, nil, nil)
		if err != nil {
			return nil, err
		}
		if b, err = json.Marshal(obj); err != nil {
			return nil, err
		}
	}
	var body map[string]any
	err = json.Unmarshal(b, &body)
	return body, err
}

// mergePatch changes obj as a JSON merge patch says.
func mergePatch(obj, patch map[string]any) {
	for k, v := range patch {
		m, ok := v.(map[string]any)
		switch {
		case v == nil:
			delete(obj, k)
		case ok:
			sub, _ := obj[k].(map[string]any)
			if sub == nil {
				sub = map[string]any{}
			}
			mergePatch(sub, m)
			obj[k] = sub
		default:
			obj[k] = v
		}
	}
}

func uidPrecondition(opts metav1.DeleteOptions) string {
	if opts.Preconditions == nil || opts.Preconditions.UID == nil {
		return ""
	}
	return string(*opts.Preconditions.UID)
}

// serveWatch sends PartialObjectMetadata events and bookmarks when meta is
// set, and counts what it renders to ct.
func (c *Cluster) serveWatch(w http.ResponseWriter, r *http.Request, q query, meta bool, ct *counter) {
	params := r.URL.Query()
	from := params.Get("resourceVersion")
	// WatchList: the current objects as ADDED events, a bookmark marking
	// their end, then the watch from there.
	var initial *listing
	if params.Get("sendInitialEvents") == "true" {
		var err error
		if initial, err = c.list(q, metav1.ListOptions{}); err != nil {
			writeStatus(w, err)
			return
		}
		from = strconv.FormatUint(initial.rv, 10)
	}
	s, err := c.watch(q, from)
	if err != nil {
		writeStatus(w, apiError(q, err))
		return
	}
	ctx := r.Context()
	if t, err := strconv.Atoi(params.Get("timeoutSeconds")); err == nil && t > 0 {
		var cancel func()
		ctx, cancel = context.WithTimeout(ctx, time.Duration(t)*time.Second)
		defer cancel()
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	out := bufio.NewWriterSize(w, 64<<10)
	flush := func() {
		_ = out.Flush()
		if flusher != nil {
			flusher.Flush()
		}
	}
	flush()
	bookmarks := params.Get("allowWatchBookmarks") == "true"
	lastBookmark := time.Now()
	k := kinds[q.kind]
	kind, apiVersion := k.kind, k.apiVersion()
	if meta {
		kind, apiVersion = "PartialObjectMetadata", "meta.k8s.io/v1"
	}
	var buf []byte
	if initial != nil {
		for _, o := range initial.objs {
			buf = append(buf[:0], `{"type":"ADDED","object":`...)
			at := len(buf)
			var rendered counter
			buf = c.render(buf, o, meta, &rendered)
			if !q.labelsMatch(buf[at:]) {
				continue
			}
			ct.sent(&rendered)
			if _, err := out.Write(append(buf, "}\n"...)); err != nil {
				return
			}
		}
		fmt.Fprintf(out, `{"type":"BOOKMARK","object":{"kind":%q,"apiVersion":%q,"metadata":{"resourceVersion":"%d","annotations":{%q:"true"}}}}`+"\n",
			kind, apiVersion, initial.rv, metav1.InitialEventsAnnotationKey)
		flush()
	}
	for {
		next, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		typ, o, err := s.next(next)
		stop()
		switch {
		case err == nil:
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
			// Idle: push what is buffered, and a bookmark now and then.
			flush()
			if bookmarks && time.Since(lastBookmark) > 5*time.Second {
				lastBookmark = time.Now()
				fmt.Fprintf(out, `{"type":"BOOKMARK","object":{"kind":%q,"apiVersion":%q,"metadata":{"resourceVersion":"%d"}}}`+"\n", kind, apiVersion, s.progress())
				flush()
			}
			continue
		case errors.Is(err, errExpired):
			status := apierrors.NewResourceExpired(err.Error()).ErrStatus
			status.Kind, status.APIVersion = "Status", "v1"
			payload, _ := json.Marshal(map[string]any{"type": "ERROR", "object": status})
			_, _ = out.Write(append(payload, '\n'))
			flush()
			return
		default:
			flush()
			return
		}
		buf = append(buf[:0], `{"type":"`...)
		buf = append(buf, typ...)
		buf = append(buf, `","object":`...)
		at := len(buf)
		var rendered counter
		buf = c.render(buf, o, meta, &rendered)
		if !q.labelsMatch(buf[at:]) {
			continue
		}
		ct.sent(&rendered)
		buf = append(buf, "}\n"...)
		if _, err := out.Write(buf); err != nil {
			return
		}
	}
}

// HTTPConnector reaches a Cluster's Handler at url the way klados reaches a
// real cluster: client-go's REST client and source.RESTAPI.
func HTTPConnector(url string) (source.Connector, error) {
	return httpConnector{cfg: &rest.Config{Host: url, QPS: 1000, Burst: 1000}}, nil
}

type httpConnector struct {
	cfg *rest.Config
}

func (h httpConnector) API(key realtime.SourceKey) (source.API, error) {
	kind := ""
	if k, ok := kindOf(key.GVR); ok {
		kind = kinds[k].kind
	}
	return source.NewRESTAPI(h.cfg, key, kind)
}

func (httpConnector) Changed(string) <-chan struct{} { return nil }
