package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// What klados' own templates have in place of a plugin's module: the commands and
// the data functions of package builtin. A drain is the Drain tab of a node
// (docs/PLUGIN_UI.md, 6.3): the DrainService does it, and it is an Operation like
// those of plugins.

const (
	gvrNodes = "core.v1.nodes"
	// namedPods are named in a question; the tab has all of them.
	namedPods = 20
	// reportedLog is as much of a drain's log as its tab gets, in bytes.
	reportedLog = 64 << 10
)

// appEffects are the commands, by name. What a plugin's command is not told, and
// what the user is told of one, does not hold for them.
var appEffects = effectTable(map[string]actionEffect{
	"drain": {what: "draining a node", acts: true, mutates: always, look: planDrain, says: saysDrain, run: startDrain},
	"cancelDrain": {what: "cancelling a drain", acts: true, run: func(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		if err := s.drain.CancelDrain(c.Context, c.act.Target.Name); err != nil {
			return ActionOutcome{}, refusal(RefusedObject, "%s", err)
		}
		return ActionOutcome{Did: "The drain stops"}, nil
	}},
	"helmRollback":  helmRollback.effect(),
	"helmUninstall": helmUninstall.effect(),
	"helmTest":      helmTest.effect(),
})

// SetDrain gives klados' own templates the drains.
func (s *PluginService) SetDrain(d *DrainService) {
	s.drain = d
	s.functions.SetPlugin(ui.App, appFunctions{s}, func() string { return "" })
	d.OnReport(func(contextName, nodeName string) {
		s.invalidateFunctions(ui.App, []string{"drain"})
		s.drainReported(contextName, nodeName)
	})
}

// keepsEmptyDir is the user's choice on the form.
func keepsEmptyDir(c *checkedAction) bool {
	keep, _ := c.act.Effect.Input["keepEmptyDir"].(bool)
	return keep
}

func planDrain(ctx context.Context, s *PluginService, c *checkedAction) error {
	if s.drain == nil || c.act.Target == nil || c.act.Target.GVR != gvrNodes {
		return refusal(RefusedUnsupported, "there is no node to drain")
	}
	if s.drain.IsActive(c.shown.Request.Context, c.act.Target.Name) {
		return refusal(RefusedBusy, "node %s is being drained already", c.act.Target.Name)
	}
	plan, err := s.drain.Plan(ctx, c.shown.Request.Context, c.act.Target.Name)
	if err != nil {
		return objectError(err, "the list of its pods")
	}
	c.drain = &plan
	return nil
}

func saysDrain(c *checkedAction) ConfirmEffect {
	p, node := c.drain, called(c.act.Target.Name)
	n, lose := len(p.Evict), len(p.EmptyDir)
	names := make([]string, 0, min(lose, namedPods))
	for _, pod := range p.EmptyDir[:min(lose, namedPods)] {
		names = append(names, pod.Namespace+"/"+pod.Name)
	}
	if lose > namedPods {
		names = append(names, fmt.Sprintf("%d more", lose-namedPods))
	}
	pods := func(n int) string {
		return fmt.Sprintf("%d %s", n, map[bool]string{true: "pod", false: "pods"}[n == 1])
	}
	text := fmt.Sprintf("Lets no new pods onto %s, and evicts %s from it.", node, pods(n))
	switch {
	case p.Refuses != "":
		text = fmt.Sprintf("Lets no new pods onto %s, and then stops before it evicts any: %s", node, p.Refuses)
	case lose > 0 && keepsEmptyDir(c):
		text = fmt.Sprintf("Lets no new pods onto %s, and evicts %s from it. %s with emptyDir data stay there: %s.", node, pods(n-lose), pods(lose), strings.Join(names, ", "))
	case lose > 0:
		text += fmt.Sprintf(" This deletes the emptyDir data of %s: %s.", pods(lose), strings.Join(names, ", "))
	}
	return ConfirmEffect{Text: text, Command: c.act.Effect.Command}
}

// startDrain starts the drain as an operation. The click is answered with it.
func startDrain(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	node := c.act.Target.Name
	op := s.ownOperation(c, "Drain "+node, func() { _ = s.drain.CancelDrain(c.Context, node) })
	s.beginOperation(op)
	if err := s.drain.start(c.Context, node, DrainOptions{KeepEmptyDir: keepsEmptyDir(c.checkedAction), UID: c.targetUID}); err != nil {
		s.forgetOperation(op.ID)
		return ActionOutcome{}, refusal(RefusedBusy, "%s", err)
	}
	return ActionOutcome{}, nil
}

var drainStatus = map[DrainOutcome]ActionStatus{
	DrainSucceeded: ActionDone, DrainFailed: ActionFailed, DrainCancelled: ActionCancelled, DrainReadOnly: ActionFailed, DrainDisconnected: ActionFailed,
}

