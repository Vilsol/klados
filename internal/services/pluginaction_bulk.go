package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// One action of a template for many rows of a table (bulkActions; docs/PLUGIN_UI.md,
// 4.10.8). Every row passes the checks of an action on it alone; one that does not
// is left out. klados always asks, one question for all, and names each object in
// it. Then it goes on as an operation of klados' own, one row after the other.

const (
	maxBulkRows = 100
	// maxFailed is of how many rows the result has the reason.
	maxFailed = 10
	// bulkChecks is how many rows are looked at at a time, and bulkCheckTime how
	// long all of them may take.
	bulkChecks    = 8
	bulkCheckTime = 30 * time.Second
)

// sharedChecks is what the rows of a bulk action have in common: each evaluation of
// the view is made once for all of them.
type sharedChecks struct {
	mu    sync.Mutex
	found map[string]foundOnce
	// read is the object that the view is about.
	read func() (map[string]any, error)
}

type foundOnce struct {
	action *ui.FoundAction
	err    error
}

func (s *sharedChecks) resolve(ctx context.Context, which, key string, row *ui.Row, find func() (*ui.FoundAction, error)) (*ui.ResolvedAction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.found[which]
	if !ok {
		f.action, f.err = find()
		s.found[which] = f
	}
	if f.err != nil {
		return nil, f.err
	}
	if !f.action.Bulk() {
		return nil, ui.ErrTakesNoRow
	}
	// The time may have gone by while other rows had their turn.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resolveTime)
	defer cancel()
	return f.action.Resolve(ctx, key, row)
}

func (s *sharedChecks) once(read func() (map[string]any, error)) func() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.read == nil {
		s.read = sync.OnceValues(read)
	}
	return s.read
}

// checkBulk checks a bulk action: each row by itself, and against what was asked of
// it, if it was.
func (s *PluginService) checkBulk(ctx context.Context, req *ActionRequest, asked *actionOffer) (*checkedAction, error) {
	ctx, cancel := context.WithTimeout(ctx, bulkCheckTime)
	defer cancel()
	lp, tmpl, shown, err := s.panelShown(req, asked)
	if err != nil {
		return nil, err
	}
	over := &actionOffer{at: s.actions.now(), shown: shown, unasked: true}
	if asked != nil {
		over.at = asked.at
	}
	shared := &sharedChecks{found: map[string]foundOnce{}}
	rows, errs := make([]*checkedAction, len(req.Rows)), make([]error, len(req.Rows))
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(bulkChecks, len(req.Rows)) {
		wg.Go(func() {
			for i := range next {
				r := *req
				r.Rows, r.Row = nil, &req.Rows[i]
				errs[i] = guarded(ctx, func() (err error) {
					rows[i], err = s.checkAction(ctx, &r, over, shared)
					return err
				})
			}
		})
	}
	for i := range req.Rows {
		next <- i
	}
	close(next)
	wg.Wait()

	c := &checkedAction{at: over.at, plugin: req.Plugin, shown: shown, manifest: lp.Manifest, allowed: s.allowed(lp), mutates: true, tokens: make([]string, len(rows))}
	agreed := 0
	taken := map[string][]*checkedAction{}
	for i, row := range rows {
		switch {
		case asked != nil && asked.rows[i] == "":
			continue // the user knows
		case asked != nil:
			agreed++
		}
		if errs[i] == nil && asked != nil && row.token() != asked.rows[i] {
			errs[i] = refusal(RefusedChanged, "it changed since you were asked")
		}
		if errs[i] == nil && !row.apart(taken[row.object()]) {
			row, errs[i] = nil, refusal(RefusedChanged, "another selected row changes the same of %s", row.objectName())
		}
		if errs[i] != nil {
			c.left = append(c.left, ConfirmLeave{Row: rowName(row, req.Rows[i]), Why: leftWhy(errs[i])})
			continue
		}
		c.bulk, c.tokens[i] = append(c.bulk, row), row.token()
		taken[row.object()] = append(taken[row.object()], row)
	}
	if len(c.bulk) == 0 {
		return nil, noneLeft(errs, len(req.Rows))
	}
	if asked == nil {
		agreed = len(c.bulk)
	}

	_, dialog, _ := strings.Cut(req.Template, "#")
	newest, ok := shown.Live.Now()
	if !ok {
		return nil, refusal(RefusedRevision, "the view was closed")
	}
	b := *newest
	b.Host.Now = over.at
	f, err := ui.FindAction(ctx, tmpl, dialog, &b, req.Action)
	if err == nil {
		c.act, err = f.Asked(ctx, agreed)
	}
	if err != nil {
		return nil, resolveRefusal(err)
	}
	c.effect = actionEffect{what: c.bulk[0].effect.what + " for each selected row", acts: true, mutates: always, says: saysBulk, run: startBulk}
	return c, nil
}

