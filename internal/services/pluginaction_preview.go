package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// What a patch or an apply would change, for the user who is asked
// (docs/PLUGIN_UI.md, 4.10.6): the API server's own answer to a dry run, or,
// when it gives none, what the action itself says.

// previewTime is how long the API server may take for one.
var previewTime = 5 * time.Second

const (
	// maxChanges, maxChangeText and maxObjectText bound what a preview shows.
	maxChanges    = 100
	maxChangeText = 300
	maxObjectText = 16 << 10
)

type PreviewOutcome string

const (
	// PreviewChecked: the cluster would do it, and this is what changes.
	PreviewChecked PreviewOutcome = "checked"
	// PreviewRefused: the cluster would refuse it.
	PreviewRefused PreviewOutcome = "refused"
	// PreviewUnchecked: the cluster did not tell.
	PreviewUnchecked PreviewOutcome = "unchecked"
)

// ActionPreview is what an action would change. It is for the user alone: the
// plugin never sees it.
type ActionPreview struct {
	Outcome PreviewOutcome `json:"outcome"`
	// Why explains any outcome but PreviewChecked.
	Why string `json:"why,omitzero"`
	// Changes are those to an object that exists; none means that nothing
	// changes.
	Changes []PreviewChange `json:"changes,omitzero"`
	// More is how many changes are not listed.
	More int `json:"more,omitzero"`
	// Object is the object an apply would make, as YAML, instead of Changes. Cut:
	// there is more of it.
	Object string `json:"object,omitzero"`
	Cut    bool   `json:"cut,omitzero"`
}

// PreviewChange is one field. Before and After are JSON, and cut.
type PreviewChange struct {
	Path string `json:"path"`
	// Op is add, remove or change.
	Op     string `json:"op"`
	Before string `json:"before,omitzero"`
	After  string `json:"after,omitzero"`
	// Hidden: the values are of a Secret, or no text.
	Hidden bool `json:"hidden,omitzero"`
}

// heldValue is a value as it was: of what a preview told of, before the change,
// or of what a patch left.
type heldValue struct {
	path []string
	was  string
}

// PreviewAction tells what the action would change that req, with Confirms,
// would confirm now. It passes every check that the confirmation will, changes
// nothing, and leaves the question as it is; but when what it showed is not so
// any more, the confirmation is refused. It may take previewTime, so a question
// is shown before its preview is there.
//
// Only a question has one, which only a user's click brings up, and a client
// gets maxPreviews of them at a time.
func (s *PluginService) PreviewAction(ctx context.Context, req ActionRequest) (res ActionResult) {
	began := time.Now()
	req = req.named()
	if err := req.check(); err != nil {
		slox.Info(ctx, "plugin action preview refused: malformed request", "client", req.Client)
		return failure(err)
	}
	var c *checkedAction
	defer func() { s.logAction(ctx, true, &req, c, res, began) }()
	offer := s.actions.question(&req)
	if offer == nil {
		return *refused(RefusedNoAction, "this question is not open any more")
	}
	if !s.actions.beginPreview(req.Client) {
		return *refused(RefusedBusy, "other previews are still being made")
	}
	defer s.actions.endPreview(req.Client)
	c, err := s.check(ctx, &req, offer)
	if err != nil {
		return checkFailure(err)
	}
	if c.token() != offer.token {
		return *refused(RefusedChanged, "what the action does changed since you were asked")
	}
	if c.previews() == "" {
		return *refused(RefusedUnsupported, "there is no preview of this")
	}

	dry, cancel := context.WithTimeout(ctx, previewTime)
	defer cancel()
	after, err := Ask(dry, s.appService, cluster.Request{Context: req.Context, Write: c.effect.what}, func(ctx context.Context, id string) (map[string]any, error) {
		if !s.keepsDryRuns(ctx, id, c.kind()) {
			return nil, errNoDryRun
		}
		return c.write(ctx, s, id, metav1.DryRunAll)
	})
	if _, ok := errors.AsType[*ReadOnlyError](err); ok {
		return failure(err)
	}
	p, held := c.preview(after, err)
	s.actions.previewed(&req, offer, held)
	return ActionResult{Status: ActionDone, Preview: p}
}

