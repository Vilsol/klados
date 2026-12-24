package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// actionEffect is what RunAction knows of a kind of action. What an action
// changes is decided here, not by what the template says of it.
//
// RunAction does the rest around run, which cannot forget it: the read-only
// check, the verbs, the question, once per click, what an outage or a timeout
// means, the log, and what a template sees of the answer. What only run can do,
// TestActionEffects_KeepTheirPromises asks of every effect that changes the
// cluster: each call goes through the ctx it is given, and it changes only the
// object the user saw, by the UID in the call (actionCall.targetUID), or none
// when there was none (creates).
type actionEffect struct {
	// what names it in messages and as the write of cluster.Request.
	what string
	// acts: the server does it, so an invocation runs it once. The rest is
	// the frontend's to perform.
	acts bool
	// mutates: it changes the cluster. Of an effect that does not say so every
	// write is refused, on any cluster.
	mutates func(*ui.ResolvedAction) bool
	// oneWrite: the last call it makes is the only one that changes something.
	// So nothing happened when the cluster turned unavailable before that call.
	// Without it, whatever began and did not answer may have happened, as with
	// a plugin's code.
	oneWrite bool
	// says tells the user who is asked what will happen, in the host's words.
	says func(*checkedAction) ConfirmEffect
	// verbs the plugin must have declared on the target's kind.
	verbs func(*ui.ResolvedAction) []string
	// cannot refuses what klados cannot do, or does not do for a plugin.
	cannot func(*checkedAction) error
	// look reads what says and run have to know, as the last of the checks.
	look func(ctx context.Context, s *PluginService, c *checkedAction) error
	// run does it; nil while klados cannot. An *ActionRefusal says that
	// nothing was done.
	run func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error)
}

// actionCall is an action that passed every check.
type actionCall struct {
	*checkedAction
	// Context is the id of the cluster.
	Context    string
	Invocation string
	// request and subject are for an operation that it goes on as.
	request *ActionRequest
	subject string
}

// ActionOutcome is what running an action came to.
type ActionOutcome struct {
	// Sent: it was started, and nothing will tell how it ended.
	Sent bool
	// Perform is the frontend's part.
	Perform *ui.Perform
	// Data is bound as result in onSuccess. Of an effect with verbs it is the
	// target as the API server answered; the template gets of it what it may
	// see of any object (checkedAction.result).
	Data map[string]any
	// Did says in klados' words what a command changed, Message in the plugin's
	// how it went.
	Did, Message string
}

// check says what is wrong with an effect, "" for nothing.
func (e actionEffect) check() string {
	switch {
	case e.what == "":
		return "it has no name"
	case e.mutates == nil && (e.verbs != nil || e.oneWrite):
		return "it does not say that it changes the cluster"
	case e.mutates != nil && (!e.acts || e.says == nil):
		return "it changes the cluster, and does not say that the server does it, or what"
	}
	return ""
}

// effectTable stops klados at its start when an effect does not say what
// RunAction must know of it.
func effectTable(effects map[string]actionEffect) map[string]actionEffect {
	for kind, e := range effects {
		if why := e.check(); why != "" {
			panic(fmt.Sprintf("the effect of %s actions: %s", kind, why))
		}
	}
	return effects
}

func always(*ui.ResolvedAction) bool { return true }

func verbs(v ...string) func(*ui.ResolvedAction) []string {
	return func(*ui.ResolvedAction) []string { return v }
}

