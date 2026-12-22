package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/validation/path"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

// k8sAPI keeps a missing engine a nil interface, so the host API leaves the
// k8s methods out instead of calling a nil engine.
func (s *PluginService) k8sAPI(name string) plugin.K8sAPI {
	if s.resourceSvc.Engine() == nil {
		return nil
	}
	return pluginEngine{s.resourceSvc.Engine(), s, name}
}

// pluginEngine is the engine for guest calls. A read is refused at once
// while its cluster is down: a guest runs one call at a time, for every
// cluster. A write may be a step of a command and waits, within the time the
// host gives the command; the host has checked that the cluster is writable,
// and the gate asks again after the wait. Every write names itself, and has the
// plugin as its field manager.
type pluginEngine struct {
	*resource.ResourceEngine
	svc  *PluginService
	name string
}

func (e pluginEngine) ListRaw(ctx context.Context, contextName, gvr, namespace string) ([]map[string]any, error) {
	return e.ResourceEngine.ListRaw(cluster.FailFast(ctx), contextName, gvr, namespace)
}

func (e pluginEngine) GetRaw(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error) {
	return e.ResourceEngine.GetRaw(cluster.FailFast(ctx), contextName, gvr, namespace, name)
}

func (e pluginEngine) Create(ctx context.Context, contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	objects, err := e.objects(contextName, gvr, namespace)
	if err != nil {
		return nil, err
	}
	created, err := objects.Create(e.svc.appService.writing(ctx, contextName, "k8s.create"), &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{FieldManager: pluginManager(e.name)})
	if err != nil {
		return nil, plainRefusal(fmt.Errorf("creating %s: %w", gvr, err))
	}
	return created.Object, nil
}

func (e pluginEngine) Update(ctx context.Context, contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	u := &unstructured.Unstructured{Object: obj}
	objects, err := e.objects(contextName, gvr, namespace, u.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := objects.Update(e.svc.appService.writing(ctx, contextName, "k8s.update"), u, metav1.UpdateOptions{FieldManager: pluginManager(e.name)})
	if err != nil {
		return nil, plainRefusal(fmt.Errorf("updating %s/%s: %w", gvr, u.GetName(), err))
	}
	return updated.Object, nil
}

func (e pluginEngine) Delete(ctx context.Context, contextName, gvr, namespace, name, uid string) error {
	objects, err := e.objects(contextName, gvr, namespace, name)
	if err != nil {
		return err
	}
	opts := metav1.DeleteOptions{PropagationPolicy: new(metav1.DeletePropagationBackground)}
	if uid != "" {
		opts.Preconditions = &metav1.Preconditions{UID: new(k8stypes.UID(uid))}
	}
	return plainRefusal(objects.Delete(e.svc.appService.writing(ctx, contextName, "k8s.delete"), name, opts))
}

// Patch sends what a template's patch may send, the same way (patchLimits,
// checkedAction.write): held to the object as it is read just before.
func (e pluginEngine) Patch(ctx context.Context, contextName string, p plugin.PatchRequest) (map[string]any, error) {
	if p.Type != "merge" && p.Type != "json" || !slices.Contains([]string{"", "status", "scale"}, p.Subresource) {
		return nil, refusal(RefusedInvalid, "k8s.patch takes the types merge and json, and the subresources status and scale")
	}
	if _, err := e.objects(contextName, p.GVR, p.Namespace, p.Name); err != nil {
		return nil, err
	}
	c := &checkedAction{plugin: e.name, allowed: p.Allows, act: &ui.ResolvedAction{
		Action: &ui.Action{Kind: "patch", Target: &ui.Ref{GVR: p.GVR, Namespace: p.Namespace, Name: p.Name}},
		Effect: ui.Effect{Patch: &ui.PatchEffect{Body: p.Body, Type: p.Type, Subresource: p.Subresource}},
	}}
	obj, err := e.GetRaw(ctx, contextName, p.GVR, p.Namespace, p.Name)
	if err != nil {
		return nil, objectError(err, p.Name)
	}
	c.found(obj)
	switch {
	case p.UID != "" && c.targetUID != p.UID:
		return nil, sameNameRefusal(p.Name)
	case c.targetUID == "":
		return nil, refusal(RefusedUnsupported, "klados cannot tell %s from another object of its name", called(p.Name))
	}
	if err := patchLimits(c); err != nil {
		return nil, err
	}
	out, err := c.write(e.svc.appService.writing(ctx, contextName, "k8s.patch"), e.svc, contextName)
	switch {
	case err != nil:
		return nil, c.explain(plainRefusal(err))
	case !p.Allows(p.GVR, "get"):
		return nil, nil
	}
	return out, nil
}

// objects are where a write goes. An error is a refusal: nothing was sent.
func (e pluginEngine) objects(contextName, gvr, namespace string, names ...string) (dynamic.ResourceInterface, error) {
	kind, err := resource.ParseGVR(gvr)
	if err != nil {
		return nil, refusal(RefusedInvalid, "%s", err)
	}
	for _, name := range names {
		if name == "" || len(path.IsValidPathSegmentName(name)) > 0 {
			return nil, refusal(RefusedInvalid, "%s is no name of an object", called(name))
		}
	}
	if len(path.IsValidPathSegmentName(namespace)) > 0 {
		return nil, refusal(RefusedInvalid, "%s is no namespace", called(namespace))
	}
	conn, err := e.svc.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return nil, refusal(RefusedUnavailable, "%s", err)
	}
	if namespace == "" {
		return conn.Dynamic.Resource(kind), nil
	}
	return conn.Dynamic.Resource(kind).Namespace(namespace), nil
}