var (
	errNoDryRun = errors.New("the kind is served by an API server that may not know dry runs")

	apiServices = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}
	crds        = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
)

type servedBy struct {
	conn *cluster.Connection
	gv   schema.GroupVersion
}

// keepsDryRuns: the cluster's own API server serves the kind. Another one, for
// which there is an APIService with a service, may take no notice of dryRun and
// write; neither its answer nor its schema tells. A user who may not read that
// gets no dry run of kinds that klados does not know to be built in, or custom.
func (s *PluginService) keepsDryRuns(ctx context.Context, id string, gvr schema.GroupVersionResource) bool {
	if gvr.Group == "" || scheme.Scheme.IsGroupRegistered(gvr.Group) {
		return true
	}
	conn, err := s.appService.ClusterManager().GetConnection(id)
	if err != nil {
		return false
	}
	key := servedBy{conn, gvr.GroupVersion()}
	if own, ok := s.servedBy.Load(key); ok {
		return own.(bool)
	}
	api, err := conn.Dynamic.Resource(apiServices).Get(ctx, gvr.Version+"."+gvr.Group, metav1.GetOptions{})
	if err != nil {
		_, err = conn.Dynamic.Resource(crds).Get(ctx, gvr.Resource+"."+gvr.Group, metav1.GetOptions{})
		return err == nil
	}
	service, _, _ := unstructured.NestedFieldNoCopy(api.Object, "spec", "service")
	if _, known := s.servedBy.LoadOrStore(key, service == nil); !known {
		context.AfterFunc(conn.Context(), func() { s.servedBy.Delete(key) })
	}
	return service == nil
}

// previews says whether there is a preview: "" for none, "offer", or "show"
// when the template asks for it.
func (c *checkedAction) previews() string {
	switch e := c.act.Effect; {
	case e.Patch == nil && e.Apply == nil:
		return ""
	case c.act.Confirm != nil && c.act.Confirm.Preview:
		return "show"
	}
	return "offer"
}

// preview compares the target with after, the answer to the dry run, or with
// what the action comes to by itself when that failed. The user agrees to all
// that it tells, that a value stays included, so all of that is held.
func (c *checkedAction) preview(after map[string]any, err error) (*ActionPreview, []heldValue) {
	p := &ActionPreview{Outcome: PreviewChecked}
	if err != nil {
		p.Outcome, p.Why = PreviewUnchecked, "the cluster could not tell beforehand what this changes"
		if st, ok := errors.AsType[*apierrors.StatusError](err); ok && st.ErrStatus.Code < http.StatusInternalServerError && !apierrors.IsTooManyRequests(err) && !strings.Contains(st.ErrStatus.Message, "dry run") {
			p.Outcome, p.Why = PreviewRefused, c.explain(err).Error()
		}
	}
	e, sub := c.act.Effect, ""
	var held []heldValue
	hold := func(path []string) { held = append(held, heldValue{path, digestOf(valueAt(c.current, path))}) }
	if e.Apply != nil {
		for _, path := range mergePaths(e.Apply.Object, nil) {
			hold(path)
		}
	} else {
		sub = e.Patch.Subresource
		paths, reads, _ := patchPaths(e.Patch.Type, e.Patch.Body)
		for _, path := range append(paths, reads...) {
			hold(path)
		}
		if err != nil {
			if after, err = applied(c.current, e.Patch.Type, e.Patch.Body); err != nil {
				return p, held
			}
		}
	}
	gvr := c.act.Target.GVR
	if e.Apply != nil && (c.creates || err != nil) {
		if err != nil {
			after = e.Apply.Object
		}
		p.Object, p.Cut = objectText(gvr, after, c.secrets())
		return p, held
	}

	differences(compared(gvr, sub, c.current), compared(gvr, sub, after), nil, func(path []string, before, after any) {
		hold(path)
		blank := slices.Contains(ui.Blanked(gvr), path[0])
		shown, secret := c.open(path)
		ch := PreviewChange{Path: plainLine(pathName(shown), maxChangeText), Op: "change", Hidden: secret || blank}
		if len(shown) < len(path) && len(p.Changes) > 0 && p.Changes[len(p.Changes)-1].Path == ch.Path {
			return
		}
		if len(p.Changes) == maxChanges {
			p.More++
			return
		}
		if before == (absent{}) {
			ch.Op = "add"
		} else if !ch.Hidden {
			ch.Before = shownText(jsonText(before), maxChangeText)
		}
		if after == (absent{}) {
			ch.Op = "remove"
		} else if !ch.Hidden {
			ch.After = shownText(jsonText(after), maxChangeText)
		}
		p.Changes = append(p.Changes, ch)
	})
	return p, held
}

