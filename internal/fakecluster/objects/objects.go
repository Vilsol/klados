// Package objects serves the objects of files beside those of the synthetic API
// server, with the kinds that this does not have: for whoever writes a plugin for
// custom resources and wants to see it in klados.
package objects

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/uuid"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/scheme"
)

// maxBody bounds what a request may send.
const maxBody = 4 << 20

type kind struct {
	name       string
	namespaced bool
}

type event struct {
	version uint64
	gvr     schema.GroupVersionResource
	typ     string
	object  *unstructured.Unstructured
}

// Objects are the objects of files, which requests change in memory.
type Objects struct {
	mu      sync.Mutex
	kinds   map[schema.GroupVersionResource]kind
	objects map[schema.GroupVersionResource]map[string]*unstructured.Unstructured
	// log is every change; more is closed at the next one.
	log     []event
	more    chan struct{}
	version uint64
}

// Read takes the objects of a file, or those in the files of a folder, YAML or
// JSON, whatever else is in there. A
// CustomResourceDefinition among them says the names and the scope of its kind;
// of another kind the usual plural is taken, and that it has namespaces when one
// of its objects is in one.
func Read(path string) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	err := filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || file != path && !slices.Contains([]string{".yaml", ".yml", ".json"}, filepath.Ext(file)) {
			return err
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		docs := utilyaml.NewYAMLOrJSONDecoder(bufio.NewReader(f), 4096)
		for {
			var doc any
			if err := docs.Decode(&doc); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
			u := &unstructured.Unstructured{}
			u.Object, _ = doc.(map[string]any)
			switch {
			case u.GetKind() != "" && u.GetAPIVersion() != "" && u.GetName() != "":
				out = append(out, u)
			case file == path && doc != nil:
				return fmt.Errorf("%s has an object without apiVersion, kind or metadata.name", file)
			}
		}
	})
	return out, err
}

// Handler is next with the objects besides its own. An object of a kind that next
// has is created there.
func Handler(next http.Handler, all []*unstructured.Unstructured) (http.Handler, error) {
	all = defined(all)
	o := &Objects{kinds: map[schema.GroupVersionResource]kind{}, objects: map[schema.GroupVersionResource]map[string]*unstructured.Unstructured{}, more: make(chan struct{}), version: 1}
	named := map[schema.GroupVersionKind]schema.GroupVersionResource{}
	for _, u := range all {
		if u.GetKind() != "CustomResourceDefinition" {
			continue
		}
		group, _, _ := unstructured.NestedString(u.Object, "spec", "group")
		plural, _, _ := unstructured.NestedString(u.Object, "spec", "names", "plural")
		name, _, _ := unstructured.NestedString(u.Object, "spec", "names", "kind")
		scope, _, _ := unstructured.NestedString(u.Object, "spec", "scope")
		versions, _, _ := unstructured.NestedSlice(u.Object, "spec", "versions")
		for _, v := range versions {
			v, _ := v.(map[string]any)
			version, _ := v["name"].(string)
			if served, _ := v["served"].(bool); !served {
				continue
			}
			gvr := schema.GroupVersionResource{Group: group, Version: version, Resource: plural}
			o.kinds[gvr] = kind{name, scope != "Cluster"}
			named[schema.GroupVersionKind{Group: group, Version: version, Kind: name}] = gvr
		}
	}
	namespaces := map[string]bool{}
	for _, u := range all {
		if ns := u.GetNamespace(); ns != "" && !namespaces[ns] {
			namespaces[ns] = true
			var there metav1.Status
			if ask(next, http.MethodGet, "/api/v1/namespaces/"+ns, nil, &there) == http.StatusNotFound {
				one := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}}
				if err := create(next, schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}, one); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, u := range all {
		gvk := u.GroupVersionKind()
		gvr, ok := named[gvk]
		if !ok {
			gvr, _ = meta.UnsafeGuessKindToResource(gvk)
			if served(next, gvr) {
				if err := create(next, gvr, u); err != nil {
					return nil, err
				}
				continue
			}
			o.kinds[gvr] = kind{gvk.Kind, o.kinds[gvr].namespaced || u.GetNamespace() != ""}
		}
		if made := u.GetCreationTimestamp(); made.IsZero() {
			u.SetCreationTimestamp(metav1.Now())
		}
		if u.GetUID() == "" {
			u.SetUID(uuid.NewUUID())
		}
		if o.kinds[gvr].namespaced && u.GetNamespace() == "" {
			u.SetNamespace("default")
		}
		o.put(gvr, "ADDED", u)
	}
	return o.handler(next), nil
}

