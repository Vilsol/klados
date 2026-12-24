package services

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	release "helm.sh/helm/v4/pkg/release/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// The tabs of a Helm release, which are klados' own templates (helm-*.yaml of
// package builtin): their data functions, and the actions, which the HelmService
// does and which go on as operations.

const (
	// helmTime is how long Helm waits for hooks, tests and, when it is asked to, for
	// what it changed.
	helmTime = 5 * time.Minute
	// helmKept is as much of the logs of its tests as an operation keeps, in bytes.
	helmKept = 64 << 10
	// helmTextBytes is how much text of the revisions a tab gets.
	helmTextBytes = 8 << 20
)

// helmFunctions are those of them that an action makes out of date.
var helmFunctions = []string{"helmRelease", "helmResources", "helmFailed"}

// SetHelm gives klados' own templates the Helm releases.
func (s *PluginService) SetHelm(h *HelmService) { s.helm = h }

type helmReleaseData struct {
	Revisions []helmRevision `json:"revisions"`
	Damaged   []helm.Damaged `json:"damaged"`
	// Worked is the newest revision before the latest that was deployed, 0 for none.
	Worked      int       `json:"worked"`
	First       time.Time `json:"first,omitzero"`
	Description string    `json:"chartDescription"`
	Home        string    `json:"home"`
	Deprecated  bool      `json:"deprecated"`
	Tests       []string  `json:"tests"`
	// What the cluster lets the user do.
	CanRollback  bool        `json:"canRollback"`
	CanUninstall bool        `json:"canUninstall"`
	CanTest      bool        `json:"canTest"`
	Action       *helmAction `json:"action"`
}

type helmRevision struct {
	Revision    int       `json:"revision"`
	Status      string    `json:"status"`
	Chart       string    `json:"chart"`
	Version     string    `json:"version"`
	AppVersion  string    `json:"appVersion"`
	Updated     time.Time `json:"updated,omitzero"`
	Description string    `json:"description"`
	Latest      bool      `json:"latest"`
	// Than is the revision to compare it with first: the one before it, or the
	// latest for the oldest.
	Than int `json:"than"`
}

// helmAction is what klados does with the release now, or did last.
type helmAction struct {
	Label  string       `json:"label"`
	Status ActionStatus `json:"status"`
	Result string       `json:"result"`
	Ended  time.Time    `json:"ended,omitzero"`
	Log    string       `json:"log"`
}

// helmFailed is what the page of a cluster says of releases that failed, in some
// namespaces or in all: how many, and the names of the first.
func (f appFunctions) helmFailed(ctx context.Context, c plugin.DataCall) (any, error) {
	const named = 5
	var args struct{ Namespaces []string }
	_ = json.Unmarshal(c.Args, &args)
	if f.s.helm == nil {
		return nil, &plugin.DataError{Message: "there is no Helm"}
	}
	failed, err := f.s.helm.failed(cluster.ReadsOnly(cluster.FailFast(ctx)), c.Context)
	if err != nil && !apierrors.IsForbidden(err) { // who may not read Secrets is told nothing here
		return nil, &plugin.DataError{Message: plainLine(objectError(err, "the Secrets of Helm releases").Error(), 300)}
	}
	count, names := 0, []string{}
	for _, r := range failed {
		if len(args.Namespaces) > 0 && !slices.Contains(args.Namespaces, r.Namespace) {
			continue
		}
		if count++; count <= named {
			names = append(names, r.Name)
		}
	}
	return map[string]any{"count": count, "names": names}, nil
}

func (f appFunctions) helm(ctx context.Context, c plugin.DataCall) (any, error) {
	if f.s.helm == nil || c.Target == nil || c.Target.GVR != helm.VirtualGVR {
		return nil, &plugin.DataError{Message: "there is no Helm release"}
	}
	var args struct {
		Revision string
		Of       []string
		// Show: what may be secret is there. Apart: other values have other masks.
		Show, Apart bool
	}
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return nil, &plugin.DataError{Message: "the tab asks for what there is not"}
	}
	r := helmReader{f.s, cluster.ReadsOnly(cluster.FailFast(ctx)), c.Context, c.Target}
	if args.Show {
		slox.Info(ctx, "helm release values read", "context", c.Context, "namespace", c.Target.Namespace, "release", c.Target.Name, "revision", args.Revision, "what", args.Of)
	}
	switch c.Fn.Name {
	case "helmRelease":
		return r.release()
	case "helmTexts":
		return r.texts(args.Of, args.Revision, args.Show, args.Apart)
	case "helmHooks":
		return r.hooks()
	case "helmResources":
		return r.resources()
	case "helmPlan":
		return r.plan(args.Revision)
	}
	return nil, &plugin.DataError{Message: "there is no such function"}
}

