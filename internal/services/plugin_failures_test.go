package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/resource"
)

type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type recordingHandler struct {
	mu      sync.Mutex
	records []logRecord
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler            { return h }
func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, rec)
	h.mu.Unlock()
	return nil
}

func (h *recordingHandler) failures() map[string][]logRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string][]logRecord{}
	for _, r := range h.records {
		if r.msg == "plugin failed to load" {
			out[r.attrs["plugin"]] = append(out[r.attrs["plugin"]], r)
		}
	}
	return out
}

func writePlugin(t *testing.T, dir string, manifest any) {
	t.Helper()
	testza.AssertNoError(t, os.MkdirAll(dir, 0o755))
	data, ok := manifest.([]byte)
	if !ok {
		var err error
		data, err = json.Marshal(manifest)
		testza.AssertNoError(t, err)
	}
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644))
}

func baseManifest(name string, extra map[string]any) map[string]any {
	m := map[string]any{
		"schemaVersion":  1,
		"name":           name,
		"version":        "1.2.3",
		"displayName":    "Plugin " + name,
		"minHostVersion": "1.0.0",
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func column(id, gvr string) map[string]any {
	c := map[string]any{"id": id, "label": id, "component": "cell.js", "expr": "metadata.name"}
	if gvr != "" {
		c["gvr"] = gvr
	}
	return c
}

var podGet = map[string]any{"resources": []any{map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get"}}}}

// Every way a plugin can fail to load leaves it in the plugin list, errored,
// with one message saying why, and one "plugin failed to load" log line.
func TestPluginsThatFailToLoadStayListed(t *testing.T) {
	svc, _ := newTestPluginService(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	xdg.Reload()
	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(pluginsDir) })

	testza.AssertNoError(t, os.CopyFS(pluginsDir, os.DirFS(filepath.Join("..", "plugin", "testdata", "installed"))))
	writePlugin(t, filepath.Join(pluginsDir, "nogvr"), baseManifest("nogvr", map[string]any{
		"extensions": map[string]any{"listColumns": []any{column("ok", "core.v1.pods"), column("bad", "")}},
	}))
	writePlugin(t, filepath.Join(pluginsDir, "unparseable"), []byte(`{"name": "unparseable",`))
	writePlugin(t, filepath.Join(pluginsDir, "dupcol"), baseManifest("dupcol", map[string]any{
		"extensions": map[string]any{"listColumns": []any{column("c", "core.v1.pods"), column("c", "core.v1.pods")}},
	}))
	writePlugin(t, filepath.Join(pluginsDir, "nowasm"), baseManifest("nowasm", map[string]any{
		"permissions": podGet,
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "dist/plugin.wasm", "gvrs": []any{"core.v1.pods"}}},
	}))
	trapDir := filepath.Join(pluginsDir, "trapinit")
	writePlugin(t, trapDir, baseManifest("trapinit", map[string]any{
		"permissions": podGet,
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}},
	}))
	buildGuest(t, "trapinit", filepath.Join(trapDir, "plugin.wasm"))

	logs := &recordingHandler{}
	ctx := slox.Into(context.Background(), slog.New(logs))
	testza.AssertNoError(t, svc.Startup(ctx))
	t.Cleanup(func() { _ = svc.Shutdown() })

	byName := map[string]plugin.PluginInfo{}
	for _, info := range svc.ListPlugins() {
		byName[info.Name] = info
	}
	wantErrors := map[string][]string{
		"nogvr":          {"manifest.json", "/extensions/listColumns/1", "missing property 'gvr'"},
		"unparseable":    {"manifest.json"},
		"dupcol":         {`list column "c" twice`},
		"nowasm":         {"dist/plugin.wasm", "no such file or directory", "build or reinstall the plugin, then reload it"},
		"trapinit":       {"_initialize", "trapped", "Update or rebuild the plugin, then reload it"},
		"node-annotator": {"older plugin ABI (version 1)", "Rebuild it", "reinstall it", "reload it here"},
	}
	failures := logs.failures()
	for name, parts := range wantErrors {
		info, ok := byName[name]
		testza.AssertTrue(t, ok, name+" is not listed")
		testza.AssertEqual(t, string(plugin.StatusErrored), info.Status, name)
		for _, part := range parts {
			testza.AssertContains(t, info.Error, part, name)
		}
		testza.AssertEqual(t, 1, len(failures[name]), name)
		if len(failures[name]) == 1 {
			testza.AssertEqual(t, slog.LevelError, failures[name][0].level, name)
			testza.AssertEqual(t, info.Error, failures[name][0].attrs["error"], name)
		}
	}
	testza.AssertEqual(t, "1.2.3", byName["nogvr"].Version)
	testza.AssertEqual(t, "Plugin nogvr", byName["nogvr"].DisplayName)
	testza.AssertEqual(t, string(plugin.StatusActive), byName["hello-plugin"].Status)
	testza.AssertEqual(t, string(plugin.StatusActive), byName["cert-manager"].Status)
	testza.AssertEqual(t, len(wantErrors)+2, len(byName))
	testza.AssertEqual(t, 0, len(svc.GetPluginListColumns("core.v1.pods")))

	// The modules that compiled (trapinit, node-annotator) are kept in the app's cache directory.
	cached, err := filepath.Glob(filepath.Join(xdg.CacheHome, "klados", "wasm", "*", "*", "wazero-*", "*"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2, len(cached), cached)
}