// object stands for the one that a row changes.
func (c *checkedAction) object() string {
	t := c.act.Target
	return cmp.Or(c.targetUID, t.GVR+"|"+t.Namespace+"|"+t.Name)
}

// apart: c can be done after others of the same object. Each was made from what that was
// before all of them, so c must not write over what they wrote, nor be held to a version.
func (c *checkedAction) apart(others []*checkedAction) bool {
	paths := func(c *checkedAction) [][]string {
		if p := c.act.Effect.Patch; p != nil && p.Type == "merge" && p.Subresource == "" && !p.IfUnchanged {
			paths, _, _ := patchPaths(p.Type, p.Body)
			return paths
		}
		return [][]string{{}} // all of it
	}
	return !slices.ContainsFunc(others, func(o *checkedAction) bool { return overlap(paths(c), paths(o)) })
}

// objects are the first rows of each object.
func (c *checkedAction) objects() (out []*checkedAction) {
	for _, row := range c.bulk {
		if !slices.ContainsFunc(out, func(o *checkedAction) bool { return o.object() == row.object() }) {
			out = append(out, row)
		}
	}
	return out
}

// guarded: what panics for one row ends that row, and not klados.
func guarded(ctx context.Context, do func() error) error {
	_, err := caught.Do(ctx, "a row of a bulk action", func() (struct{}, error) { return struct{}{}, do() })
	return err
}

// noneLeft is why nothing can be done to any row: what is in the way of the first
// that says so.
func noneLeft(errs []error, n int) error {
	for _, err := range errs {
		if e, ok := errors.AsType[*ActionRefusal](err); ok && n > 1 {
			return &ActionRefusal{Code: e.Code, Message: fmt.Sprintf("none of the %d rows can be changed: %s", n, leftWhy(err))}
		}
		if err != nil {
			return err
		}
	}
	return refusal(RefusedChanged, "none of the rows is as it was when you were asked")
}

// leftWhy is why a row is left out, in klados' words: those of the template stand in
// quotes among them.
func leftWhy(err error) string {
	res := failure(err)
	switch says := plainLine(res.Message, 150); res.Refusal {
	case RefusedDisabled:
		return "it is off: " + strconv.Quote(says)
	case RefusedEvaluation:
		return "the template failed: " + strconv.Quote(says)
	}
	return plainLine(res.Message, 300)
}

// rowName is what the user knows a row by.
func rowName(c *checkedAction, row ActionRow) string {
	if c != nil && c.act != nil && c.act.Target != nil {
		return c.objectName()
	}
	name := row.Name
	if row.Namespace != "" {
		name = row.Namespace + "/" + name
	}
	return called(orWords(name, row.Key))
}

func (c *checkedAction) objectName() string {
	t := c.target()
	name := t.Name
	if t.Namespace != "" {
		name = t.Namespace + "/" + name
	}
	return plainLine(orWords(t.Kind, t.GVR[strings.LastIndexByte(t.GVR, '.')+1:]), 100) + " " + called(name)
}

// askedOfMany tells which objects a bulk action is about.
func (c *checkedAction) askedOfMany(out *ActionConfirmation) {
	out.LeftOut = c.left
	objects := c.objects()
	if len(objects) == 1 {
		out.Target, out.TargetUID = objects[0].target(), objects[0].targetUID
		return
	}
	for _, row := range objects {
		out.Objects = append(out.Objects, row.objectName())
	}
}

func saysBulk(c *checkedAction) ConfirmEffect {
	one := c.bulk[0]
	out := one.effect.says(one)
	out.Count = len(c.objects())
	if out.Count == 1 {
		return out
	}
	switch e := one.act.Effect; {
	case e.Patch != nil:
		what := "Changes each object"
		if e.Patch.Subresource != "" {
			what = "Changes the " + e.Patch.Subresource + " of each object"
		}
		out.Text = what + " with a " + e.Patch.Type + " patch, one after the other."
	case e.Delete != nil:
		out.Text = map[string]string{
			"foreground": "Deletes everything that each object owns, and then the object, one after the other.",
			"orphan":     "Deletes each object, and leaves what it owns, one after the other.",
		}[e.Delete.Propagation]
		out.Text = orWords(out.Text, "Deletes each object, and then everything that it owns, one after the other.")
	case e.Apply.Mode == "serverSide":
		out.Text = "Applies each object, one after the other: creates it, or changes the one that exists."
	default:
		out.Text = "Creates each object, none of which exists yet, one after the other."
	}
	return out
}

