package services

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// A patch that declares an undo can be reverted for a moment, by an action of
// its own (docs/PLUGIN_UI.md, 4.10.6): only while what the two write is as the
// patch left it.

const (
	undoTime = 10 * time.Second
	// undoGrace is for a click at the last moment to get here.
	undoGrace = 5 * time.Second
)

// ActionUndo offers to revert what was done: with a request that has the
// invocation as its Undoes.
type ActionUndo struct {
	// Seconds is how long the offer stands from now.
	Seconds int
}

// patchUndo is what reverts a patch that was done.
type patchUndo struct {
	// of names the action, as its request did.
	of       ActionRequest
	template *ui.Template
	act      *ui.ResolvedAction
	uid      string
	// left are the values where the patch and the undo write, and what the undo
	// copies or tests, as the patch left them.
	left []heldValue
	// restores: it brings back what was there before the patch, and changes
	// nothing else. klados computed it: the plugin only calls it undo.
	restores bool
	// foreign: the patch was of another object than the view's.
	foreign   bool
	submitted []string
	secrets   [][]string
	until     time.Time
}

// undo is what reverts c, whose answer was obj; nil when nothing does.
func (c *checkedAction) undo(req *ActionRequest, obj map[string]any, now time.Time) *patchUndo {
	p := c.act.Effect.Patch
	if p == nil || p.Undo == nil || c.undoOf != nil || meta(obj, "uid") != c.targetUID {
		return nil
	}
	reverted, err := applied(obj, p.Type, p.Undo)
	if err != nil {
		return nil
	}
	writes, _, _ := patchPaths(p.Type, p.Body)
	reverts, reads, _ := patchPaths(p.Type, p.Undo)
	writes = append(writes, reverts...)
	for i, path := range writes {
		writes[i] = outsideLists(path, c.current, obj)
	}
	var left []heldValue
	for _, path := range append(slices.Clone(writes), reads...) {
		left = append(left, heldValue{path, digestOf(valueAt(obj, path))})
	}
	restores, gvr := true, c.act.Target.GVR
	differences(compared(gvr, p.Subresource, c.current), compared(gvr, p.Subresource, reverted), nil, func(path []string, _, _ any) {
		// What else differs, the cluster changed by itself.
		restores = restores && !overlap([][]string{path}, writes)
	})
	u := &patchUndo{
		of: *req, template: c.shown.Template, uid: c.targetUID, left: left, restores: restores,
		foreign: c.foreign, submitted: c.submitted, until: now.Add(undoTime + undoGrace),
		act: &ui.ResolvedAction{
			Action: &ui.Action{T: c.act.T, ID: c.act.ID, Label: "Undo: " + c.act.Label, Kind: "patch", Mutates: true, Target: c.act.Target},
			Effect: ui.Effect{Perform: ui.Perform{Kind: "patch"}, Patch: &ui.PatchEffect{Body: p.Undo, Type: p.Type, Subresource: p.Subresource, IfUnchanged: true}},
		},
	}
	u.of.Input = nil
	u.secrets = append(secretPaths(p.Type, p.Body, c.act.Secret), secretPaths(p.Type, p.Undo, c.act.SecretUndo)...)
	return u
}

// outsideLists is path up to the first list on it: a patch that inserts or
// removes an item moves the others.
func outsideLists(path []string, objs ...map[string]any) []string {
	for _, obj := range objs {
		for i := range path {
			if _, ok := valueAt(obj, path[:i]).([]any); ok {
				path = path[:i]
				break
			}
		}
	}
	return path
}

// checkUndo is checkAction for the undo of an action. There is no panel to look
// at again: what the undo does was evaluated with the action, and what it writes
// must be as the action left it. The rest may have changed: a controller answers
// most changes with one of the status.
func (s *PluginService) checkUndo(ctx context.Context, req *ActionRequest, asked *actionOffer) (*checkedAction, error) {
	var u *patchUndo
	if asked != nil {
		u = asked.undo
	} else {
		u = s.actions.undoable(req)
	}
	if u == nil {
		return nil, refusal(RefusedNoAction, "it is too late to undo this")
	}
	req.Plugin, req.Slot, req.Template, req.Context, req.Action = u.of.Plugin, u.of.Slot, u.of.Template, u.of.Context, u.of.Action

	lp, err := s.runningPlugin(req.Plugin)
	if err != nil {
		return nil, err
	}
	id, _, _ := strings.Cut(req.Template, "#")
	if lp.UI.Template(req.Slot, id) != u.template {
		return nil, refusal(RefusedReloaded, "plugin %q was loaded anew", req.Plugin)
	}
	c := &checkedAction{
		at: s.actions.now(), act: u.act, effect: actionEffects["patch"], mutates: true, plugin: req.Plugin,
		allowed: ui.ManifestPermissions(lp.Manifest), foreign: u.foreign || !u.restores, undoOf: u, submitted: u.submitted,
	}
	if err := s.connected(req.Context); err != nil {
		return c, err
	}
	return Ask(cluster.ReadsOnly(ctx), s.appService, cluster.Request{Context: req.Context}, func(ctx context.Context, cid string) (*checkedAction, error) {
		c := *c
		if err := s.appService.CheckWritable(cid, c.effect.what); err != nil {
			return &c, err
		}
		if err := c.checkVerbs(); err != nil {
			return &c, err
		}
		t := c.act.Target
		obj, err := s.resourceSvc.engine.GetRaw(ctx, cid, t.GVR, t.Namespace, t.Name)
		if err != nil {
			return &c, objectError(err, t.Name)
		}
		c.found(obj)
		switch {
		case c.targetUID != u.uid:
			return &c, sameNameRefusal(t.Name)
		case !stillHolds(u.left, obj):
			return &c, refusal(RefusedChanged, "%s was changed since, so this cannot be undone", called(t.Name))
		}
		return &c, c.effect.cannot(&c)
	})
}