// actionEffects is the one place that says what an action of each kind does.
// Those without run are refused as not supported yet, after every check:
// download is T26's (docs/PLUGIN_UI.md, 14.3).
var actionEffects = effectTable(map[string]actionEffect{
	"open":      {what: "opening an object", run: perform},
	"navigate":  {what: "navigating", run: perform},
	"copy":      {what: "copying", run: perform},
	"external":  {what: "opening a link", run: perform},
	"refresh":   {what: "refreshing", run: refreshSources},
	"dialog":    {what: "opening a dialog", run: perform},
	"openPanel": {what: "opening a panel", cannot: panelLimits, run: perform},
	"download":  {what: "downloading"},
	"command": {
		what: "running a plugin command", acts: true, cannot: commandLimits, run: runCommand,
		mutates: func(a *ui.ResolvedAction) bool { return a.Mutates }, says: saysCommand,
	},
	"patch":  {what: "patching an object", acts: true, mutates: always, oneWrite: true, says: saysPatch, verbs: verbs("patch"), cannot: limits, run: writeTarget},
	"delete": {what: "deleting an object", acts: true, mutates: always, oneWrite: true, says: saysDelete, verbs: verbs("delete"), cannot: limits, run: writeTarget},
	"apply": {
		what: "applying an object", acts: true, mutates: always, oneWrite: true, says: saysApply, cannot: limits, run: writeTarget,
		verbs: func(a *ui.ResolvedAction) []string {
			if a.Effect.Apply != nil && a.Effect.Apply.Mode == "serverSide" {
				return []string{"create", "patch"}
			}
			return []string{"create"}
		},
	},
	"saveSettings": {what: "saving settings", acts: true, run: saveSettings},
})

func (e actionEffect) changes(a *ui.ResolvedAction) bool { return e.mutates != nil && e.mutates(a) }

// asked is the effect as the question tells it.
func (e actionEffect) asked(c *checkedAction) ConfirmEffect {
	out := ConfirmEffect{Text: strings.ToUpper(e.what[:1]) + e.what[1:] + "."}
	if e.says != nil {
		out = e.says(c)
	}
	out.Kind = c.act.Kind
	return out
}

func saysPatch(c *checkedAction) ConfirmEffect {
	p, why := c.act.Effect.Patch, ""
	switch u := c.undoOf; {
	case u == nil:
	case u.restores:
		why = ", to undo what was just done"
	default:
		why = ". It is another change, which the plugin calls undo"
	}
	return ConfirmEffect{
		Text:  fmt.Sprintf("Changes the %s with a %s patch%s.", orWords(p.Subresource, "object"), p.Type, why),
		Count: 1, Mode: p.Type, Subresource: p.Subresource,
	}
}

func saysDelete(c *checkedAction) ConfirmEffect {
	p := c.act.Effect.Delete.Propagation
	text := "Deletes the object, and then everything that it owns."
	switch p {
	case "foreground":
		text = "Deletes everything that the object owns, and then the object."
	case "orphan":
		text = "Deletes the object, and leaves what it owns."
	}
	return ConfirmEffect{Text: text, Count: 1, Propagation: p}
}

func saysApply(c *checkedAction) ConfirmEffect {
	text := "Changes the object, which exists, with a server-side apply."
	if c.creates {
		text = "Creates the object, which does not exist yet."
	}
	return ConfirmEffect{Text: text, Count: 1, Mode: c.act.Effect.Apply.Mode, Creates: c.creates}
}

func saysCommand(c *checkedAction) ConfirmEffect {
	text := "Runs the plugin's own code. While it runs, klados refuses every change that it tries."
	if c.mutates {
		text = "Runs the plugin's own code. The plugin has no permission to change anything."
		if what := mayChange(c.manifest.Permissions); what != "" {
			text = "Runs the plugin's own code, which may change all that the plugin has permission for: " + what + "."
		}
	}
	return ConfirmEffect{Text: text, Command: c.act.Effect.Command}
}

// mayChange says what a plugin has permission to change, "" for nothing, and what
// it may delete first: "pods (create, delete), deployments.apps (patch)".
func mayChange(p *types.Permissions) string {
	const most = 12
	if p == nil {
		p = &types.Permissions{}
	}
	all := []string{"create", "update", "patch", "delete"}
	by := map[string][]string{}
	for _, r := range p.Resources {
		kind := schema.GroupResource{Group: strings.TrimSuffix(r.Group, "core"), Resource: r.Resource}.String()
		for _, v := range r.Verbs {
			if slices.Contains(all, string(v)) {
				by[kind] = appendNew(by[kind], string(v))
			}
		}
	}
	kinds := slices.Sorted(maps.Keys(by))
	trueFirst(kinds, func(k string) bool { return slices.Contains(by[k], "delete") })
	in := func(verbs []string) string {
		return " (" + strings.Join(slices.DeleteFunc(slices.Clone(all), func(v string) bool { return !slices.Contains(verbs, v) }), ", ") + ")"
	}
	var out, others []string
	for i, k := range kinds {
		if i < most {
			out = append(out, called(k)+in(by[k]))
			continue
		}
		for _, v := range by[k] {
			others = appendNew(others, v)
		}
	}
	if n := len(kinds) - most; n > 0 {
		out = append(out, fmt.Sprintf("%d other kinds%s", n, in(others)))
	}
	if p.Exec != nil && *p.Exec {
		out = append(out, "what a shell in any pod can")
	}
	return strings.Join(out, ", ")
}