// defined is all, with a CustomResourceDefinition for each custom kind that has none:
// klados asks for it.
func defined(all []*unstructured.Unstructured) []*unstructured.Unstructured {
	has, namespaced := map[string]bool{}, map[string]bool{}
	name := func(u *unstructured.Unstructured) string {
		gvr, _ := meta.UnsafeGuessKindToResource(u.GroupVersionKind())
		return gvr.Resource + "." + gvr.Group
	}
	for _, u := range all {
		if u.GetKind() == "CustomResourceDefinition" {
			group, _, _ := unstructured.NestedString(u.Object, "spec", "group")
			kind, _, _ := unstructured.NestedString(u.Object, "spec", "names", "kind")
			has[kind+"."+group] = true
		}
		namespaced[name(u)] = namespaced[name(u)] || u.GetNamespace() != ""
	}
	for _, u := range all {
		gvk := u.GroupVersionKind()
		of := gvk.Kind + "." + gvk.Group
		if gvk.Group == "" || scheme.Scheme.IsGroupRegistered(gvk.Group) || gvk.Kind == "CustomResourceDefinition" || has[of] {
			continue
		}
		has[of] = true
		scope, plural := "Cluster", name(u)
		if namespaced[plural] {
			scope = "Namespaced"
		}
		all = append(all, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]any{"name": plural},
			"spec": map[string]any{"group": gvk.Group, "scope": scope,
				"names":    map[string]any{"kind": gvk.Kind, "listKind": gvk.Kind + "List", "plural": strings.TrimSuffix(plural, "."+gvk.Group), "singular": strings.ToLower(gvk.Kind)},
				"versions": []any{map[string]any{"name": gvk.Version, "served": true, "storage": true, "schema": map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}}}}},
		}})
	}
	return all
}

func groupPath(gv schema.GroupVersion) string {
	if gv.Group == "" {
		return "/api/" + gv.Version
	}
	return "/apis/" + gv.Group + "/" + gv.Version
}

// kept is an answer in memory.
type kept struct {
	bytes.Buffer
	header http.Header
	code   int
}

func (k *kept) Header() http.Header  { return k.header }
func (k *kept) WriteHeader(code int) { k.code = code }

// ask gives the answer of next, read as JSON into v.
func ask(next http.Handler, method, path string, body []byte, v any) int {
	r, err := http.NewRequestWithContext(context.Background(), method, path, bytes.NewReader(body))
	if err != nil {
		return http.StatusBadRequest
	}
	r.Header.Set("Content-Type", "application/json")
	w := &kept{header: http.Header{}, code: http.StatusOK}
	next.ServeHTTP(w, r)
	_ = json.Unmarshal(w.Bytes(), v)
	return w.code
}

func served(next http.Handler, gvr schema.GroupVersionResource) bool {
	var list metav1.APIResourceList
	ask(next, http.MethodGet, groupPath(gvr.GroupVersion()), nil, &list)
	return slices.ContainsFunc(list.APIResources, func(r metav1.APIResource) bool { return r.Name == gvr.Resource })
}

func create(next http.Handler, gvr schema.GroupVersionResource, u *unstructured.Unstructured) error {
	path := groupPath(gvr.GroupVersion()) + "/" + gvr.Resource
	if ns := u.GetNamespace(); ns != "" {
		path = groupPath(gvr.GroupVersion()) + "/namespaces/" + ns + "/" + gvr.Resource
	}
	body, err := json.Marshal(u.Object)
	if err != nil {
		return err
	}
	var status metav1.Status
	// Of two with one name the first is taken.
	if code := ask(next, http.MethodPost, path, body, &status); code >= 300 && code != http.StatusConflict {
		return fmt.Errorf("the fake cluster does not take %s %s: %d %s", u.GetKind(), u.GetName(), code, status.Message)
	}
	return nil
}

func key(namespace, name string) string { return namespace + "/" + name }