// submittedText are the strings of a form's values that are long enough to be
// secret.
func submittedText(v any) (out []string) {
	switch t := v.(type) {
	case string:
		if len(t) >= 4 {
			out = append(out, t)
		}
	case []any:
		for _, x := range t {
			out = append(out, submittedText(x)...)
		}
	case map[string]any:
		for _, x := range t {
			out = append(out, submittedText(x)...)
		}
	}
	return out
}

// changes names what a patch changes, for the log: the paths, never a value,
// and "*" for a key that has something the form submitted.
func (c *checkedAction) changes() []string {
	const most = 20
	if c.writes != nil && c.act.Kind == "command" {
		return fatesOf(c.writes.List()).sent(most)
	}
	p := c.act.Effect.Patch
	if p == nil {
		return nil
	}
	paths, _, _ := patchPaths(p.Type, p.Body)
	out := []string{}
	for _, full := range paths[:min(len(paths), most)] {
		path, _ := c.open(full)
		path = slices.Clone(path)
		for i, key := range path {
			if c.quotes(key) {
				path[i] = "*"
			}
		}
		if len(path) < len(full) {
			path = append(path, "*")
		}
		out = append(out, plainLine(pathName(path), 200))
	}
	if len(paths) > most {
		out = append(out, "…")
	}
	return out
}

// quotes: s has something the form submitted.
func (c *checkedAction) quotes(s string) bool {
	return slices.ContainsFunc(c.submitted, func(x string) bool { return strings.Contains(s, x) })
}

// secrets are the places of the target that hold something of a sensitive
// input: nothing at or below them is shown.
func (c *checkedAction) secrets() [][]string {
	if c.undoOf != nil {
		return c.undoOf.secrets
	}
	if p := c.act.Effect.Patch; p != nil {
		return secretPaths(p.Type, p.Body, c.act.Secret)
	}
	return c.act.Secret
}

// secretPaths are places in the body of a patch as those of the object.
func secretPaths(kind string, body any, in [][]string) [][]string {
	if kind != "json" {
		return in
	}
	out := [][]string{}
	for _, at := range in {
		path := []string{}
		if len(at) >= 2 && at[1] == "value" {
			if p, ok := valueAt(body, []string{at[0], "path"}).(string); ok {
				path = pointer(p)
			}
			if path = append(path, at[2:]...); slices.Contains(path, "-") {
				path = path[:slices.Index(path, "-")]
			}
		}
		out = append(out, path)
	}
	return out
}

// open is as much of path as may be shown, and whether the value there may not.
func (c *checkedAction) open(path []string) ([]string, bool) {
	secret := false
	for _, at := range c.secrets() {
		if n := min(len(at), len(path)); slices.Equal(at[:n], path[:n]) {
			path, secret = path[:n], true
		}
	}
	return path, secret
}

// concealed is v without what is at the paths.
func concealed(v any, paths [][]string) any {
	for _, path := range paths {
		v = conceal(v, path)
	}
	return v
}

func conceal(v any, path []string) any {
	if len(path) == 0 {
		return "(hidden)"
	}
	switch t := v.(type) {
	case map[string]any:
		if x, ok := t[path[0]]; ok {
			t = maps.Clone(t)
			t[path[0]] = conceal(x, path[1:])
			return t
		}
	case []any:
		if i, err := strconv.Atoi(path[0]); err == nil && i >= 0 && i < len(t) {
			t = slices.Clone(t)
			t[i] = conceal(t[i], path[1:])
			return t
		}
	}
	return v
}

// jsonText is v as compact JSON.
func jsonText(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}