// drainReported brings the operation of a drain up to date. Pods that leave at
// the same time report at the same time: the report is read under the lock of the
// operations, so that an older one never comes over a newer one.
func (s *PluginService) drainReported(contextName, nodeName string) {
	running := s.runningDrain(contextName, nodeName)
	if running == nil {
		return
	}
	var r DrainReport
	s.changeOperation(running.ID, func(op *operation) {
		r, _ = s.drain.Report(contextName, nodeName)
		op.Steps = r.Gone
		if r.Pods > 0 {
			done := float64(r.Gone) / float64(r.Pods)
			op.Fraction = &done
			op.Did = fmt.Sprintf("%d of %d pods left the node", r.Gone, r.Pods)
		}
		if n := len(r.Log); n > 0 {
			op.Message = plainLine(r.Log[n-1], 300)
		}
	})
	if r.Outcome != "" {
		running.ended(ActionResult{Status: drainStatus[r.Outcome], Message: r.Message})
	}
}

func (s *PluginService) runningDrain(contextName, nodeName string) *operation {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	for _, op := range s.operations.list {
		if op.ended != nil && op.Status == ActionRunning && op.Context == contextName && op.Target.GVR == gvrNodes && op.Target.Name == nodeName {
			return op
		}
	}
	return nil
}

// appFunctions are the data functions of klados' own templates.
type appFunctions struct{ s *PluginService }

func (appFunctions) OnDegrade(func(string)) {}

// drainData is data.drain of the Drain tab.
type drainData struct {
	Known        bool           `json:"known"`
	Active       bool           `json:"active"`
	KeepEmptyDir bool           `json:"keepEmptyDir"`
	Pods         int            `json:"pods"`
	Gone         int            `json:"gone"`
	Outcome      DrainOutcome   `json:"outcome"`
	Message      string         `json:"message"`
	Left         []drainPodLeft `json:"left"`
	Log          string         `json:"log"`
	Dropped      int            `json:"dropped"`
	Plan         *drainPlanData `json:"plan"`
}

type drainPodLeft struct {
	DrainPod
	Reason string `json:"reason"`
}

func podsLeft(pods []DrainPodLeft) []drainPodLeft {
	out := make([]drainPodLeft, len(pods))
	for i, p := range pods {
		out[i] = drainPodLeft{DrainPod{p.Namespace, p.Name}, p.Reason}
	}
	return out
}

type drainPlanData struct {
	Evict    int        `json:"evict"`
	EmptyDir []DrainPod `json:"emptyDir"`
	Refuses  string     `json:"refuses"`
	// Refused are the pods that make it refuse.
	Refused []drainPodLeft `json:"refused"`
	// Problem is why nothing is known of the pods.
	Problem string `json:"problem"`
}

func (f appFunctions) Data(ctx context.Context, c plugin.DataCall, _ string) (json.RawMessage, error) {
	if strings.HasPrefix(c.Fn.Name, "helm") {
		read := f.helm
		if c.Fn.Name == "helmFailed" {
			read = f.helmFailed
		}
		out, err := read(ctx, c)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}
	if c.Fn.Name != "drain" || c.Target == nil || c.Target.GVR != gvrNodes {
		return nil, &plugin.DataError{Message: "there is no node to drain"}
	}
	r, known := f.s.drain.Report(c.Context, c.Target.Name)
	out := drainData{Known: known, Active: r.Active, KeepEmptyDir: r.KeepEmptyDir, Pods: r.Pods, Gone: r.Gone, Outcome: r.Outcome, Message: r.Message, Dropped: r.Dropped, Left: podsLeft(r.PodsLeft)}
	from, size := len(r.Log), 0
	for from > 0 && size+len(r.Log[from-1]) < reportedLog {
		from--
		size += len(r.Log[from]) + 1
	}
	out.Dropped += from
	for _, line := range r.Log[from:] {
		out.Log += line + "\n"
	}
	if !r.Active {
		out.Plan = f.plan(ctx, c)
	}
	return json.Marshal(out)
}

func (f appFunctions) plan(ctx context.Context, c plugin.DataCall) *drainPlanData {
	plan, err := f.s.drain.Plan(cluster.ReadsOnly(cluster.FailFast(ctx)), c.Context, c.Target.Name)
	out := &drainPlanData{Evict: len(plan.Evict), EmptyDir: plan.EmptyDir, Refuses: plan.Refuses, Refused: podsLeft(plan.Refused)}
	if out.EmptyDir == nil {
		out.EmptyDir = []DrainPod{}
	}
	if err != nil {
		out.Problem = plainLine(objectError(err, "the list of its pods").Error(), 300)
		if errors.Is(err, context.DeadlineExceeded) {
			out.Problem = "the cluster did not list its pods in time"
		}
	}
	return out
}