func perform(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
	p := c.act.Effect.Perform
	return ActionOutcome{Perform: &p}, nil
}

// panelLimits: logs and shells are what the manifest must ask for, wherever they
// open.
func panelLimits(c *checkedAction) error {
	panel := c.act.Effect.Panel
	if c.plugin == ui.App {
		if !c.opens(panel) {
			return refusal(RefusedPermission, "klados' own views do not open %s", panel)
		}
		return nil
	}
	p := c.manifest.Permissions
	if p == nil {
		p = &types.Permissions{}
	}
	if flag, needed := map[string]*bool{"logs": p.Logs, "terminal": p.Exec}[panel]; needed && (flag == nil || !*flag) {
		return refusal(RefusedPermission, "plugin %q did not declare that it opens %s", c.plugin, panel)
	}
	return nil
}

func refreshSources(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
	c.shown.Live.Refresh(c.act.Effect.Refresh)
	return ActionOutcome{}, nil
}

// commandLimits: a module without plugin_action runs a command as the command
// palette does. That tells the guest its cluster and nothing else, so a command
// that was shown for an object, or with values, does not run: it would act on
// something the user was not shown.
func commandLimits(c *checkedAction) error {
	if c.runtime == nil {
		if e := c.manifest.Extensions; e == nil || e.Enrichers == nil {
			return refusal(RefusedPlugin, "plugin %q has no module that could run a command", c.plugin)
		}
		return refusal(RefusedPlugin, "plugin %q is still starting. Nothing was done; try again in a moment", c.plugin)
	}
	if e := c.act.Effect; c.runtime.HasAction() || c.act.Target == nil && len(e.Args) == 0 && !e.HasInput {
		return nil
	}
	return refusal(RefusedUnsupported, "plugin %q cannot be told which object, arguments or form values a command is for: it was built with an older klados plugin SDK (no plugin_action)", c.plugin)
}

func runCommand(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	e := c.act.Effect
	if !c.runtime.HasAction() {
		if err := c.runtime.RunCommand(c.Context, e.Command, c.mutates, s.saysBusy(c.plugin, e.Command)); err != nil {
			return ActionOutcome{}, refusal(RefusedPlugin, "%s", err)
		}
		return ActionOutcome{Sent: true}, nil
	}
	call := plugin.ActionCall{ID: e.Command, Invocation: c.Invocation, Context: c.Context, Mutates: c.mutates, Args: e.Args, Input: e.Input, Writes: c.writes}
	if t := c.act.Target; t != nil {
		call.Target = &plugin.Target{GVR: t.GVR, Namespace: t.Namespace, Name: t.Name, UID: c.targetUID, ResourceVersion: c.targetVersion}
	}
	call.Settings, _ = s.GetPluginSettings(c.plugin)
	ans, err := c.runtime.Action(ctx, call)
	switch {
	case plugin.NotRun(err) && errors.Is(err, context.DeadlineExceeded):
		return ActionOutcome{}, refusal(RefusedBusy, "plugin %q is busy; nothing was done", c.plugin)
	case plugin.NotRun(err):
		return ActionOutcome{}, refusal(RefusedPlugin, "plugin %q did not run it: %s", c.plugin, err)
	}
	if err == nil && ans.Operation != nil {
		return ActionOutcome{}, s.goOn(c, call, ans)
	}
	s.invalidateFunctions(c.plugin, ans.Refresh)
	return commandOutcome(fatesOf(c.writes.Close()), c.mutates, ans, err)
}