// helmReader reads for the tabs of one release.
type helmReader struct {
	s      *PluginService
	ctx    context.Context
	id     string
	target *plugin.Target
}

func (r helmReader) revisions(revision int) ([]*release.Release, []helm.Damaged, error) {
	revs, damaged, err := r.s.helm.backend.Revisions(r.ctx, r.id, r.target.Namespace, r.target.Name, revision)
	if err != nil {
		return nil, nil, &plugin.DataError{Message: plainLine(objectError(err, "the Secrets of the release").Error(), 300)}
	}
	return revs, damaged, nil
}

// these are the revisions that can be read, all for "", which is at least one. With
// latest, one that cannot be read is an error if it is newer than the others.
func (r helmReader) these(revision string, latest bool) ([]*release.Release, error) {
	n, _ := strconv.Atoi(revision)
	revs, damaged, err := r.revisions(n)
	switch {
	case err != nil:
		return nil, err
	case len(revs) > 0 && (!latest || len(damaged) == 0 || damaged[0].Revision < revs[0].Version):
		return revs, nil
	case len(damaged) > 0:
		return nil, &plugin.DataError{Message: fmt.Sprintf("Secret %s holds no release that klados can read: %s", damaged[0].Secret, plainLine(damaged[0].Why, 200))}
	case n > 0:
		return nil, &plugin.DataError{Message: fmt.Sprintf("the release has no revision %d any more", n)}
	}
	return nil, &plugin.DataError{Message: "the release does not exist any more"}
}

// at is a revision, the latest for "".
func (r helmReader) at(revision string) (*release.Release, error) {
	revs, err := r.these(revision, true)
	if err != nil {
		return nil, err
	}
	return revs[0], nil
}

func revisionOf(rel *release.Release) helmRevision {
	out := helmRevision{Revision: rel.Version}
	if rel.Info != nil {
		out.Status, out.Updated, out.Description = helm.HumanStatus(string(rel.Info.Status)), rel.Info.LastDeployed, rel.Info.Description
	}
	if rel.Chart != nil && rel.Chart.Metadata != nil {
		out.Chart, out.Version, out.AppVersion = rel.Chart.Metadata.Name, rel.Chart.Metadata.Version, rel.Chart.Metadata.AppVersion
	}
	return out
}

func (r helmReader) release() (any, error) {
	revs, damaged, err := r.revisions(0)
	if err != nil {
		return nil, err
	}
	out := helmReleaseData{Revisions: []helmRevision{}, Damaged: damaged, Tests: []string{}, Action: r.s.helmAction(r.id, r.target.Namespace, r.target.Name)}
	if out.Damaged == nil {
		out.Damaged = []helm.Damaged{}
	}
	for i, rel := range revs {
		rev := revisionOf(rel)
		rev.Latest = i == 0
		rev.Than = revs[(i+1)%len(revs)].Version
		if out.Worked == 0 && i > 0 && (rev.Status == "Deployed" || rev.Status == "Superseded") {
			out.Worked = rel.Version
		}
		out.Revisions = append(out.Revisions, rev)
	}
	if len(revs) > 0 {
		latest := revs[0]
		if latest.Info != nil {
			out.First = latest.Info.FirstDeployed
		}
		if latest.Chart != nil && latest.Chart.Metadata != nil {
			m := latest.Chart.Metadata
			out.Description, out.Home, out.Deprecated = m.Description, m.Home, m.Deprecated
		}
		for _, h := range helm.HooksOf(latest, release.HookTest) {
			out.Tests = append(out.Tests, h.Name)
		}
	}
	p, err := r.s.helm.GetReleasePermissions(r.ctx, r.id, r.target.Namespace, r.target.Name)
	if err != nil {
		return nil, err
	}
	out.CanRollback, out.CanUninstall, out.CanTest = p.CanRollback, p.CanUninstall, p.CanTest
	return out, nil
}