// put notes the change of an object. The caller holds mu, or nobody else has o yet.
func (o *Objects) put(gvr schema.GroupVersionResource, typ string, u *unstructured.Unstructured) {
	o.version++
	u.SetResourceVersion(strconv.FormatUint(o.version, 10))
	if o.objects[gvr] == nil {
		o.objects[gvr] = map[string]*unstructured.Unstructured{}
	}
	if at := key(u.GetNamespace(), u.GetName()); typ == "DELETED" {
		delete(o.objects[gvr], at)
	} else {
		o.objects[gvr][at] = u
	}
	o.log = append(o.log, event{o.version, gvr, typ, u})
	close(o.more)
	o.more = make(chan struct{})
}

func (o *Objects) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.Trim(r.URL.Path, "/")
		if path == "apis" {
			var groups metav1.APIGroupList
			ask(next, http.MethodGet, "/apis", nil, &groups)
			o.addGroups(&groups)
			answer(w, http.StatusOK, groups)
			return
		}
		parts := strings.Split(path, "/")
		var gv schema.GroupVersion
		switch {
		case parts[0] == "api" && len(parts) >= 2:
			gv, parts = schema.GroupVersion{Version: parts[1]}, parts[2:]
		case parts[0] == "apis" && len(parts) >= 3:
			gv, parts = schema.GroupVersion{Group: parts[1], Version: parts[2]}, parts[3:]
		default:
			next.ServeHTTP(w, r)
			return
		}
		if len(parts) == 0 && slices.ContainsFunc(slices.Collect(maps.Keys(o.kinds)), func(k schema.GroupVersionResource) bool { return k.GroupVersion() == gv }) {
			list := metav1.APIResourceList{GroupVersion: gv.String()}
			list.Kind, list.APIVersion = "APIResourceList", "v1"
			ask(next, http.MethodGet, groupPath(gv), nil, &list)
			for gvr, k := range o.kinds {
				if gvr.GroupVersion() == gv {
					list.APIResources = append(list.APIResources, metav1.APIResource{Name: gvr.Resource, SingularName: strings.ToLower(k.name), Kind: k.name, Namespaced: k.namespaced,
						Verbs: metav1.Verbs{"get", "list", "watch", "create", "update", "patch", "delete"}})
				}
			}
			answer(w, http.StatusOK, list)
			return
		}
		namespace := ""
		if len(parts) > 2 && parts[0] == "namespaces" {
			namespace, parts = parts[1], parts[2:]
		}
		var gvr schema.GroupVersionResource
		if len(parts) > 0 {
			gvr = gv.WithResource(parts[0])
		}
		if _, ok := o.kinds[gvr]; !ok {
			next.ServeHTTP(w, r)
			return
		}
		if len(parts) == 1 && r.Method == http.MethodGet {
			o.list(w, r, gvr, namespace)
			return
		}
		name := ""
		if len(parts) > 1 {
			name = parts[1]
		}
		out, err := o.one(r, gvr, namespace, name)
		if err != nil {
			status := apierrors.APIStatus(nil)
			if !errors.As(err, &status) {
				status = apierrors.NewBadRequest(err.Error())
			}
			s := status.Status()
			s.Kind, s.APIVersion = "Status", "v1"
			answer(w, int(s.Code), s)
			return
		}
		answer(w, http.StatusOK, out)
	})
}