// pluginManager is the field manager of what a plugin writes.
func pluginManager(name string) string {
	m := "klados-plugin-" + name
	return m[:min(len(m), validation.FieldManagerMaxLength)]
}

// commandError is a command that did not go well, in words for the user.
type commandError struct {
	msg    string
	fields map[string]string
}

func (e *commandError) Error() string { return e.msg }

// writeFate is what became of a write of a plugin's code.
type writeFate uint8

const (
	writeDone writeFate = iota
	// writeRefused: klados, or the user's own account, did not let it.
	writeRefused
	// writeFailed: the cluster did not do it.
	writeFailed
	// writeLost: it was sent, and its answer did not come.
	writeLost
)

// fate says what became of w, and why. The words are klados' own.
func fate(w plugin.HostWrite) (writeFate, string) {
	switch {
	case w.Refused:
		// The kind is the guest's text, unless the manifest has it.
		return writeRefused, plainLine(strings.ReplaceAll(w.Err.Error(), orWords(w.GVR, "?"), called(w.GVR)), 300)
	case !w.Ended:
		return writeLost, ""
	case w.Err == nil:
		return writeDone, ""
	}
	if r, ok := errors.AsType[*ActionRefusal](w.Err); ok {
		if r.Code == RefusedPermission || r.Code == RefusedReadOnly {
			return writeRefused, plainLine(r.Message, 300)
		}
		return writeFailed, plainLine(r.Message, 300)
	}
	if r, ok := errors.AsType[*ReadOnlyError](w.Err); ok {
		return writeRefused, r.Error()
	}
	if r, ok := errors.AsType[*cluster.WriteRefusedError](w.Err); ok {
		return writeRefused, r.Error()
	}
	if e, ok := cluster.Unavailable(w.Err); ok {
		return writeFailed, e.Error()
	}
	if w.Method == "exec.open" {
		return writeFailed, plainLine(w.Err.Error(), 300)
	}
	if _, answered := errors.AsType[*apierrors.StatusError](w.Err); !answered || timedOut(w.Err) || lost(w.Err) {
		return writeLost, ""
	}
	if e, ok := errors.AsType[*writeError](w.Err); ok {
		return writeFailed, e.Error()
	}
	c := &checkedAction{creates: w.Method == "k8s.create", act: &ui.ResolvedAction{Action: &ui.Action{Target: &ui.Ref{GVR: w.GVR, Namespace: w.Namespace, Name: w.Name}}}}
	err := c.explain(w.Err)
	if r, ok := errors.AsType[*ActionRefusal](err); ok && r.Code == RefusedPermission {
		return writeRefused, r.Message
	}
	return writeFailed, plainLine(err.Error(), 300)
}

// writesOf sorts the writes of a command by what became of them.
type writesOf struct {
	done, lost      []plugin.HostWrite
	refused, failed []string
	readOnly        bool // why refused
}