// texts are what the revisions have, by their numbers: "values", "computed",
// "manifest" and "notes". There are dots for what may be secret, unless show. As many
// are there as helmTextBytes has room for, the newest first; left are the others.
func (r helmReader) texts(of []string, revision string, show, apart bool) (any, error) {
	mask := helm.Masked
	if show {
		mask = nil
	} else if apart {
		mask = helm.MaskedApart()
	}
	revs, err := r.these(revision, false)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	secrets := map[string]bool{}
	left := []string{}
	room := helmTextBytes
	for _, what := range of {
		out[what] = map[string]string{}
		for i, rel := range revs {
			n, text := strconv.Itoa(rel.Version), ""
			switch what {
			case "values", "computed":
				text = helm.ValuesText(rel, what == "computed", mask)
			case "manifest":
				text = helm.ManifestText(rel.Manifest, mask)
				secrets[n] = mask != nil && text != strings.TrimSpace(rel.Manifest)
			case "notes":
				if rel.Info != nil {
					text = strings.TrimSpace(rel.Info.Notes)
				}
			}
			if room -= len(text); room < 0 && i > 0 {
				left = append(left, n)
				continue
			}
			out[what][n] = text
		}
	}
	return struct {
		Texts map[string]map[string]string `json:"texts"`
		// Secrets: the manifest has values that are hidden.
		Secrets map[string]bool `json:"secrets"`
		Left    []string        `json:"left"`
	}{out, secrets, left}, nil
}

type helmHook struct {
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	APIVersion string    `json:"apiVersion"`
	Namespace  string    `json:"namespace"`
	Events     []string  `json:"events"`
	Policies   []string  `json:"policies"`
	Weight     int       `json:"weight"`
	Phase      string    `json:"phase"`
	Started    time.Time `json:"started,omitzero"`
	Completed  time.Time `json:"completed,omitzero"`
	Manifest   string    `json:"manifest"`
}

func (r helmReader) hooks() (any, error) {
	rel, err := r.at("")
	if err != nil {
		return nil, err
	}
	out := []helmHook{}
	for _, h := range rel.Hooks {
		if h == nil {
			continue
		}
		hook := helmHook{
			Name: h.Name, Kind: h.Kind, Weight: h.Weight, Events: []string{}, Policies: []string{},
			Phase: string(h.LastRun.Phase), Started: h.LastRun.StartedAt, Completed: h.LastRun.CompletedAt,
		}
		hook.Manifest = helm.ManifestText(h.Manifest, helm.Masked)
		for _, e := range h.Events {
			hook.Events = append(hook.Events, string(e))
		}
		for _, p := range h.DeletePolicies {
			hook.Policies = append(hook.Policies, string(p))
		}
		if ref, ok := helm.ObjectOf(h.Manifest, rel.Namespace); ok {
			hook.APIVersion, hook.Namespace = ref.APIVersion, ref.Namespace
		}
		out = append(out, hook)
	}
	return map[string]any{"hooks": out}, nil
}

type helmResource struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	Keep       bool   `json:"keep"`
	// State is Missing, Unknown with Why, or "" for an object that is there, which
	// has a Status.
	State  string         `json:"state"`
	Why    string         `json:"why"`
	Status map[string]any `json:"status"`
}

// helmStates keeps what it learns of the objects that it is asked for.
type helmStates struct {
	engineResourceGetter
	mu     sync.Mutex
	status map[[3]string]map[string]any
	why    map[[3]string]string
}

var errNotServed = errors.New("the cluster does not serve this kind")

func (g *helmStates) Kinds(contextName string) []helm.Kind {
	known := g.cluster.KnownResources(contextName)
	if known == nil {
		return g.engineResourceGetter.Kinds(contextName)
	}
	return kindsOf(known)
}

func (g *helmStates) serves(contextName, gvr string) bool {
	return slices.ContainsFunc(g.Kinds(contextName), func(k helm.Kind) bool { return k.GVR == gvr })
}

func (g *helmStates) ListByLabel(ctx context.Context, contextName, gvr, namespace, selector string) ([]map[string]any, error) {
	if !g.serves(contextName, gvr) {
		return nil, nil
	}
	return g.engineResourceGetter.ListByLabel(ctx, contextName, gvr, namespace, selector)
}

