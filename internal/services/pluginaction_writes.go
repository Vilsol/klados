package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/dynamic"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

// What patch, apply and delete actions send (docs/PLUGIN_UI.md, 4.10.6): one
// call, which the API server holds to the object that the user saw.

// neverVersion is a resourceVersion that no object has: etcd's first write gives
// 2. A server-side apply with it can only create.
const neverVersion = "1"

// applyUpdate is the mode of an apply that replaces the whole object: a plugin's
// k8s.update. No template has it.
const applyUpdate = "update"

// lastApplied is what kubectl applied last. The next kubectl apply deletes the
// fields that only it has.
const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// writeTarget does what a patch, apply or delete action says.
func writeTarget(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	obj, err := c.write(ctx, s, c.Context)
	if err != nil {
		return ActionOutcome{}, c.explain(err)
	}
	return ActionOutcome{Data: obj}, nil
}

// write is the call itself, and what the API server answers of the object:
// nothing for a delete. dryRun is metav1.DryRunAll to change nothing.
func (c *checkedAction) write(ctx context.Context, s *PluginService, id string, dryRun ...string) (map[string]any, error) {
	conn, err := s.appService.ClusterManager().GetConnection(id)
	if err != nil {
		return nil, err
	}
	t := c.act.Target
	objects := dynamic.ResourceInterface(conn.Dynamic.Resource(c.kind()))
	if t.Namespace != "" {
		objects = conn.Dynamic.Resource(c.kind()).Namespace(t.Namespace)
	}
	manager := pluginManager(c.plugin)

	var out *unstructured.Unstructured
	switch e := c.act.Effect; {
	case e.Delete != nil:
		uid := k8stypes.UID(c.targetUID)
		policy := map[string]metav1.DeletionPropagation{
			"background": metav1.DeletePropagationBackground, "foreground": metav1.DeletePropagationForeground, "orphan": metav1.DeletePropagationOrphan,
		}[e.Delete.Propagation]
		return nil, objects.Delete(ctx, t.Name, metav1.DeleteOptions{DryRun: dryRun, PropagationPolicy: &policy, Preconditions: &metav1.Preconditions{UID: &uid}})
	case e.Patch != nil:
		kind, body := c.heldPatch()
		var b []byte
		if b, err = json.Marshal(body); err != nil {
			return nil, err
		}
		var sub []string
		if name := e.Patch.Subresource; name != "" && !(name == "status" && c.current["status"] != nil && statusInObject(ctx, conn, c.kind())) {
			sub = []string{name}
		}
		out, err = objects.Patch(ctx, t.Name, kind, b, metav1.PatchOptions{DryRun: dryRun, FieldManager: manager}, sub...)
	default:
		version := ""
		if c.creates && e.Apply.Mode == "serverSide" {
			version = neverVersion
		} else if c.exact {
			version = c.targetVersion
		}
		var b []byte
		if b, err = json.Marshal(withMetadata(e.Apply.Object, c.targetUID, version)); err != nil {
			return nil, err
		}
		if e.Apply.Mode == "serverSide" {
			out, err = objects.Patch(ctx, t.Name, k8stypes.ApplyPatchType, b, metav1.PatchOptions{DryRun: dryRun, FieldManager: manager})
			break
		}
		var obj unstructured.Unstructured
		switch err = obj.UnmarshalJSON(b); {
		case err != nil:
		case e.Apply.Mode == applyUpdate:
			out, err = objects.Update(ctx, &obj, metav1.UpdateOptions{DryRun: dryRun, FieldManager: manager})
		default:
			out, err = objects.Create(ctx, &obj, metav1.CreateOptions{DryRun: dryRun, FieldManager: manager})
		}
	}
	if err != nil {
		return nil, err
	}
	return out.Object, nil
}

