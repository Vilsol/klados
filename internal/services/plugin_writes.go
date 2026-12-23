package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/validation/path"
	"k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/runtime/schema"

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
// and the gate asks again after the wait. Every write names itself, has the
// plugin as its field manager, and is within the limits of its templates.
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
	c := e.asked(gvr, namespace, meta(obj, "name"), ui.Effect{Apply: &ui.ApplyEffect{Object: obj, Mode: "create"}})
	c.creates = true
	out, err := e.change(ctx, contextName, "k8s.create", "", c)
	if err != nil {
		return nil, plainRefusal(fmt.Errorf("creating %s: %w", gvr, err))
	}
	return out, nil
}

func (e pluginEngine) Update(ctx context.Context, contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	name := meta(obj, "name")
	out, err := e.change(ctx, contextName, "k8s.update", meta(obj, "uid"), e.asked(gvr, namespace, name, ui.Effect{Apply: &ui.ApplyEffect{Object: obj, Mode: applyUpdate}}))
	if err != nil {
		return nil, plainRefusal(fmt.Errorf("updating %s/%s: %w", gvr, name, err))
	}
	return out, nil
}

func (e pluginEngine) Delete(ctx context.Context, contextName, gvr, namespace, name, uid string) error {
	_, err := e.change(ctx, contextName, "k8s.delete", uid, e.asked(gvr, namespace, name, ui.Effect{Delete: &ui.DeleteEffect{Propagation: "background"}}))
	return plainRefusal(err)
}

func (e pluginEngine) Patch(ctx context.Context, contextName string, p plugin.PatchRequest) (map[string]any, error) {
	if p.Type != "merge" && p.Type != "json" || !slices.Contains([]string{"", "status", "scale"}, p.Subresource) {
		return nil, refusal(RefusedInvalid, "k8s.patch takes the types merge and json, and the subresources status and scale")
	}
	c := e.asked(p.GVR, p.Namespace, p.Name, ui.Effect{Patch: &ui.PatchEffect{Body: p.Body, Type: p.Type, Subresource: p.Subresource}})
	c.allowed = p.Allows
	out, err := e.change(ctx, contextName, "k8s.patch", p.UID, c)
	switch {
	case err != nil:
		return nil, c.explain(plainRefusal(err))
	case !p.Allows(p.GVR, "get"):
		return nil, nil
	}
	return out, nil
}

// asked is what the plugin's code asks for, as a template's action would.
func (e pluginEngine) asked(gvr, namespace, name string, effect ui.Effect) *checkedAction {
	return &checkedAction{plugin: e.name, act: &ui.ResolvedAction{Action: &ui.Action{Target: &ui.Ref{GVR: gvr, Namespace: namespace, Name: name}}, Effect: effect}}
}

// change sends what a template's action may send, the same way (limits,
// checkedAction.write): what exists is held to the object as it is read just
// before, to the one with the uid if there is one.
func (e pluginEngine) change(ctx context.Context, contextName, method, uid string, c *checkedAction) (map[string]any, error) {
	t := c.act.Target
	names := []string{t.Name}
	if c.creates {
		names = nil // the API server says what is wrong with it
	}
	if err := e.addresses(contextName, t.GVR, t.Namespace, names...); err != nil {
		return nil, err
	}
	if !c.creates {
		// It waits for the cluster, as the write would.
		obj, err := e.ResourceEngine.GetRaw(ctx, contextName, t.GVR, t.Namespace, t.Name)
		if err != nil {
			return nil, err
		}
		c.found(obj)
		switch {
		case uid != "" && c.targetUID != uid:
			return nil, sameNameRefusal(t.Name)
		case c.targetUID == "":
			return nil, refusal(RefusedUnsupported, "klados cannot tell %s from another object of its name", called(t.Name))
		}
	}
	if a := c.act.Effect.Apply; a != nil && a.Mode == applyUpdate {
		if v := meta(a.Object, "resourceVersion"); v != "" && v != c.targetVersion {
			return nil, refusal(RefusedChanged, "%s was changed since the plugin read it; nothing was done", called(t.Name))
		}
		a.Object = kept(a.Object, c.current)
	}
	if err := limits(c); err != nil {
		return nil, err
	}
	return c.write(e.writing(ctx, contextName, method), e.svc, contextName)
}

