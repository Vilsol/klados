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
	EnrichThen(ctx context.Context, contextName, gvr string, object []byte, then func(out []byte, err error)) ([]byte, error)
	State() (active bool, reason string)
}

// PluginEnricher runs a plugin enricher inline on the old list path
// (resource.Enricher), which still calls enrichers per object on list and
// watch. It goes through the plugin's executor like every other call, so a
// looping guest is stopped at its deadline and degrades the plugin, after
// which it is skipped. It waits at most Wait for the executor; a call that
// finishes later still fills the cache (by uid and resourceVersion), so the
// object's next list or watch event has the output without calling the
// guest again. The old path has no way to push it sooner: until then the
// plugin's cells of that object are blank. The output is written to
// plugins.<key>, never merged into the object.
type PluginEnricher struct {
	Runtime    EnrichRuntime
	GVR        string
	PluginName string
	Ctx        context.Context
	// How long one object may wait for the executor; 0 means 600ms.
	Wait time.Duration

	mu    sync.Mutex
	cache map[string]cachedOutput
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
	if v, ok := e.cached(uid, rv); ok {
		setPluginOutput(obj.Object, PluginKey(e.PluginName), v)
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
	wait := e.Wait
	if wait <= 0 {
		wait = 600 * time.Millisecond
	}
	callCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	out, err := e.Runtime.EnrichThen(callCtx, contextName, e.GVR, objJSON, func(out []byte, err error) {
		if err != nil {
			return
		}
		value, err := decodeOutput(out)
		if err != nil {
			slox.Warn(ctx, "plugin enricher: output does not decode", "plugin", e.PluginName, "gvr", e.GVR, "error", err)
			return
		}
		e.store(uid, rv, value)
	})
	if err != nil {
		if !errors.Is(err, ErrDegraded) && !errors.Is(err, ErrClosed) {
			slox.Debug(ctx, "plugin enricher: call failed", "plugin", e.PluginName, "gvr", e.GVR, "error", err)
		}
		return nil
	}
	value, ok := e.cached(uid, rv)
	if !ok {
		if value, err = decodeOutput(out); err != nil {
			return nil
		}
	}
	setPluginOutput(obj.Object, PluginKey(e.PluginName), value)
	return nil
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