// statusInObject tells whether the cluster has a kind without a status subresource,
// as Argo CD's Applications are: then its status is a field as any other, and only
// written with the object.
func statusInObject(ctx context.Context, conn *cluster.Connection, gvr schema.GroupVersionResource) bool {
	path := "/apis/" + gvr.Group + "/" + gvr.Version
	if gvr.Group == "" {
		path = "/api/" + gvr.Version
	}
	var served metav1.APIResourceList
	body, err := conn.Clientset.Discovery().RESTClient().Get().AbsPath(path).DoRaw(ctx)
	if err != nil || json.Unmarshal(body, &served) != nil {
		return false
	}
	has := func(name string) bool {
		return slices.ContainsFunc(served.APIResources, func(r metav1.APIResource) bool { return r.Name == name })
	}
	return has(gvr.Resource) && !has(gvr.Resource+"/status")
}

// heldPatch is the patch with what it must find: the UID that the user saw, and
// the version where the action asks for it or a preview showed the object.
func (c *checkedAction) heldPatch() (k8stypes.PatchType, any) {
	p := c.act.Effect.Patch
	if p.Type == "json" {
		ops := []any{map[string]any{"op": "test", "path": "/metadata/uid", "value": c.targetUID}}
		if p.IfUnchanged || c.exact {
			ops = append(ops, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": c.targetVersion})
		}
		return k8stypes.JSONPatchType, append(ops, p.Body.([]any)...)
	}
	version := ""
	// The status of a custom resource is written without a look at the UID in the
	// body. The version, which no two objects share, stands for it.
	if p.IfUnchanged || p.Subresource != "" || c.exact {
		version = c.targetVersion
	}
	return k8stypes.MergePatchType, withMetadata(p.Body.(map[string]any), c.targetUID, version)
}

// withMetadata is obj with that UID and version, where given.
func withMetadata(obj map[string]any, uid, version string) map[string]any {
	out, m := make(map[string]any, len(obj)+1), map[string]any{}
	maps.Copy(out, obj)
	if old, ok := obj["metadata"].(map[string]any); ok {
		maps.Copy(m, old)
	}
	if uid != "" {
		m["uid"] = uid
	}
	if version != "" {
		m["resourceVersion"] = version
	}
	out["metadata"] = m
	return out
}

// limits says why klados does not send what a plugin asks for, a template's
// action and its code's host call alike.
func limits(c *checkedAction) error {
	switch a := c.act.Effect.Apply; {
	case c.act.Effect.Patch != nil:
		return patchLimits(c)
	case a != nil && a.Mode == applyUpdate:
		return updateLimits(c)
	case a != nil:
		return applyLimits(c)
	}
	return nil
}

// updateLimits are those of the merge patch that does the same: what stays as it
// is may be sent back.
func updateLimits(c *checkedAction) error {
	before, errBefore := json.Marshal(c.current)
	after, errAfter := json.Marshal(c.act.Effect.Apply.Object)
	diff, err := jsonpatch.CreateMergePatch(before, after)
	var body map[string]any
	if err = cmp.Or(errBefore, errAfter, err); err == nil {
		err = utiljson.Unmarshal(diff, &body)
	}
	if err != nil {
		return c.misfit()
	}
	patch := *c
	patch.act = &ui.ResolvedAction{Action: c.act.Action, Effect: ui.Effect{Patch: &ui.PatchEffect{Type: "merge", Body: body}}}
	return patchLimits(&patch)
}

// kept is obj with what an update of current may leave out: the API server keeps
// it, or sets it by itself. The version holds the update to what current is. What
// else is missing the update removes.
func kept(obj, current map[string]any) map[string]any {
	out := withMetadata(obj, "", "")
	m, was := out["metadata"].(map[string]any), current["metadata"].(map[string]any)
	for k, v := range was {
		if m[k] == nil && !slices.Contains([]string{"labels", "annotations", "finalizers", "ownerReferences"}, k) {
			m[k] = v
		}
	}
	if status, ok := current["status"]; ok && out["status"] == nil {
		out["status"] = status
	}
	return out
}

// patchLimits says why klados does not send a patch, or the undo of one.
func patchLimits(c *checkedAction) error {
	p := c.act.Effect.Patch
	hidden := [][]string{{"metadata", "managedFields"}, {"metadata", "annotations", lastApplied}}
	for _, f := range ui.Blanked(c.act.Target.GVR) {
		hidden = append(hidden, []string{f})
	}
	bodies := []any{p.Body}
	if p.Undo != nil {
		bodies = append(bodies, p.Undo)
	}
	for _, body := range bodies {
		paths, reads, err := patchPaths(p.Type, body)
		if err != nil {
			return err
		}
		for _, path := range paths {
			if !ui.Patchable(p.Subresource, path) {
				return refusal(RefusedPermission, "a plugin's action may not change %s%s", pathName(path), map[string]string{"": "", "status": " through the status", "scale": " through the scale"}[p.Subresource])
			}
		}
		if writesBlank(c.act.Target.GVR, p.Type, body) {
			return errBlank
		}
		// It could copy what the plugin may not read to where it may, or guess it.
		if len(reads) > 0 && (c.secret() || !c.allowed(c.act.Target.GVR, "get")) || overlap(reads, hidden) {
			return refusal(RefusedPermission, "a plugin's action may not copy, move or test what the plugin may not read")
		}
	}
	if p.Subresource == "scale" {
		// It is another object, which has the replicas alone.
		return nil
	}
	after, err := applied(c.current, p.Type, p.Body)
	if err != nil {
		return c.misfit()
	}
	// However it came to be there: copied, or in a map that replaces another.
	if now := lastAppliedOf(after); now != (absent{}) && now != lastAppliedOf(c.current) {
		return errLastApplied
	}
	return nil
}

func (c *checkedAction) misfit() error {
	return refusal(RefusedChanged, "%s is not as the action expects it; nothing was done", called(c.act.Target.Name))
}

func lastAppliedOf(obj map[string]any) any {
	return valueAt(obj, []string{"metadata", "annotations", lastApplied})
}

// overlap: one of the paths is at, above or below one of the others.
func overlap(paths, others [][]string) bool {
	return slices.ContainsFunc(paths, func(a []string) bool {
		return slices.ContainsFunc(others, func(b []string) bool {
			n := min(len(a), len(b))
			return slices.Equal(a[:n], b[:n])
		})
	})
}

// applied is obj after a patch, as the API server computes it.
func applied(obj map[string]any, kind string, body any) (map[string]any, error) {
	doc, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	patch, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if kind == "json" {
		var ops jsonpatch.Patch
		if ops, err = jsonpatch.DecodePatch(patch); err == nil {
			doc, err = ops.Apply(doc)
		}
	} else {
		doc, err = jsonpatch.MergePatch(doc, patch)
	}
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = utiljson.Unmarshal(doc, &out)
	return out, err
}

var (
	errBlank       = refusal(RefusedPermission, "the action would empty a value that klados hides from plugins")
	errLastApplied = refusal(RefusedPermission, "a plugin's action may not change what kubectl applied last")
)

// kind is the target's, as checkVerbs let it through. What klados decides by a
// kind it decides by this, not by how the template wrote it.
func (c *checkedAction) kind() schema.GroupVersionResource {
	gvr, _ := resource.ParseGVR(c.act.Target.GVR)
	return gvr
}

func (c *checkedAction) secret() bool {
	return c.kind().GroupResource() == schema.GroupResource{Resource: "secrets"}
}

// writesBlank: the body has an empty value where a template reads nothing else.
// An action that copies the object it sees would wipe the real one.
func writesBlank(gvr, kind string, body any) bool {
	fields := ui.Blanked(gvr)
	empty := func(v any) bool {
		m, _ := v.(map[string]any)
		return v == "" || slices.Contains(slices.Collect(maps.Values(m)), any(""))
	}
	if kind == "merge" {
		m, _ := body.(map[string]any)
		return slices.ContainsFunc(fields, func(f string) bool { return empty(m[f]) })
	}
	ops, _ := body.([]any)
	return slices.ContainsFunc(ops, func(op any) bool {
		m, _ := op.(map[string]any)
		path, _ := m["path"].(string)
		top := append(pointer(path), "")[0]
		return slices.Contains(fields, top) && empty(m["value"])
	})
}

// patchPaths lists what a patch's body changes, and what it reads: what an
// operation copies, or tells by a test.
func patchPaths(kind string, body any) (paths, reads [][]string, err error) {
	if kind == "merge" {
		m, ok := body.(map[string]any)
		if !ok {
			return nil, nil, refusal(RefusedEvaluation, "the patch is not an object")
		}
		return mergePaths(m, nil), nil, nil
	}
	ops, ok := body.([]any)
	if !ok {
		return nil, nil, refusal(RefusedEvaluation, "the JSON patch is not a list")
	}
	for i, op := range ops {
		op, _ := op.(map[string]any)
		name, _ := op["op"].(string)
		pointers := []string{"path"}
		switch name {
		case "add", "remove", "replace", "test":
		case "copy", "move":
			pointers = append(pointers, "from")
		default:
			return nil, nil, refusal(RefusedEvaluation, "operation %d of the JSON patch is none", i+1)
		}
		for _, key := range pointers {
			p, _ := op[key].(string)
			// API servers take a pointer without its slash for another one.
			if !strings.HasPrefix(p, "/") {
				return nil, nil, refusal(RefusedEvaluation, "operation %d of the JSON patch has no %s that starts with a slash", i+1, key)
			}
			if key == "from" || name == "test" {
				reads = append(reads, pointer(p))
			}
			if name != "test" && (key == "path" || name == "move") {
				paths = append(paths, pointer(p))
			}
		}
	}
	return paths, reads, nil
}

func pointer(p string) []string {
	segments := strings.Split(p, "/")[1:]
	for i, s := range segments {
		segments[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	return segments
}

func mergePaths(m map[string]any, at []string) (paths [][]string) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		path := append(slices.Clone(at), k)
		sub, ok := m[k].(map[string]any)
		switch {
		case ok && len(sub) > 0:
			paths = append(paths, mergePaths(sub, path)...)
		case ok && len(path) == 1 && k == "metadata":
			// Every object has one: this changes nothing.
		default:
			paths = append(paths, path)
		}
	}
	return paths
}

var (
	plainSegment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	indexSegment = regexp.MustCompile(`^[0-9]+$`)
)

// pathName writes a path as a user knows it: spec.containers[0].image,
// metadata.annotations["a.b/c"].
func pathName(path []string) string {
	var b strings.Builder
	for i, s := range path {
		switch {
		case plainSegment.MatchString(s):
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s)
		case i > 0 && indexSegment.MatchString(s):
			b.WriteString("[" + s + "]")
		default:
			b.WriteString("[" + strconv.Quote(s) + "]")
		}
	}
	if b.Len() == 0 {
		return "the whole object"
	}
	return b.String()
}

