package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// PluginsField is the top-level field that holds plugin enricher output,
// one entry per plugin under its PluginKey: plugins.<key>.<field>. On the
// realtime path it is the "plugins" CEL variable; on the old list path it is
// written into the object the webview receives.
const PluginsField = "plugins"

// PluginKey is a plugin's entry under PluginsField: its name in camelCase,
// so "cert-manager" is plugins.certManager.
func PluginKey(name string) string {
	var b strings.Builder
	upper := false
	for _, r := range name {
		if r == '-' {
			upper = true
			continue
		}
		if upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(r)
	}
	return b.String()
}

// EnrichRuntime is the part of WasmRuntime PluginEnricher uses.
type EnrichRuntime interface {
	EnqueueEnrich(key, contextName, gvr string, object []byte, then func(out []byte, err error)) bool
	State() (active bool, reason string)
}

// OldPathBudget is how long the old list path may wait for one plugin's
// enricher in total during a burst of calls, such as one list response.
// An idle plugin answers a 5 KB pod in about 1.2 ms, so a list of up to
// about 80 pods normally gets every cell inline.
const OldPathBudget = 100 * time.Millisecond

// The wait allowance refills at 1/budgetRefill of real time.
const budgetRefill = 10

// PluginEnricher runs a plugin enricher on the old list path
// (resource.Enricher), which calls enrichers per object on list and watch.
// It goes through the plugin's executor like every other call, so a looping
// guest is stopped at its deadline and degrades the plugin, after which it
// is skipped.
//
// The old path's responses never wait on the plugin for more than Budget in
// total: objects wait for the executor while the allowance lasts, then go
// out with the plugin's cells blank while their calls run in the
// background. A result that arrives after its object went out is cached (by
// uid and resourceVersion) and, if that is still the newest version seen,
// handed to OnLate with the output set, so the cells fill in. The output is
// written to plugins.<key>, never merged into the object.
type PluginEnricher struct {
	Runtime    EnrichRuntime
	GVR        string
	PluginName string
	Ctx        context.Context
	// Inline wait allowance per burst; 0 means OldPathBudget.
	Budget time.Duration
	// Receives, on its own goroutine, a copy of an object whose output
	// arrived late, with the output set. May be nil.
	OnLate func(contextName string, obj *unstructured.Unstructured)

	mu         sync.Mutex
	cache      map[string]cachedOutput
	seen       map[string]string
	inflight   map[string]*inflightCall
	allowance  time.Duration
	lastRefill time.Time
}

type cachedOutput struct {
	rv    string
	value any
}

const maxCachedOutputs = 10_000

func (e *PluginEnricher) GetPluginName() string { return e.PluginName }

