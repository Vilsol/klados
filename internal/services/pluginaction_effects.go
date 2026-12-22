package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

// actionEffect is what RunAction knows of a kind of action. What an action
// changes is decided here, not by what the template says of it.
type actionEffect struct {
	// what names it in messages and as the write of cluster.Request.
	what string
	// acts: the server does it, so an invocation runs it once. The rest is
	// the frontend's to perform.
	acts    bool
	mutates func(*ui.ResolvedAction) bool
	// says tells the user who is asked what will happen, in the host's words.
	says func(*checkedAction) ConfirmEffect
	// verbs the plugin must have declared on the target's kind.
	verbs func(*ui.ResolvedAction) []string
	// cannot says why klados cannot do this one, "" when it can.
	cannot func(*ui.ResolvedAction) string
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
}

// ActionOutcome is what running an action came to.
type ActionOutcome struct {
	// Sent: it was started, and nothing will tell how it ended.
	Sent bool
	// Perform is the frontend's part.
	Perform *ui.Perform
	// Data is bound as result in onSuccess.
	Data map[string]any
}

func always(*ui.ResolvedAction) bool { return true }

func verbs(v ...string) func(*ui.ResolvedAction) []string {
	return func(*ui.ResolvedAction) []string { return v }
}

// actionEffects is the one place that says what an action of each kind does.
// Those without run are refused as not supported yet, after every check:
// patch, apply and delete are T16's (docs/PLUGIN_UI.md, 14.3), dialog T29's,
// openPanel T24's, download T26's and saveSettings T32's. A Wasm command
// with a target, arguments or form values is T18's (commandLimits).
var actionEffects = map[string]actionEffect{
	"open":      {what: "opening an object", run: perform},
	"navigate":  {what: "navigating", run: perform},
	"copy":      {what: "copying", run: perform},
	"external":  {what: "opening a link", run: perform},
	"refresh":   {what: "refreshing", run: refreshSources},
	"dialog":    {what: "opening a dialog"},
	"openPanel": {what: "opening a panel"},
	"download":  {what: "downloading"},
	"command": {
		what: "running a plugin command", acts: true, cannot: commandLimits, run: runCommand,
		mutates: func(a *ui.ResolvedAction) bool { return a.Mutates }, says: saysCommand,
	},
	"patch":  {what: "patching an object", acts: true, mutates: always, says: saysPatch, verbs: verbs("patch")},
	"delete": {what: "deleting an object", acts: true, mutates: always, says: saysDelete, verbs: verbs("delete")},
	"apply": {
		what: "applying an object", acts: true, mutates: always, says: saysApply,
		verbs: func(a *ui.ResolvedAction) []string {
			if a.Effect.Apply != nil && a.Effect.Apply.Mode == "serverSide" {
				return []string{"create", "patch"}
			}
			return []string{"create"}
		},
	},
	"saveSettings": {what: "saving settings", acts: true},
}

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
	p := c.act.Effect.Patch
	return ConfirmEffect{
		Text:  fmt.Sprintf("Changes the %s with a %s patch.", orWords(p.Subresource, "object"), p.Type),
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
	text := "Runs the plugin's own code, which cannot change the cluster."
	if c.mutates {
		text = "Runs the plugin's own code, which may change whatever the plugin has permission for."
	}
	return ConfirmEffect{Text: text, Command: c.act.Effect.Command}
}

func perform(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
	p := c.act.Effect.Perform
	return ActionOutcome{Perform: &p}, nil
}

func refreshSources(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
	c.shown.Live.Refresh(c.act.Effect.Refresh)
	return ActionOutcome{}, nil
}

// commandLimits: a Wasm command runs the way the command palette runs it. That
// call tells the guest its cluster and nothing else, so a command that was
// shown for an object, or with values, does not run: it would act on
// something the user was not shown.
func commandLimits(a *ui.ResolvedAction) string {
	switch {
	case a.Target != nil:
		return "this klados cannot tell a plugin command which object it is for yet"
	case len(a.Effect.Args) > 0 || a.Effect.HasInput:
		return "this klados cannot give a plugin command its arguments yet"
	}
	return ""
}

func runCommand(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
	if c.runtime == nil {
		return ActionOutcome{}, refusal(RefusedPlugin, "plugin %q has no running module", c.plugin)
	}
	if err := c.runtime.RunCommand(c.Context, c.act.Effect.Command, c.mutates); err != nil {
		return ActionOutcome{}, refusal(RefusedPlugin, "%s", err)
	}
	return ActionOutcome{Sent: true}, nil
}