// applyLimits says why klados does not apply an object. Its kind and name are
// those of the target (ui.Expr.CheckObject, ui.ResolveAction).
func applyLimits(c *checkedAction) error {
	obj := c.act.Effect.Apply.Object
	m, _ := obj["metadata"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(m)) {
		switch k {
		case "name", "namespace", "labels", "annotations":
		default:
			return refusal(RefusedPermission, "a plugin's action may not set metadata.%s", k)
		}
	}
	if lastAppliedOf(obj) != (absent{}) {
		return errLastApplied
	}
	if _, ok := obj["status"]; ok {
		return refusal(RefusedPermission, "a plugin's action may not set status")
	}
	if writesBlank(c.act.Target.GVR, "merge", obj) {
		return errBlank
	}
	if _, ok := obj["items"]; ok && strings.HasSuffix(fmt.Sprint(obj["kind"]), "List") {
		return refusal(RefusedPermission, "a plugin's action applies one object, not a list")
	}
	return nil
}

// writeError is what the user reads of a write that the cluster refused.
type writeError struct {
	msg string
	err error
}

func (e *writeError) Error() string { return e.msg }
func (e *writeError) Unwrap() error { return e.err }

var webhookDenial = regexp.MustCompile(`(?s)^admission webhook "([^"]*)" denied the request:? ?(.*)$`)

