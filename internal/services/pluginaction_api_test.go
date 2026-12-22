package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// objectAPI is an API server that holds the objects a test puts in it, and
// changes them as Kubernetes does: it knows the patches, dry runs, creates and
// deletes that the actions of a plugin send, and what holds them to an object.
type objectAPI struct {
	mu      sync.Mutex
	objects map[string]map[string]any
	forbid  bool
	// calls are all but those klados makes by itself, writes those of them
	// that are none to read; changed has the uid of every object a write was
	// done to, and "new" for one it made.
	calls, writes, changed []string
	// sent are the writes, dry runs included.
	sent []sentWrite
	// onWrite, when set, is called before a write is answered.
	onWrite func()
	// answer, when set, may answer a write instead: with a Status.
	answer func(w sentWrite) map[string]any
	// owned are the fields of others, for a server-side apply: the top-level
	// field, and its manager.
	owned   map[string]string
	version int
}

type sentWrite struct {
	method, path, manager string
	dryRun, force         bool
	kind                  k8stypes.PatchType
	body                  any
}

func (w sentWrite) json() string {
	b, _ := json.Marshal(w.body)
	return string(b)
}

func (a *objectAPI) put(path string, obj map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if obj == nil {
		delete(a.objects, path)
		return
	}
	a.objects[path] = obj
}

func (a *objectAPI) get(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.objects[path]
}

func (a *objectAPI) allSent() []sentWrite {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.sent)
}

func apiStatus(code int, reason, message string, causes ...any) map[string]any {
	return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "code": code, "message": message, "details": map[string]any{"causes": causes}}
}

