package services

import (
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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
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
	manager := "klados-plugin-" + c.plugin
	manager = manager[:min(len(manager), validation.FieldManagerMaxLength)]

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
		if e.Patch.Subresource != "" {
			sub = []string{e.Patch.Subresource}
		}
		out, err = objects.Patch(ctx, t.Name, kind, b, metav1.PatchOptions{DryRun: dryRun, FieldManager: manager}, sub...)
	default:
		version := ""
		if c.creates && e.Apply.Mode == "serverSide" {
			version = neverVersion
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
		if err = obj.UnmarshalJSON(b); err == nil {
			out, err = objects.Create(ctx, &obj, metav1.CreateOptions{DryRun: dryRun, FieldManager: manager})
		}
	}
	if err != nil {
		return nil, err
	}
	return out.Object, nil
}

// heldPatch is the patch with what it must find: the UID that the user saw, and
// the version where the action asks for it.
func (c *checkedAction) heldPatch() (k8stypes.PatchType, any) {
	p := c.act.Effect.Patch
	if p.Type == "json" {
		ops := []any{map[string]any{"op": "test", "path": "/metadata/uid", "value": c.targetUID}}
		if p.IfUnchanged {
			ops = append(ops, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": c.targetVersion})
		}
		return k8stypes.JSONPatchType, append(ops, p.Body.([]any)...)
	}
	version := ""
	// The status of a custom resource is written without a look at the UID in the
	// body. The version, which no two objects share, stands for it.
	if p.IfUnchanged || p.Subresource != "" {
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

// patchLimits says why klados does not send a patch, or the undo of one.
func patchLimits(c *checkedAction) error {
	p := c.act.Effect.Patch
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
			if !patchable(p.Subresource, path) {
				return refusal(RefusedPermission, "a plugin's action may not change %s%s", pathName(path), map[string]string{"": "", "status": " through the status", "scale": " through the scale"}[p.Subresource])
			}
		}
		if writesBlank(c.act.Target.GVR, p.Type, body) {
			return errBlank
		}
		// It could copy what the plugin may not read to where it may, or guess it.
		if reads && (c.secret() || !c.allowed(c.act.Target.GVR, "get")) {
			return refusal(RefusedPermission, "a plugin's action may not copy, move or test what the plugin may not read")
		}
	}
	return nil
}

var errBlank = refusal(RefusedPermission, "the action would empty a value that klados hides from plugins")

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

// patchable: a plugin writes labels, annotations and what the kind is about.
// The rest of the metadata decides who owns an object and whether it can be
// deleted, and a status is only changed by an action that says so.
func patchable(subresource string, path []string) bool {
	top := ""
	if len(path) > 0 {
		top = path[0]
	}
	switch subresource {
	case "status":
		return top == "status"
	case "scale":
		return slices.Equal(path, []string{"spec", "replicas"})
	}
	switch top {
	case "", "status", "apiVersion", "kind":
		return false
	case "metadata":
		return len(path) > 1 && (path[1] == "labels" || path[1] == "annotations")
	}
	return true
}

// patchPaths lists what a patch's body changes. reads: it has an operation that
// tells, or copies, what is there.
func patchPaths(kind string, body any) (paths [][]string, reads bool, err error) {
	if kind == "merge" {
		m, ok := body.(map[string]any)
		if !ok {
			return nil, false, refusal(RefusedEvaluation, "the patch is not an object")
		}
		return mergePaths(m, nil), false, nil
	}
	ops, ok := body.([]any)
	if !ok {
		return nil, false, refusal(RefusedEvaluation, "the JSON patch is not a list")
	}
	for i, op := range ops {
		op, _ := op.(map[string]any)
		name, _ := op["op"].(string)
		var changes []string
		switch name {
		case "add", "remove", "replace", "copy":
			changes = []string{"path"}
		case "move":
			changes = []string{"path", "from"}
		case "test":
		default:
			return nil, false, refusal(RefusedEvaluation, "operation %d of the JSON patch is none", i+1)
		}
		reads = reads || name == "copy" || name == "move" || name == "test"
		for _, key := range changes {
			p, _ := op[key].(string)
			// API servers take a pointer without its slash for another one.
			if !strings.HasPrefix(p, "/") {
				return nil, false, refusal(RefusedEvaluation, "operation %d of the JSON patch has no %s that starts with a slash", i+1, key)
			}
			paths = append(paths, pointer(p))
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
	secret, kind := c.secret(), c.kind().Resource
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
	// A JSON patch one of whose operations does not fit the object.
	misfit := status.Code == http.StatusUnprocessableEntity && patch != nil && patch.Type == "json" && len(causes("")) == 0
	replaced := conflict && strings.Contains(strings.ToLower(status.Message), "uid") || misfit && strings.Contains(status.Message, "/metadata/uid") ||
		slices.ContainsFunc(causes(""), func(x metav1.StatusCause) bool { return x.Field == "metadata.uid" })

	switch conflicts := causes(metav1.CauseTypeFieldManagerConflict); {
	case timedOut(err):
		return say("the cluster did not answer in time")
	case len(conflicts) > 0:
		var list []string
		for _, x := range conflicts[:min(len(conflicts), 10)] {
			_, by, _ := strings.Cut(x.Message, "conflict with ")
			by, _ = strconv.QuotedPrefix(by)
			list = append(list, plainLine(strings.TrimPrefix(x.Field, ".")+" ("+strings.Trim(by, `"`)+")", 200))
		}
		return say("others manage what this would change, and klados does not take it from them: %s", strings.Join(list, ", "))
	case apierrors.IsAlreadyExists(err), conflict && c.creates:
		return refusal(RefusedObject, "%s exists by now; nothing was done", t.Name)
	case replaced:
		return sameNameRefusal(t.Name)
	case conflict && strings.Contains(status.Message, "has been modified"), misfit && strings.Contains(status.Message, "/metadata/resourceVersion"):
		return refusal(RefusedChanged, "%s was changed just now; nothing was done", t.Name)
	case misfit:
		return refusal(RefusedChanged, "%s is not as the action expects it; nothing was done", t.Name)
	case apierrors.IsNotFound(err) && status.Details != nil && status.Details.Kind == "namespaces":
		return say("the namespace %s does not exist", t.Namespace)
	case apierrors.IsNotFound(err) && !c.creates && (patch == nil || patch.Subresource == "" || !strings.Contains(status.Message, "could not find the requested resource")):
		return refusal(RefusedObject, "%s does not exist any more", t.Name)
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
			line := orWords(x.Field, "the object")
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
	return " in the namespace " + ns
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