// explain says in the user's words what the API server answered, with none of
// the values that were sent: nor, for a Secret, what a policy said of it. What
// means that the object was not the one the user saw is a refusal: nothing was
// done.
func (c *checkedAction) explain(err error) error {
	st, ok := errors.AsType[*apierrors.StatusError](err)
	if _, down := cluster.Unavailable(err); !ok || down {
		return err
	}
	t, status := c.act.Target, st.ErrStatus
	secret, kind := c.secret() || len(c.secrets()) > 0, c.kind().Resource
	// place is a field of the object, whose name may be what the user typed.
	place := func(field string) string {
		if field == "" || secret && c.quotes(field) {
			return "the object"
		}
		return called(strings.TrimPrefix(field, "."))
	}
	say := func(format string, args ...any) error {
		return &writeError{msg: fmt.Sprintf(format, args...), err: err}
	}
	// told is what the cluster said, where that cannot hold a secret.
	told := func(msg string) string {
		if msg = plainLine(msg, 500); secret || msg == "" {
			return ""
		}
		return ": " + msg
	}
	patch := c.act.Effect.Patch
	causes := func(of metav1.CauseType) (out []metav1.StatusCause) {
		if status.Details != nil {
			for _, x := range status.Details.Causes {
				if x.Type == of || of == "" {
					out = append(out, x)
				}
			}
		}
		return out
	}
	conflict := apierrors.IsConflict(err)
	replaced := conflict && (strings.Contains(status.Message, "uid mismatch") || strings.Contains(status.Message, "UID in precondition")) ||
		slices.ContainsFunc(causes(""), func(x metav1.StatusCause) bool { return x.Field == "metadata.uid" })

	switch conflicts := causes(metav1.CauseTypeFieldManagerConflict); {
	case timedOut(err):
		return say("the cluster did not answer in time")
	case lost(err):
		return say("the cluster failed at it%s", told(status.Message))
	case len(conflicts) > 0:
		var list []string
		for _, x := range conflicts[:min(len(conflicts), 10)] {
			_, by, _ := strings.Cut(x.Message, "conflict with ")
			by, _ = strconv.QuotedPrefix(by)
			list = append(list, place(x.Field)+" ("+called(strings.Trim(by, `"`))+")")
		}
		return say("others manage what this would change, and klados does not take it from them: %s", strings.Join(list, ", "))
	case apierrors.IsAlreadyExists(err), conflict && c.creates:
		return refusal(RefusedObject, "%s exists by now; nothing was done", called(t.Name))
	case replaced:
		return sameNameRefusal(t.Name)
	case conflict && strings.Contains(status.Message, "has been modified"):
		return refusal(RefusedChanged, "%s was changed just now; nothing was done", called(t.Name))
	case status.Code == http.StatusUnprocessableEntity && patch != nil && patch.Type == "json" && len(causes("")) == 0:
		// Which operation did not fit, the object's identity or one of the
		// plugin's, the API server does not say.
		return c.misfit()
	case apierrors.IsNotFound(err) && status.Details != nil && status.Details.Kind == "namespaces":
		return say("the namespace %s does not exist", called(t.Namespace))
	case apierrors.IsNotFound(err) && !c.creates && (patch == nil || patch.Subresource == "" || !strings.Contains(status.Message, "could not find the requested resource")):
		return refusal(RefusedObject, "%s does not exist any more", called(t.Name))
	case apierrors.IsNotFound(err), apierrors.IsMethodNotSupported(err):
		return say("the cluster does not offer this for %s", kind)
	case apierrors.IsUnauthorized(err):
		return refusal(RefusedPermission, "the cluster does not accept your credentials any more")
	case apierrors.IsTooManyRequests(err):
		return say("the cluster has too much to do; try again in a while")
	case apierrors.IsRequestEntityTooLargeError(err):
		return say("the object would be larger than the cluster takes")
	}
	if m := webhookDenial.FindStringSubmatch(status.Message); m != nil {
		return say("a policy of the cluster (%s) does not allow it%s", plainLine(m[1], 200), told(m[2]))
	}
	switch _, why, _ := strings.Cut(status.Message, " is forbidden: "); {
	case apierrors.IsForbidden(err) && strings.HasPrefix(why, "exceeded quota"):
		return say("the namespace's quota does not allow it: %s", plainLine(strings.TrimPrefix(why, "exceeded quota: "), 500))
	case apierrors.IsForbidden(err) && (why == "" || strings.HasPrefix(why, "User ")):
		return refusal(RefusedPermission, "the cluster does not let you do this to %s%s", kind, inNamespace(t.Namespace))
	case apierrors.IsForbidden(err):
		return say("the cluster does not allow it%s", told(why))
	case apierrors.IsInvalid(err):
		var list []string
		all := causes("")
		for _, x := range all[:min(len(all), 10)] {
			line := place(x.Field)
			if why := withoutValue(x); why != "" && !secret {
				line += ": " + why
			}
			list = append(list, plainLine(line, 300))
		}
		return say("the cluster does not accept %s", orWords(strings.Join(list, "; "), "it"))
	}
	return say("the cluster refused it%s", told(status.Message))
}