func fatesOf(w *plugin.Writes) (out writesOf) {
	for _, x := range w.List() {
		switch f, why := fate(x); f {
		case writeDone:
			out.done = append(out.done, x)
		case writeLost:
			out.lost = append(out.lost, x)
		case writeRefused:
			out.refused = appendNew(out.refused, why)
			if strings.HasSuffix(why, "is read-only") {
				out.readOnly = true
			}
		case writeFailed:
			out.failed = appendNew(out.failed, why)
		}
	}
	return out
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// some is the first few of list, for a sentence.
func some(list []string) string {
	const most = 3
	out := strings.Join(list[:min(len(list), most)], "; ")
	if n := len(list) - most; n > 0 {
		out += fmt.Sprintf("; and %d more", n)
	}
	return out
}

// sent lists what got to the cluster, or may have, for the log.
func (w writesOf) sent(most int) (out []string) {
	all := slices.Concat(w.done, w.lost)
	for _, x := range all[:min(len(all), most)] {
		gvr, _ := resource.ParseGVR(x.GVR)
		_, verb, _ := strings.Cut(x.Method, ".")
		out = append(out, plainLine(fmt.Sprintf("%s %s %s/%s", verb, gvr.Resource, x.Namespace, x.Name), 300))
	}
	if len(all) > most {
		out = append(out, "…")
	}
	return out
}

// did says what a command changed, "" for nothing.
func (w writesOf) did() string {
	if len(w.done) != 1 {
		if len(w.done) == 0 {
			return ""
		}
		return fmt.Sprintf("Made %d changes", len(w.done))
	}
	x := w.done[0]
	what := map[string]string{"k8s.create": "Created", "k8s.delete": "Deleted", "exec.open": "Opened a shell in"}[x.Method]
	gvr, _ := resource.ParseGVR(x.GVR)
	name := "an object" // of a generated name
	if x.Name != "" {
		name = called(x.Name)
	}
	return fmt.Sprintf("%s %s (%s)", orWords(what, "Changed"), name, gvr.Resource)
}

// commandOutcome is what a command came to: what klados saw it do, whatever the
// plugin says of it. err is why there is no answer of the plugin.
func commandOutcome(w writesOf, ans plugin.ActionAnswer, err error) (ActionOutcome, error) {
	did := w.did()
	after := func(msg string) string {
		if did == "" {
			return msg
		}
		return did + ". " + msg
	}
	switch {
	case err != nil && len(w.done)+len(w.lost) > 0:
		return ActionOutcome{}, &cluster.UncertainWriteError{Action: "running a plugin command", Sent: true, Err: err}
	case err != nil:
		return ActionOutcome{}, &commandError{msg: plainLine(err.Error(), 300) + "; nothing was changed"}
	case len(w.lost) > 0:
		return ActionOutcome{}, &cluster.UncertainWriteError{Action: "a change by the plugin", Sent: true, Err: errors.New(after("The cluster did not answer"))}
	case len(w.refused) > 0 && did == "":
		code := RefusedPermission
		if w.readOnly {
			code = RefusedReadOnly
		}
		return ActionOutcome{}, refusal(code, "%s", some(w.refused))
	case len(w.refused) > 0:
		return ActionOutcome{}, &commandError{msg: after("But this was refused: " + some(w.refused))}
	case ans.Failed:
		return ActionOutcome{}, &commandError{msg: after("The plugin says: " + orWords(plainLine(ans.Message, 500), "it did not work")), fields: fieldErrors(ans.FieldErrors)}
	}
	out := ActionOutcome{Sent: ans.Sent, Did: did, Message: plainLine(ans.Message, 300), Data: ans.Data}
	if len(w.failed) > 0 {
		out.Did = strings.TrimPrefix(did+". But this failed: "+some(w.failed), ". But ")
	}
	return out, nil
}

// fieldErrors are a plugin's words beside the inputs of its form.
func fieldErrors(in map[string]string) map[string]string {
	const most = 50
	out := map[string]string{}
	for id, msg := range in {
		if msg = plainLine(msg, 300); msg != "" && len(id) <= 100 && len(out) < most {
			out[id] = msg
		}
	}
	return out
}