func (o *Objects) addGroups(groups *metav1.APIGroupList) {
	groups.Kind, groups.APIVersion = "APIGroupList", "v1"
	for _, gvr := range slices.SortedFunc(maps.Keys(o.kinds), func(a, b schema.GroupVersionResource) int { return cmp.Compare(a.String(), b.String()) }) {
		if gvr.Group == "" {
			continue
		}
		v := metav1.GroupVersionForDiscovery{GroupVersion: gvr.GroupVersion().String(), Version: gvr.Version}
		i := slices.IndexFunc(groups.Groups, func(g metav1.APIGroup) bool { return g.Name == gvr.Group })
		if i < 0 {
			groups.Groups = append(groups.Groups, metav1.APIGroup{Name: gvr.Group, PreferredVersion: v})
			i = len(groups.Groups) - 1
		}
		if !slices.Contains(groups.Groups[i].Versions, v) {
			groups.Groups[i].Versions = append(groups.Groups[i].Versions, v)
		}
	}
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// list answers a list or a watch.
func (o *Objects) list(w http.ResponseWriter, r *http.Request, gvr schema.GroupVersionResource, namespace string) {
	q := r.URL.Query()
	byLabel, err := labels.Parse(q.Get("labelSelector"))
	byField, err2 := fields.ParseSelector(q.Get("fieldSelector"))
	if err = errors.Join(err, err2); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	wanted := func(u *unstructured.Unstructured) bool {
		return (namespace == "" || u.GetNamespace() == namespace) && byLabel.Matches(labels.Set(u.GetLabels())) &&
			byField.Matches(fields.Set{"metadata.name": u.GetName(), "metadata.namespace": u.GetNamespace()})
	}
	o.mu.Lock()
	items, at := []any{}, o.version
	for _, k := range slices.Sorted(maps.Keys(o.objects[gvr])) {
		if u := o.objects[gvr][k]; wanted(u) {
			items = append(items, u.Object)
		}
	}
	o.mu.Unlock()
	k := o.kinds[gvr]
	if q.Get("watch") != "true" && q.Get("watch") != "1" {
		answer(w, http.StatusOK, map[string]any{"kind": k.name + "List", "apiVersion": gvr.GroupVersion().String(), "metadata": map[string]any{"resourceVersion": strconv.FormatUint(at, 10)}, "items": items})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	out := json.NewEncoder(w)
	say := func(typ string, object any) bool {
		return out.Encode(map[string]any{"type": typ, "object": object}) == nil
	}
	initial := q.Get("sendInitialEvents") == "true"
	if from, err := strconv.ParseUint(q.Get("resourceVersion"), 10, 64); err == nil && from > 0 && !initial {
		at, items = from, nil
	}
	for _, i := range items {
		say("ADDED", i)
	}
	if initial {
		say("BOOKMARK", map[string]any{"kind": k.name, "apiVersion": gvr.GroupVersion().String(),
			"metadata": map[string]any{"resourceVersion": strconv.FormatUint(at, 10), "annotations": map[string]any{metav1.InitialEventsAnnotationKey: "true"}}})
	}
	var ends <-chan time.Time
	if s, err := strconv.Atoi(q.Get("timeoutSeconds")); err == nil && s > 0 {
		ends = time.After(time.Duration(s) * time.Second)
	}
	for {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		o.mu.Lock()
		more, log := o.more, o.log
		o.mu.Unlock()
		for _, e := range log {
			if e.version > at {
				if at = e.version; e.gvr == gvr && wanted(e.object) && !say(e.typ, e.object.Object) {
					return
				}
			}
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-more:
		case <-ends:
			return
		case <-r.Context().Done():
			return
		}
	}
}

// one reads or changes an object. A subresource is taken for the object itself.
func (o *Objects) one(r *http.Request, gvr schema.GroupVersionResource, namespace, name string) (map[string]any, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	was := o.objects[gvr][key(namespace, name)]
	if was == nil && r.Method != http.MethodPost {
		return nil, apierrors.NewNotFound(gvr.GroupResource(), name)
	}
	now := &unstructured.Unstructured{}
	switch r.Method {
	case http.MethodGet:
		return was.Object, nil
	case http.MethodDelete:
		now = was.DeepCopy()
	case http.MethodPost, http.MethodPut:
		if err := json.Unmarshal(body, &now.Object); err != nil {
			return nil, err
		}
		if was == nil {
			now.SetUID(uuid.NewUUID())
			now.SetCreationTimestamp(metav1.Now())
			if o.objects[gvr][key(namespace, now.GetName())] != nil {
				return nil, apierrors.NewAlreadyExists(gvr.GroupResource(), now.GetName())
			}
		}
	case http.MethodPatch:
		js, err := json.Marshal(was.Object)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json-patch+json") {
			patch, err := jsonpatch.DecodePatch(body)
			if err != nil {
				return nil, err
			}
			js, err = patch.Apply(js)
			if err != nil {
				return nil, err
			}
		} else if js, err = jsonpatch.MergePatch(js, body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(js, &now.Object); err != nil {
			return nil, err
		}
	default:
		return nil, apierrors.NewMethodNotSupported(gvr.GroupResource(), r.Method)
	}
	if r.URL.Query().Get("dryRun") == "All" {
		return now.Object, nil
	}
	typ := "MODIFIED"
	switch {
	case r.Method == http.MethodDelete:
		typ = "DELETED"
	case was == nil:
		typ = "ADDED"
	}
	o.put(gvr, typ, now)
	return now.Object, nil
}