func (a *objectAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := func(code int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	if r.URL.Path != "/version" && !strings.Contains(r.URL.Path, "authorization.k8s.io/v1/self") {
		a.calls = append(a.calls, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet {
			a.writes = append(a.writes, r.Method+" "+r.URL.Path)
			if a.onWrite != nil {
				a.onWrite()
			}
		}
	}
	obj, ok := a.objects[r.URL.Path]
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case ok && a.forbid:
		reply(403, apiStatus(403, "Forbidden", ""))
	case r.Method != http.MethodGet:
		got, status := a.write(r)
		if status != nil {
			// As the API server does: client-go sends a request again that has it.
			if d, _ := status["details"].(map[string]any); d["retryAfterSeconds"] != nil {
				w.Header().Set("Retry-After", fmt.Sprint(d["retryAfterSeconds"]))
			}
			reply(status["code"].(int), status)
			return
		}
		reply(200, got)
	case ok:
		reply(200, obj)
	default:
		reply(404, apiStatus(404, "NotFound", "not found"))
	}
}

// write does a write, unless it is a dry run, and answers with the object.
func (a *objectAPI) write(r *http.Request) (answer, status map[string]any) {
	q := r.URL.Query()
	w := sentWrite{method: r.Method, path: r.URL.Path, manager: q.Get("fieldManager"), dryRun: q.Get("dryRun") == "All", force: q.Get("force") == "true", kind: k8stypes.PatchType(r.Header.Get("Content-Type"))}
	_ = json.NewDecoder(r.Body).Decode(&w.body)
	m, _ := w.body.(map[string]any)
	if d, ok := m["dryRun"].([]any); ok && r.Method == http.MethodDelete {
		w.dryRun = slices.Contains(d, any("All"))
	}
	a.sent = append(a.sent, w)
	if a.answer != nil {
		if s := a.answer(w); s != nil {
			return nil, s
		}
	}
	key, sub := w.path, ""
	for _, s := range []string{"/status", "/scale"} {
		if k, ok := strings.CutSuffix(key, s); ok {
			key, sub = k, s[1:]
		}
	}
	if w.method == http.MethodPost {
		key += "/" + meta(m, "name")
	}
	name := key[strings.LastIndex(key, "/")+1:]
	old := a.objects[key]
	uid, version := meta(m, "uid"), meta(m, "resourceVersion")
	modified := apiStatus(409, "Conflict", "the object has been modified; please apply your changes to the latest version and try again")

	var next map[string]any
	switch apply := w.kind == k8stypes.ApplyPatchType; {
	case w.method == http.MethodPost && old != nil:
		return nil, apiStatus(409, "AlreadyExists", name+" already exists")
	case w.method == http.MethodPost, apply && old == nil:
		if uid != "" {
			return nil, apiStatus(409, "Conflict", "uid mismatch: the provided object specified uid "+uid+", and no existing object was found")
		}
		next = runtime.DeepCopyJSON(m)
	case old == nil:
		return nil, apiStatus(404, "NotFound", name+" not found")
	case w.method == http.MethodDelete:
		p, _ := m["preconditions"].(map[string]any)
		if want, _ := p["uid"].(string); want != "" && want != meta(old, "uid") {
			return nil, apiStatus(409, "Conflict", "Precondition failed: UID in precondition: "+want+", UID in object meta: "+meta(old, "uid"))
		}
	case w.kind == k8stypes.JSONPatchType:
		ops, _ := w.body.([]any)
		out, err := patchJSON(old, ops)
		if err != nil {
			return nil, apiStatus(422, "", err.Error())
		}
		next = out
	default:
		if version != "" && version != meta(old, "resourceVersion") {
			return nil, modified
		}
		// A status is written with the old metadata, whatever the body says.
		if uid != "" && uid != meta(old, "uid") && sub != "status" {
			return nil, apiStatus(422, "Invalid", name+" is invalid: metadata.uid: Invalid value: field is immutable",
				map[string]any{"reason": "FieldValueInvalid", "message": "Invalid value: " + strconv.Quote(uid) + ": field is immutable", "field": "metadata.uid"})
		}
		if apply && !w.force {
			var causes []any
			for _, f := range slices.Sorted(maps.Keys(a.owned)) {
				if _, ok := m[f]; ok {
					causes = append(causes, map[string]any{"reason": "FieldManagerConflict", "message": fmt.Sprintf("conflict with %q using v1", a.owned[f]), "field": "." + f})
				}
			}
			if causes != nil {
				return nil, apiStatus(409, "Conflict", "Apply failed", causes...)
			}
		}
		next = mergeJSON(old, m)
	}

	if w.dryRun {
		if next == nil {
			return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"}, nil
		}
		return next, nil
	}
	what := "new"
	if old != nil {
		what = meta(old, "uid")
	}
	a.changed = append(a.changed, what)
	if next == nil {
		delete(a.objects, key)
		return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"}, nil
	}
	a.version++
	md := next["metadata"].(map[string]any)
	md["resourceVersion"] = strconv.Itoa(100 + a.version)
	if old == nil {
		md["uid"] = "made-" + strconv.Itoa(a.version)
	}
	a.objects[key] = next
	return next, nil
}

func mergeJSON(old, patch map[string]any) map[string]any {
	out := maps.Clone(old)
	if out == nil {
		out = map[string]any{}
	}
	for k, v := range patch {
		m, isMap := v.(map[string]any)
		switch {
		case v == nil:
			delete(out, k)
		case isMap:
			was, _ := out[k].(map[string]any)
			out[k] = mergeJSON(was, m)
		default:
			out[k] = v
		}
	}
	return out
}

// patchJSON knows add, replace, remove and test on objects, and add at a
// list's end.
func patchJSON(old map[string]any, ops []any) (map[string]any, error) {
	b, _ := json.Marshal(old)
	var doc map[string]any
	_ = json.Unmarshal(b, &doc)
	for _, op := range ops {
		op := op.(map[string]any)
		path, _ := op["path"].(string)
		at := strings.Split(path, "/")[1:]
		for i, s := range at {
			at[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(s)
		}
		parent, list := doc, []any(nil)
		for i, s := range at[:len(at)-1] {
			next, ok := parent[s].(map[string]any)
			if list, _ = parent[s].([]any); !ok && (list == nil || i != len(at)-2) {
				return nil, errors.New("doc is missing path: " + path)
			}
			if ok {
				parent = next
			}
		}
		key := at[len(at)-1]
		switch {
		case op["op"] == "test":
			if fmt.Sprint(parent[key]) != fmt.Sprint(op["value"]) {
				return nil, fmt.Errorf("testing value %s failed: test failed", path)
			}
		case op["op"] == "add" && list != nil && key == "-":
			parent[at[len(at)-2]] = append(list, op["value"])
		case op["op"] == "remove":
			delete(parent, key)
		default:
			parent[key] = op["value"]
		}
	}
	return doc, nil
}