func (e *PluginEnricher) Enrich(contextName string, obj *unstructured.Unstructured) error {
	if active, _ := e.Runtime.State(); !active {
		return nil
	}
	ctx := e.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	uid, rv := string(obj.GetUID()), obj.GetResourceVersion()
	key := PluginKey(e.PluginName)
	e.markSeen(uid, rv)
	if v, ok := e.cached(uid, rv); ok {
		setPluginOutput(obj.Object, key, v)
		return nil
	}

	plain := make(map[string]any, len(obj.Object))
	for k, v := range obj.Object {
		if k != PluginsField {
			plain[k] = v
		}
	}
	objJSON, err := json.Marshal(plain)
	if err != nil {
		slox.Warn(ctx, "plugin enricher: marshal failed", "plugin", e.PluginName, "gvr", e.GVR, "error", err)
		return nil
	}

	call, started := e.join(uid, rv)
	if started {
		ok := e.Runtime.EnqueueEnrich("old-path/"+e.GVR+"/"+uid+"@"+rv, contextName, e.GVR, objJSON, func(out []byte, err error) {
			e.finish(ctx, contextName, call, uid, rv, out, err)
		})
		if !ok {
			e.finish(ctx, contextName, call, uid, rv, nil, ErrClosed)
			return nil
		}
	}

	if wait := e.takeAllowance(); wait >= minInlineWait {
		start := time.Now()
		timer := time.NewTimer(wait)
		select {
		case <-call.done:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		e.spend(time.Since(start))
	}
	call.mu.Lock()
	defer call.mu.Unlock()
	if call.finished {
		setPluginOutput(obj.Object, key, call.value)
	} else if call.snap == nil {
		call.snap = obj.DeepCopy()
	}
	return nil
}

// Below this, an object does not wait at all: its call is queued and the
// result goes to OnLate.
const minInlineWait = time.Millisecond

// inflightCall is the one guest call for an object version, shared by every
// Enrich of that version while it is queued or running.
type inflightCall struct {
	done     chan struct{}
	mu       sync.Mutex
	finished bool
	value    any
	// Set once a caller went out without the result: push it on completion.
	snap *unstructured.Unstructured
}

func (e *PluginEnricher) join(uid, rv string) (*inflightCall, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := uid + "@" + rv
	if c, ok := e.inflight[k]; ok && uid != "" && rv != "" {
		return c, false
	}
	c := &inflightCall{done: make(chan struct{})}
	if uid != "" && rv != "" {
		if e.inflight == nil {
			e.inflight = map[string]*inflightCall{}
		}
		e.inflight[k] = c
	}
	return c, true
}

func (e *PluginEnricher) finish(ctx context.Context, contextName string, call *inflightCall, uid, rv string, out []byte, err error) {
	var value any
	if err == nil {
		if value, err = decodeOutput(out); err != nil {
			slox.Warn(ctx, "plugin enricher: output does not decode", "plugin", e.PluginName, "gvr", e.GVR, "error", err)
		}
	} else if !errors.Is(err, ErrDegraded) && !errors.Is(err, ErrClosed) {
		slox.Debug(ctx, "plugin enricher: call failed", "plugin", e.PluginName, "gvr", e.GVR, "error", err)
	}
	if err == nil {
		e.store(uid, rv, value)
	}
	e.mu.Lock()
	if e.inflight[uid+"@"+rv] == call {
		delete(e.inflight, uid+"@"+rv)
	}
	e.mu.Unlock()

	call.mu.Lock()
	call.finished, call.value = err == nil, value
	snap := call.snap
	call.mu.Unlock()
	close(call.done)

	if snap == nil || err != nil || value == nil || e.OnLate == nil || !e.isLatest(uid, rv) {
		return
	}
	setPluginOutput(snap.Object, PluginKey(e.PluginName), value)
	go e.OnLate(contextName, snap)
}

// takeAllowance is how long the caller may wait: what is left of the
// budget after refilling it for the time since the last call.
func (e *PluginEnricher) takeAllowance() time.Duration {
	budget := e.Budget
	if budget <= 0 {
		budget = OldPathBudget
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lastRefill.IsZero() {
		e.allowance = budget
	} else {
		e.allowance = min(budget, e.allowance+now.Sub(e.lastRefill)/budgetRefill)
	}
	e.lastRefill = now
	return e.allowance
}

func (e *PluginEnricher) spend(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.allowance = max(0, e.allowance-d)
}

func (e *PluginEnricher) markSeen(uid, rv string) {
	if uid == "" || rv == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen == nil || len(e.seen) >= maxCachedOutputs {
		e.seen = map[string]string{}
	}
	e.seen[uid] = rv
}

func (e *PluginEnricher) isLatest(uid, rv string) bool {
	if uid == "" || rv == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen[uid] == rv
}

func (e *PluginEnricher) cached(uid, rv string) (any, bool) {
	if uid == "" || rv == "" {
		return nil, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.cache[uid]
	if !ok || c.rv != rv {
		return nil, false
	}
	return c.value, true
}

func (e *PluginEnricher) store(uid, rv string, value any) {
	if uid == "" || rv == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cache == nil || len(e.cache) >= maxCachedOutputs {
		e.cache = map[string]cachedOutput{}
	}
	e.cache[uid] = cachedOutput{rv: rv, value: value}
}

// decodeOutput decodes a plugin's JSON output, keeping integers exact.
func decodeOutput(out []byte) (any, error) {
	if len(out) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeNumbers(v), nil
}

// normalizeNumbers turns json.Number into int64 or float64, the types the
// CEL bindings and unstructured helpers expect.
func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, item := range t {
			t[k] = normalizeNumbers(item)
		}
	case []any:
		for i, item := range t {
			t[i] = normalizeNumbers(item)
		}
	}
	return v
}

func setPluginOutput(obj map[string]any, key string, value any) {
	if value == nil {
		return
	}
	plugins, _ := obj[PluginsField].(map[string]any)
	if plugins == nil {
		plugins = map[string]any{}
		obj[PluginsField] = plugins
	}
	plugins[key] = value
}