// writing is the context of a write of the plugin's code. The gate asks right
// before it lets the write out: the cluster may be read-only by then, or the
// command answered.
func (e pluginEngine) writing(ctx context.Context, contextName, method string) context.Context {
	return cluster.Writing(ctx, func() error {
		if err := e.svc.appService.CheckWritable(contextName, method); err != nil {
			return err
		}
		return plugin.LetOut(ctx)
	})
}

// addresses checks where a write goes. An error is a refusal: nothing was sent.
func (e pluginEngine) addresses(contextName, gvr, namespace string, names ...string) error {
	if _, err := resource.ParseGVR(gvr); err != nil {
		return refusal(RefusedInvalid, "%s", err)
	}
	for _, name := range names {
		if name == "" || len(path.IsValidPathSegmentName(name)) > 0 {
			return refusal(RefusedInvalid, "%s is no name of an object", called(name))
		}
	}
	if len(path.IsValidPathSegmentName(namespace)) > 0 {
		return refusal(RefusedInvalid, "%s is no namespace", called(namespace))
	}
	if _, err := e.svc.appService.ClusterManager().GetConnection(contextName); err != nil {
		return refusal(RefusedUnavailable, "%s", err)
	}
	return nil
}

// pluginManager is the field manager of what a plugin writes, or one of klados'
// own templates.
func pluginManager(name string) string {
	if name == ui.App {
		return "klados"
	}
	m := "klados-plugin-" + name
	return m[:min(len(m), validation.FieldManagerMaxLength)]
}