// startBulk goes on with the rows as an operation. The click is answered with it.
func startBulk(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	ctx, cancel := context.WithCancel(s.ctx)
	op := s.ownOperation(c, orWords(plainLine(c.act.Label, 100), c.act.ID), cancel)
	op.Plugin, op.Title = c.plugin, pluginLabel(c.manifest)
	if c.plugin == ui.App {
		op.Title = "klados"
	}
	s.beginOperation(op)
	go func() {
		defer cancel()
		res, err := caught.Do(s.ctx, "a bulk action", func() (ActionResult, error) {
			return s.runBulk(ctx, c, func(done int, did string) {
				s.changeOperation(op.ID, func(op *operation) {
					part := float64(done) / float64(len(c.bulk))
					op.Steps, op.Fraction, op.Did = done, &part, did
				})
			}), nil
		})
		if err != nil {
			res = ActionResult{Status: ActionUncertain, Message: "Nobody knows how far it came: " + err.Error()}
		}
		op.ended(res)
	}()
	return ActionOutcome{}, nil
}

func (s *PluginService) runBulk(ctx context.Context, c *actionCall, tell func(done int, did string)) ActionResult {
	res, done, ok, changed := ActionResult{Status: ActionDone}, 0, 0, map[string]int{}
	var failed, rest, kinds []string
	seen := map[string]bool{}
	for _, l := range c.left {
		// The user was told that it would be done.
		res.Status, failed = ActionFailed, append(failed, l.Row+": "+l.Why)
	}
	did := func() string {
		var out []string
		for _, kind := range kinds {
			out = append(out, fmt.Sprintf("%d %s", changed[kind], kind))
		}
		if len(out) == 0 {
			return "Nothing was changed"
		}
		return orWords(map[string]string{"delete": "Deleted ", "apply": "Applied "}[c.bulk[0].act.Kind], "Changed ") + strings.Join(out, ", ")
	}
	for i, row := range c.bulk {
		if ctx.Err() != nil {
			res.Status = ActionCancelled
			rest = append(rest, fmt.Sprintf("the last %d (cancelled)", len(c.bulk)-i))
			break
		}
		if _, err := s.runningPlugin(c.plugin); err != nil {
			res.Status = ActionFailed
			rest = append(rest, fmt.Sprintf("the last %d: %s", len(c.bulk)-i, err))
			break
		}
		began, r := time.Now(), *c.request
		r.Rows = nil
		err := guarded(ctx, func() error {
			_, err := Ask(context.WithoutCancel(ctx), s.appService, cluster.Request{Context: c.Context, Write: row.effect.what}, func(ctx context.Context, id string) (ActionOutcome, error) {
				return row.effect.run(ctx, s, &actionCall{checkedAction: row, Context: id, Invocation: c.Invocation, request: &r, subject: c.subject})
			})
			return err
		})
		one := ActionResult{Status: ActionDone}
		if err != nil {
			one = failure(row.uncertain(err))
		}
		s.logAction(s.ctx, false, &r, row, one, began)
		done++
		if err == nil {
			ok++
			if kind := row.kind().Resource; !seen[row.object()] {
				seen[row.object()] = true
				if changed[kind]++; changed[kind] == 1 {
					kinds = append(kinds, kind)
				}
			}
			tell(done, did())
			continue
		}
		failed = append(failed, row.objectName()+": "+one.Message)
		if one.Status == ActionUncertain || res.Status == ActionDone {
			res.Status = one.Status
		}
		if one.Refusal == RefusedReadOnly || one.Refusal == RefusedUnavailable || one.Refusal == RefusedContext {
			if left := len(c.bulk) - i - 1; left > 0 {
				rest = append(rest, fmt.Sprintf("the last %d (not tried)", left))
			}
			break
		}
		tell(done, did())
	}
	if res.Status == ActionRefused && len(kinds) > 0 {
		res.Status = ActionFailed // something was done
	}
	says, cancel := context.WithTimeout(s.ctx, resolveTime)
	defer cancel()
	c.act.DoneTo(ok)
	success := c.act.Succeeded(says, nil)
	if ok > 0 && len(success.Refresh) > 0 {
		c.shown.Live.Refresh(success.Refresh)
	}
	if more := len(failed) - maxFailed; more > 0 {
		failed, rest = failed[:maxFailed], append([]string{fmt.Sprintf("and %d more", more)}, rest...)
	}
	if len(failed) > 0 {
		rest = append([]string{plainText(strings.Join(failed, "; "), 1700)}, rest...)
	}
	if len(rest) > 0 {
		res.Message = did() + ". Not done: " + strings.Join(rest, "; ")
		return res
	}
	res.Success.Toast = did()
	if text := plainLine(success.Toast, 300); text != "" {
		res.Success.Toast += ". The plugin says: " + text
	}
	return res
}