func (g *helmStates) Exists(ctx context.Context, contextName, gvr, namespace, name string) (bool, error) {
	obj, err := g.engine.Get(ctx, contextName, gvr, namespace, name)
	if apierrors.IsNotFound(err) {
		if g.serves(contextName, gvr) {
			return false, nil
		}
		err = errNotServed
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	key := [3]string{gvr, namespace, name}
	if err != nil {
		if g.why[key] = errNotServed.Error(); !errors.Is(err, errNotServed) {
			g.why[key] = plainLine(objectError(err, "it").Error(), 200)
		}
		return false, err
	}
	g.status[key], _ = obj["status"].(map[string]any)
	return true, nil
}

// resources are the objects of the latest revision, and what else is marked as the
// release's, as the cluster has them.
func (r helmReader) resources() (any, error) {
	h := r.s.helm
	states := &helmStates{engineResourceGetter: engineResourceGetter{engine: h.engine, cluster: h.cluster, ctx: r.ctx}, status: map[[3]string]map[string]any{}, why: map[[3]string]string{}}
	refs, err := h.backend.GetOwnedResources(r.ctx, r.id, r.target.Namespace, r.target.Name, false, states)
	if err != nil {
		return nil, &plugin.DataError{Message: plainLine(err.Error(), 300)}
	}
	out, missing, unknown := []helmResource{}, 0, 0
	for _, ref := range refs {
		key := [3]string{ref.GVR, ref.Namespace, ref.Name}
		res := helmResource{Kind: ref.Kind, APIVersion: ref.APIVersion, Namespace: ref.Namespace, Name: ref.Name, Keep: strings.EqualFold(ref.ResourcePolicy, "keep"), Status: map[string]any{}}
		switch {
		case ref.Unknown:
			unknown++
			res.State, res.Why = "Unknown", states.why[key]
		case !ref.Exists:
			missing++
			res.State = "Missing"
		}
		for _, field := range []string{"phase", "conditions", "statusDisplay", "readyDisplay"} {
			if v, ok := states.status[key][field]; ok {
				res.Status[field] = v
			}
		}
		out = append(out, res)
	}
	return map[string]any{"resources": out, "missing": missing, "unknown": unknown}, nil
}

type helmChange struct {
	What      string `json:"what"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type helmPlan struct {
	// From is the latest revision, which it is about.
	From    int          `json:"from"`
	Changes []helmChange `json:"changes"`
	Same    int          `json:"same"`
	Deleted int          `json:"deleted"`
	Kept    int          `json:"kept"`
	Hooks   []string     `json:"hooks"`
}

// plan is what a rollback to a revision does, or an uninstall for "".
func (r helmReader) plan(revision string) (*helmPlan, error) {
	from, err := r.at("")
	if err != nil {
		return nil, err
	}
	if revision == "" {
		return planOf(from, helm.UninstallChanges(from), helm.HooksOf(from, release.HookPreDelete, release.HookPostDelete)), nil
	}
	to, err := r.at(revision)
	if err != nil {
		return nil, err
	}
	return planOf(from, helm.RollbackChanges(from, to), helm.HooksOf(to, release.HookPreRollback, release.HookPostRollback)), nil
}

func planOf(from *release.Release, changes []helm.Change, hooks []*release.Hook) *helmPlan {
	p := &helmPlan{From: from.Version, Changes: []helmChange{}, Hooks: []string{}}
	for _, c := range changes {
		if c.What == "Same" {
			p.Same++
			continue
		}
		switch c.What {
		case "Delete":
			p.Deleted++
		case "Keep":
			p.Kept++
		}
		p.Changes = append(p.Changes, helmChange{c.What, c.Kind, c.Namespace, c.Name})
	}
	for _, h := range hooks {
		p.Hooks = append(p.Hooks, h.Kind+" "+h.Name)
	}
	return p
}

func (s *PluginService) helmAction(contextName, namespace, name string) *helmAction {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	for i := len(s.operations.list) - 1; i >= 0; i-- {
		op := s.operations.list[i]
		if op.Plugin == ui.App && op.Context == contextName && op.Target.GVR == helm.VirtualGVR && op.Target.Namespace == namespace && op.Target.Name == name {
			return &helmAction{op.Label, op.Status, op.Result, op.Ended, op.log}
		}
	}
	return nil
}

// helmCommand is a command on a release: verbs on resource are what the user has
// to be allowed, label names the operation, and run does it and says how it went, also when it was cancelled.
type helmCommand struct {
	what     string
	verbs    []string
	resource string
	label    func(c *actionCall) string
	says     func(c *checkedAction) string
	// whole: it cannot be cancelled.
	whole bool
	// run ends early once stop did, if it is not whole.
	run func(ctx, stop context.Context, h *HelmService, c *actionCall, t *ui.Ref) (done, log string, err error)
}

func (h helmCommand) effect() actionEffect {
	return actionEffect{
		what: h.what, acts: true, mutates: always,
		look: func(ctx context.Context, s *PluginService, c *checkedAction) error { return h.look(ctx, s, c) },
		says: func(c *checkedAction) ConfirmEffect {
			return ConfirmEffect{Text: h.says(c), Command: c.act.Effect.Command}
		},
		run: func(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) { return h.start(s, c) },
	}
}

func (h helmCommand) look(ctx context.Context, s *PluginService, c *checkedAction) error {
	t := c.act.Target
	if s.helm == nil || t == nil || t.GVR != helm.VirtualGVR {
		return refusal(RefusedUnsupported, "there is no Helm release")
	}
	id := c.shown.Request.Context
	if a := s.helmAction(id, t.Namespace, t.Name); a != nil && a.Status == ActionRunning {
		return refusal(RefusedBusy, "klados is not done with this release: %s", a.Label)
	}
	for _, verb := range h.verbs {
		if ok, err := s.helm.cluster.CheckAccess(ctx, id, t.Namespace, verb, "", h.resource); err != nil {
			return objectError(err, "what you may do")
		} else if !ok {
			return refusal(RefusedPermission, "the cluster does not let you %s %s in %s, which this needs", verb, h.resource, called(t.Namespace))
		}
	}
	latest, err := helmReader{s, ctx, id, &plugin.Target{GVR: t.GVR, Namespace: t.Namespace, Name: t.Name}}.at("")
	if err != nil {
		return refusal(RefusedObject, "%s", err)
	}
	// What the user was shown was made from this revision.
	if from, ok := c.act.Effect.Args["from"]; ok && fmt.Sprint(from) != strconv.Itoa(latest.Version) {
		return refusal(RefusedChanged, "the release is at revision %d by now. Nothing was done; look at it again", latest.Version)
	}
	c.helmTests = nil
	for _, h := range helm.HooksOf(latest, release.HookTest) {
		c.helmTests = append(c.helmTests, called(h.Name))
	}
	return nil
}

// start has it go on as an operation. The click is answered with it.
func (h helmCommand) start(s *PluginService, c *actionCall) (ActionOutcome, error) {
	stop, cancel := context.WithCancel(s.ctx)
	op := s.ownOperation(c, h.label(c), cancel)
	op.Whole = h.whole
	s.beginOperation(op)
	t := c.act.Target
	go func() {
		defer cancel()
		done, log, err := h.run(s.ctx, stop, s.helm, c, t)
		res := ActionResult{Status: ActionDone, Message: done}
		switch {
		case err != nil && done != "":
			res.Status = ActionCancelled
		case err != nil:
			res = failure(err)
			res.Message = plainText(res.Message, 2000)
		}
		s.changeOperation(op.ID, func(op *operation) { op.log = plainText(log, helmKept) })
		op.ended(res)
		s.invalidateFunctions(ui.App, helmFunctions)
	}()
	s.invalidateFunctions(ui.App, helmFunctions)
	return ActionOutcome{}, nil
}

// ownOperation is one of klados' own, which the click began.
func (s *PluginService) ownOperation(c *actionCall, label string, cancel func()) *operation {
	op := &operation{
		Operation: Operation{
			ID: rand.Text(), Plugin: ui.App, Title: "klados", Label: label, Context: c.Context, Cluster: s.clusterName(c.Context),
			Target: c.act.Target, Status: ActionRunning, Started: time.Now(),
		},
		invocation: c.Invocation, subject: c.subject, cancel: cancel,
	}
	began := *c.checkedAction
	op.ended = func(res ActionResult) { s.endOperation(op.ID, c.request, &began, res) }
	return op
}

func (s *PluginService) beginOperation(op *operation) {
	s.operations.mu.Lock()
	s.operations.list = append(s.operations.list, op)
	s.operations.mu.Unlock()
	s.appService.Emit("plugin:operations", nil)
}

func chosen(m map[string]any, name string) bool {
	v, _ := m[name].(bool)
	return v
}

func toRevision(c *checkedAction) int {
	n, _ := strconv.Atoi(fmt.Sprint(c.act.Effect.Args["revision"]))
	return n
}

var helmRollback = helmCommand{
	what: "rolling back a Helm release", verbs: rollbackVerbs, resource: "secrets", whole: true,
	label: func(c *actionCall) string {
		return fmt.Sprintf("Roll back %s to revision %d", c.act.Target.Name, toRevision(c.checkedAction))
	},
	says: func(c *checkedAction) string {
		return fmt.Sprintf("Has Helm roll %s back to revision %d.", called(c.act.Target.Name), toRevision(c))
	},
	run: func(ctx, _ context.Context, h *HelmService, c *actionCall, t *ui.Ref) (string, string, error) {
		to := toRevision(c.checkedAction)
		in := c.act.Effect.Input
		opts := HelmRollbackOpts{Wait: chosen(in, "wait"), DisableHooks: chosen(in, "noHooks"), Timeout: int(helmTime.Seconds())}
		if err := h.Rollback(ctx, c.Context, t.Namespace, t.Name, to, opts); err != nil {
			return "", "", err
		}
		done := fmt.Sprintf("Rolled back to revision %d", to)
		if !opts.Wait {
			done += ". What it changed may still be starting"
		}
		return done, "", nil
	},
}

var helmUninstall = helmCommand{
	what: "uninstalling a Helm release", verbs: []string{"delete"}, resource: "secrets", whole: true,
	label: func(c *actionCall) string { return "Uninstall " + c.act.Target.Name },
	says: func(c *checkedAction) string {
		return fmt.Sprintf("Has Helm uninstall %s.", called(c.act.Target.Name))
	},
	run: func(ctx, _ context.Context, h *HelmService, c *actionCall, t *ui.Ref) (string, string, error) {
		in := c.act.Effect.Input
		opts := HelmUninstallOpts{KeepHistory: chosen(in, "keepHistory"), DisableHooks: chosen(in, "noHooks"), Timeout: int(helmTime.Seconds())}
		if err := h.Uninstall(ctx, c.Context, t.Namespace, t.Name, opts); err != nil {
			return "", "", err
		}
		if opts.KeepHistory {
			return "Uninstalled. Its history is kept, so it can be rolled back", "", nil
		}
		return "Uninstalled", "", nil
	},
}

var helmTest = helmCommand{
	what: "running Helm tests", verbs: []string{"create"}, resource: "pods",
	label: func(c *actionCall) string { return "Test " + c.act.Target.Name },
	says: func(c *checkedAction) string {
		return fmt.Sprintf("Has Helm run the tests of %s, and waits at most 5 minutes for them: %s. What they create stays, unless the chart says otherwise.", called(c.act.Target.Name), some(c.helmTests))
	},
	run: func(ctx, stop context.Context, h *HelmService, c *actionCall, t *ui.Ref) (string, string, error) {
		res, err := h.Test(ctx, c.Context, t.Namespace, t.Name, HelmTestOpts{Timeout: int(helmTime.Seconds()), Stop: stop})
		if stop.Err() != nil && ctx.Err() == nil {
			if left := h.CleanupTestPods(ctx, c.Context, t.Namespace, t.Name); left != nil {
				return "Cancelled. Its pods may still run: " + plainLine(left.Error(), 300), res.Logs, context.Canceled
			}
			return "Cancelled, and its pods deleted", res.Logs, context.Canceled
		}
		switch {
		case err != nil:
			return "", res.Logs, err
		case res.Phase == "Failure":
			return "", res.Logs, errors.New("a test failed")
		case res.Phase == "None":
			return "", "", errors.New("the release has no tests")
		}
		return "The tests passed", res.Logs, nil
	},
}
