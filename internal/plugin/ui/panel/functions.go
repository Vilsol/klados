package panel

import (
	"time"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// function is one panel's hold on the result of a data function
// (plugin.DataFunctions), and what it last saw of it.
type function struct {
	name   string
	target *plugin.Target
	watch  *plugin.DataWatch
	got    plugin.DataResult
}

// of tells whether it is about t, in whatever version.
func (f *function) of(t *plugin.Target) bool {
	return f.target == nil && t == nil || f.target != nil && t != nil && f.target.UID == t.UID
}

// look reads the result again, and tells whether the template can see a
// difference: another result, or that one shown as out of date is not any more.
func (f *function) look() bool {
	was := f.got
	f.got = f.watch.Result()
	return f.got.Version != was.Version || f.got.Error != was.Error || f.got.Unavailable != was.Unavailable ||
		!was.Since.IsZero() && time.Since(was.Since) >= ui.StaleAfter && !was.Since.Equal(f.got.Since)
}

// outdatedSince is since when the value shown has been out of date.
func (f *function) outdatedSince() time.Time {
	if !f.got.Known {
		return time.Time{}
	}
	return f.got.Since
}

// result is what data.<name> reads. The last good value stays while there is no
// other.
func (f *function) result(pluginName string) ui.DataResult {
	switch g := f.got; {
	case g.Known:
		return ui.DataResult{State: ui.DataReady, Value: g.Value, Since: g.Since}
	case g.Unavailable != "":
		return ui.DataResult{State: ui.DataUnavailable, Error: "plugin " + pluginName + ": " + g.Unavailable}
	case g.Error != "":
		return ui.DataResult{State: ui.DataError, Error: "plugin " + pluginName + ": " + g.Error}
	}
	return ui.DataResult{State: ui.DataPending}
}

// trouble is why there is no newer value than the one shown, or "".
func (f *function) trouble() string {
	switch {
	case f.got.Unavailable != "":
		return "The data of " + f.name + " is not up to date: " + f.got.Unavailable
	case f.got.Error != "":
		return "The data of " + f.name + " is not up to date: " + f.got.Error
	}
	return "Some of the data is being computed again"
}

// followFunctions holds the results that reqs name, by their keys, and when they
// are all lets go of those that they do not name any more.
func (in *inputs) followFunctions(reqs []ui.SourceRequest, all bool) {
	if in.m.cfg.Functions == nil {
		return
	}
	was := in.fns
	in.fns, in.fnKeys = map[string]*function{}, map[string]string{}
	for _, r := range reqs {
		if r.Kind != "fn" || r.Failed != nil || r.Skip {
			continue
		}
		in.fnKeys[r.Name] = r.Key
		if in.fns[r.Key] != nil {
			continue
		}
		call := plugin.DataCall{Plugin: in.req.Plugin, Context: in.req.Context, Fn: in.plugin.function(r.Fn), Args: r.Args}
		if t := in.req.Target; t != nil {
			call.Shown = t.GVR
		}
		if call.Fn.DependsOn == types.DataFunctionDependsOnObject && in.object != nil && len(in.object.recs) > 0 {
			rec, t := in.object.recs[0], in.req.Target
			call.Target = &plugin.Target{GVR: t.GVR, Namespace: rec.Namespace, Name: rec.Name, UID: rec.UID, ResourceVersion: rec.ResourceVersion}
		}
		f := was[r.Key]
		if f != nil && f.of(call.Target) {
			f.watch.Retarget(call.Target)
			delete(was, r.Key)
		} else {
			f = &function{name: r.Fn, watch: in.m.cfg.Functions.Watch(call, in.pokes(changedData)), target: call.Target}
		}
		f.look()
		in.fns[r.Key] = f
	}
	for key, f := range was {
		if all {
			f.watch.Close()
		} else {
			in.fns[key] = f
		}
	}
}

// askAgain has the data functions called and the metrics asked for again that an
// action named since the last time.
func (in *inputs) askAgain() {
	in.m.mu.Lock()
	again := in.again
	in.again = nil
	in.m.mu.Unlock()
	for name, key := range in.fnKeys {
		if f := in.fns[key]; f != nil && (again[""] || again[name]) {
			f.watch.Refresh()
		}
	}
	named := map[string]bool{}
	for name, key := range in.metricFor {
		named[key] = again[name]
	}
	for key, h := range in.metrics {
		if again[""] || named[key] {
			h.again()
		}
	}
}

// wantFunctions tells whether some window shows the panel: nothing is computed
// for one that is hidden.
func (in *inputs) wantFunctions(wants bool) {
	if in.wants == wants {
		return
	}
	in.wants = wants
	for _, f := range in.fns {
		f.watch.Want(wants)
	}
}