// commandError is a command that did not go well, in words for the user.
type commandError struct {
	msg    string
	fields map[string]string
	// uncertain: some of what it sent may still take effect.
	uncertain bool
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
	case !w.Ended && w.Sent:
		return writeLost, ""
	case !w.Ended:
		// It waited for its cluster when the command was answered.
		return writeFailed, summary([]plugin.HostWrite{w}, doingWords) + " was not sent"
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
	_, answered := errors.AsType[*apierrors.StatusError](w.Err)
	switch {
	case w.Method == "exec.open":
		return writeFailed, plainLine(w.Err.Error(), 300)
	case w.Sent && (!answered || timedOut(w.Err) || lost(w.Err)):
		return writeLost, ""
	case !answered:
		return writeFailed, summary([]plugin.HostWrite{w}, doingWords) + " was not sent"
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

func fatesOf(list []plugin.HostWrite) (out writesOf) {
	for _, x := range list {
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
	if rest := all[min(len(all), most):]; len(rest) > 0 {
		by := map[string]int{}
		for _, x := range rest {
			by[strings.TrimPrefix(x.Method, "k8s.")]++
		}
		var counts []string
		for _, verb := range slices.Sorted(maps.Keys(by)) {
			counts = append(counts, fmt.Sprintf("%d %s", by[verb], verb))
		}
		out = append(out, fmt.Sprintf("and %d more: %s", len(rest), strings.Join(counts, ", ")))
	}
	return out
}

// didWords and doingWords name what a write does, by the host API's method.
var (
	didWords   = map[string]string{"k8s.create": "created", "k8s.update": "changed", "k8s.patch": "changed", "k8s.delete": "deleted", "exec.open": "opened a shell in"}
	doingWords = map[string]string{"k8s.create": "creating", "k8s.update": "changing", "k8s.patch": "changing", "k8s.delete": "deleting", "exec.open": "opening a shell in"}
)

// summary says what writes changed, "" for none: "deleted db (pods); changed 5
// deployments: a, b, c and 2 more". What was deleted comes first.
func summary(writes []plugin.HostWrite, words map[string]string) string {
	const mostKinds, mostNames = 4, 3
	type group struct {
		word    string
		kind    schema.GroupResource
		objects map[string]bool
		names   []string
		count   int // of its writes
	}
	var groups []*group
	for i, w := range writes {
		gvr, _ := resource.ParseGVR(w.GVR)
		at := slices.IndexFunc(groups, func(g *group) bool { return g.word == words[w.Method] && g.kind == gvr.GroupResource() })
		if at < 0 {
			at, groups = len(groups), append(groups, &group{word: words[w.Method], kind: gvr.GroupResource(), objects: map[string]bool{}})
		}
		g := groups[at]
		g.count++
		key, name := w.Namespace+"/"+w.Name, "an object"
		if w.Name == "" {
			key = fmt.Sprint(i) // each is another one
		} else {
			name = called(w.Name)
		}
		if !g.objects[key] {
			g.objects[key], g.names = true, append(g.names, name)
		}
	}
	trueFirst(groups, func(g *group) bool { return g.word == words["k8s.delete"] })
	var out []string
	for _, g := range groups[:min(len(groups), mostKinds)] {
		n := len(g.names)
		switch {
		case n == 1:
			out = append(out, fmt.Sprintf("%s %s (%s)", g.word, g.names[0], g.kind.Resource))
		case n <= mostNames:
			out = append(out, fmt.Sprintf("%s %d %s: %s", g.word, n, g.kind.Resource, strings.Join(g.names, ", ")))
		default:
			out = append(out, fmt.Sprintf("%s %d %s: %s and %d more", g.word, n, g.kind.Resource, strings.Join(g.names[:mostNames], ", "), n-mostNames))
		}
	}
	rest := 0
	for _, g := range groups[min(len(groups), mostKinds):] {
		rest += g.count
	}
	if rest > 0 {
		out = append(out, fmt.Sprintf("and %d changes of other kinds", rest))
	}
	return strings.Join(out, "; ")
}

func trueFirst[T any](list []T, is func(T) bool) {
	slices.SortStableFunc(list, func(a, b T) int {
		switch x, y := is(a), is(b); {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	})
}

// commandOutcome is what a command came to: what klados saw it do, whatever the
// plugin says of it. mutates: it might have. err is why there is no answer of the
// plugin.
func commandOutcome(w writesOf, mutates bool, ans plugin.ActionAnswer, err error) (ActionOutcome, error) {
	saw := summary(w.done, didWords)
	if saw != "" {
		saw = strings.ToUpper(saw[:1]) + saw[1:]
	}
	after := func(msg string) string {
		if saw == "" {
			return msg
		}
		return saw + ". " + msg
	}
	switch {
	case len(w.lost) > 0:
		msg := after("No answer came to this, which may still take effect: " + summary(w.lost, doingWords))
		if err != nil {
			msg += ". It ended early: " + plainLine(err.Error(), 300)
		}
		return ActionOutcome{}, &commandError{msg: msg, uncertain: true}
	case err != nil && saw == "":
		return ActionOutcome{}, &commandError{msg: plainLine(err.Error(), 300) + "; nothing was changed"}
	case err != nil:
		return ActionOutcome{}, &commandError{msg: after("It ended early: " + plainLine(err.Error(), 300))}
	case len(w.refused) > 0 && saw == "":
		code := RefusedPermission
		if w.readOnly {
			code = RefusedReadOnly
		}
		return ActionOutcome{}, refusal(code, "%s", some(w.refused))
	case len(w.refused) > 0:
		return ActionOutcome{}, &commandError{msg: after("But this was refused: " + some(w.refused))}
	case ans.Failed:
		return ActionOutcome{}, &commandError{msg: after("The plugin says: " + orWords(plainLine(ans.Message, 500), "it did not work")), fields: fieldErrors(ans.FieldErrors)}
	case saw == "" && mutates:
		saw = "Nothing was changed"
	}
	if len(w.failed) > 0 {
		saw = after("But this failed: " + some(w.failed))
	}
	return ActionOutcome{Sent: ans.Sent, Did: saw, Message: plainLine(ans.Message, 300), Data: ans.Data}, nil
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