func inNamespace(ns string) string {
	if ns == "" {
		return ""
	}
	return " in the namespace " + called(ns)
}

var plainName = regexp.MustCompile(`^[\w.:/\[\]$-]+$`)

// called is a name, or a field's path, for a sentence of klados' own: quoted
// when it could be read as a part of the sentence.
func called(name string) string {
	if plainName.MatchString(name) {
		return plainLine(name, 253)
	}
	return strconv.Quote(plainLine(name, 253))
}

// beforeWrite matches the server errors after which nothing was written: the
// webhooks are asked before.
var beforeWrite = regexp.MustCompile(`^(admission webhook "[^"]*" denied the request|Internal error occurred: failed calling webhook )`)

// lost: the API server, or a proxy before it, failed at a write, which may have
// been done all the same.
func lost(err error) bool {
	s, ok := errors.AsType[*apierrors.StatusError](err)
	return ok && s.ErrStatus.Code >= http.StatusInternalServerError && !beforeWrite.MatchString(s.ErrStatus.Message)
}

var bareValue = regexp.MustCompile(`^[\w.+-]+: `)

// withoutValue is why a field is not accepted, without the value it was given;
// "" when the two cannot be told apart.
func withoutValue(x metav1.StatusCause) string {
	_, rest, _ := strings.Cut(x.Message, ": ")
	switch field.ErrorType(x.Type) {
	case field.ErrorTypeRequired, field.ErrorTypeForbidden, field.ErrorTypeTooLong:
		return orWords(rest, "is required")
	case field.ErrorTypeInvalid, field.ErrorTypeNotSupported, field.ErrorTypeTooMany, field.ErrorTypeTypeInvalid:
	default:
		return ""
	}
	if quoted, err := strconv.QuotedPrefix(rest); err == nil {
		// A schema's message ends with the value again.
		why, _ := strings.CutPrefix(rest[len(quoted):], ": ")
		return strings.TrimSuffix(strings.ReplaceAll(why, quoted, ""), ": ")
	}
	if v := bareValue.FindString(rest); v != "" {
		return rest[len(v):]
	}
	return ""
}