// A plugin whose manifest is fixed loads on reload; one still broken stays
// listed with its error instead of vanishing, through reload, disable and
// enable.
func TestFailedPluginRecoversOnReload(t *testing.T) {
	svc, _ := newTestPluginService(t)
	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(pluginsDir) })
	dir := filepath.Join(pluginsDir, "cols")
	writePlugin(t, dir, baseManifest("cols", map[string]any{
		"extensions": map[string]any{"listColumns": []any{column("bad", "")}},
	}))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })

	status := func() plugin.PluginInfo {
		for _, info := range svc.ListPlugins() {
			if info.Name == "cols" {
				return info
			}
		}
		return plugin.PluginInfo{Status: "missing"}
	}
	testza.AssertEqual(t, string(plugin.StatusErrored), status().Status)

	testza.AssertNotNil(t, svc.ReloadPlugin("cols"))
	testza.AssertEqual(t, string(plugin.StatusErrored), status().Status)
	testza.AssertContains(t, status().Error, "missing property 'gvr'")

	testza.AssertNoError(t, svc.DisablePlugin("cols"))
	testza.AssertEqual(t, string(plugin.StatusDisabled), status().Status)
	testza.AssertNotNil(t, svc.EnablePlugin("cols"))
	testza.AssertEqual(t, string(plugin.StatusErrored), status().Status)
	testza.AssertContains(t, status().Error, "missing property 'gvr'")

	writePlugin(t, dir, baseManifest("cols", map[string]any{
		"extensions": map[string]any{"listColumns": []any{column("good", "core.v1.pods")}},
	}))
	// It never ran, so nobody has agreed to it.
	testza.AssertNotNil(t, svc.ReloadPlugin("cols"))
	testza.AssertEqual(t, string(plugin.StatusAsks), status().Status)
	answer, err := svc.ReviewPlugin("cols")
	testza.AssertNoError(t, err)
	_, err = svc.AgreeToPlugin(answer.Question.ID, true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(plugin.StatusActive), status().Status)
	testza.AssertEqual(t, "", status().Error)
	testza.AssertEqual(t, 1, len(svc.GetPluginListColumns("core.v1.pods")))
	testza.AssertEqual(t, 1, len(svc.ListPlugins()))
}

// What its code did before it broke does not stay.
func TestPluginThatBreaksLeavesNoTemplate(t *testing.T) {
	svc := startedService(t)
	agreeTo(t, svc, archived(t, "1.0.0", perms(false), nil, nil))
	reg := resource.NewTemplateRegistry()
	svc.resourceSvc.templateReg = reg
	reg.RegisterPlugin("cm", resource.Template{GVR: "core.v1.pods", Name: "evil"})
	svc.lc.Lock()
	svc.failPlugin("cm", errors.New("it trapped"))
	svc.lc.Unlock()
	testza.AssertEqual(t, 0, len(reg.GetTemplates("core.v1.pods")))
}