// compared is what a preview compares of an object: all but what the API server
// and controllers change by themselves.
func compared(gvr, subresource string, obj map[string]any) any {
	switch subresource {
	case "scale":
		return map[string]any{"spec": map[string]any{"replicas": valueAt(obj, []string{"spec", "replicas"})}}
	case "status":
		return map[string]any{"status": obj["status"]}
	}
	out := maps.Clone(obj)
	delete(out, "status")
	if m, ok := out["metadata"].(map[string]any); ok {
		m = maps.Clone(m)
		for _, k := range []string{"managedFields", "resourceVersion", "generation", "uid", "creationTimestamp", "selfLink"} {
			delete(m, k)
		}
		for _, k := range []string{"labels", "annotations"} {
			if v, ok := m[k].(map[string]any); ok && len(v) == 0 {
				delete(m, k)
			}
		}
		if ann, ok := m["annotations"].(map[string]any); ok && ann[lastApplied] != nil && slices.Contains(ui.Blanked(gvr), "data") {
			// It has the values of the Secret.
			ann = maps.Clone(ann)
			ann[lastApplied], m["annotations"] = "(hidden)", ann
		}
		out["metadata"] = m
	}
	return out
}

// absent stands for a field that is not there.
type absent struct{}

func differences(before, after any, at []string, found func(path []string, before, after any)) {
	b, bMap := before.(map[string]any)
	a, aMap := after.(map[string]any)
	if bMap && aMap {
		keys := maps.Clone(b)
		if keys == nil {
			keys = map[string]any{}
		}
		maps.Copy(keys, a)
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			differences(valueAt(b, []string{k}), valueAt(a, []string{k}), append(slices.Clone(at), k), found)
		}
		return
	}
	bl, bList := before.([]any)
	al, aList := after.([]any)
	if bList && aList && len(bl) == len(al) {
		for i := range bl {
			differences(bl[i], al[i], append(slices.Clone(at), strconv.Itoa(i)), found)
		}
		return
	}
	if (before == absent{}) != (after == absent{}) || jsonText(before) != jsonText(after) {
		found(at, before, after)
	}
}

func valueAt(v any, path []string) any {
	for _, k := range path {
		switch t := v.(type) {
		case map[string]any:
			x, ok := t[k]
			if !ok {
				return absent{}
			}
			v = x
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return absent{}
			}
			v = t[i]
		default:
			return absent{}
		}
	}
	return v
}

// objectText is an object as YAML, without the values klados hides, and those at
// secrets.
func objectText(gvr string, obj map[string]any, secrets [][]string) (text string, cut bool) {
	out, _ := concealed(compared(gvr, "", obj), secrets).(map[string]any)
	for _, f := range ui.Blanked(gvr) {
		if out[f] == nil {
			continue
		}
		values, isMap := out[f].(map[string]any)
		hidden := make(map[string]any, len(values))
		for k := range values {
			hidden[k] = "(hidden)"
		}
		if out[f] = hidden; !isMap {
			out[f] = "(hidden)"
		}
	}
	b, err := yaml.Marshal(out)
	if err != nil {
		return "", true
	}
	return shownText(string(b), maxObjectText), len(b) > maxObjectText
}

// shownText is s with every character that a user cannot see spelled out, cut
// after n bytes.
func shownText(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= n {
			b.WriteString("…")
			break
		}
		if r != '\n' && hidden(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// stillHolds: obj has the held values still.
func stillHolds(held []heldValue, obj map[string]any) bool {
	return !slices.ContainsFunc(held, func(h heldValue) bool { return digestOf(valueAt(obj, h.path)) != h.was })
}

func digestOf(v any) string {
	if v == (absent{}) {
		return ""
	}
	sum := sha256.Sum256([]byte(jsonText(v)))
	return string(sum[:])
}
