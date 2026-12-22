package services

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// A patch that declares an undo can be reverted for a moment, by an action of
// its own (docs/PLUGIN_UI.md, 4.10.6): only while the object is just as the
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
	of           ActionRequest
	template     *ui.Template
	act          *ui.ResolvedAction
	uid, version string
	// ask: it changes more than the user was told of the patch, or another
	// object than the view's.
	ask       bool
	submitted []string
	until     time.Time
}

// undo is what reverts c, whose answer was obj; nil when nothing does.
func (c *checkedAction) undo(req *ActionRequest, obj map[string]any, now time.Time) *patchUndo {
	p := c.act.Effect.Patch
	if p == nil || p.Undo == nil || c.undoOf != nil || meta(obj, "uid") != c.targetUID || meta(obj, "resourceVersion") == "" {
		return nil
	}
	did, _, _ := patchPaths(p.Type, p.Body)
	reverts, _, _ := patchPaths(p.Type, p.Undo)
	more := slices.ContainsFunc(reverts, func(path []string) bool {
		return !slices.ContainsFunc(did, func(d []string) bool { return len(d) <= len(path) && slices.Equal(d, path[:len(d)]) })
	})
	u := &patchUndo{
		of: *req, template: c.shown.Template, uid: c.targetUID, version: meta(obj, "resourceVersion"),
		ask: c.foreign || more, submitted: c.submitted, until: now.Add(undoTime + undoGrace),
		act: &ui.ResolvedAction{
			Action: &ui.Action{T: c.act.T, ID: c.act.ID, Label: "Undo: " + c.act.Label, Kind: "patch", Mutates: true, Target: c.act.Target},
			Effect: ui.Effect{Perform: ui.Perform{Kind: "patch"}, Patch: &ui.PatchEffect{Body: p.Undo, Type: p.Type, Subresource: p.Subresource, IfUnchanged: true}},
		},
	}
	u.of.Input = nil
	return u
}

// checkUndo is checkAction for the undo of an action. There is no panel to look
// at again: what the undo does was evaluated with the action, and the object
// must be as the action left it.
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
		allowed: ui.ManifestPermissions(lp.Manifest), foreign: u.ask, undoOf: u, submitted: u.submitted,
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
		case c.targetVersion != u.version:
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
	p := c.act.Effect.Patch
	if p == nil {
		return nil
	}
	const most = 20
	paths, _, _ := patchPaths(p.Type, p.Body)
	out := []string{}
	for _, path := range paths[:min(len(paths), most)] {
		path = slices.Clone(path)
		for i, key := range path {
			if slices.ContainsFunc(c.submitted, func(s string) bool { return strings.Contains(key, s) }) {
				path[i] = "*"
			}
		}
		out = append(out, plainLine(pathName(path), 200))
	}
	if len(paths) > most {
		out = append(out, "…")
	}
	return out
}

// jsonText is v as compact JSON.
func jsonText(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}
