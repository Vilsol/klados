package plugin

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

const (
	goodTab   = "schema: ui/1.0\nslot: detailTab\nid: status\ngvr: apps.v1.deployments\nblocks:\n  - text: \"Ready: ${status.?readyReplicas.orValue(0)}\"\n"
	brokenTab = "schema: ui/1.0\nslot: detailTab\nid: status\ngvr: apps.v1.deployments\nblocks:\n  - text: \"Ready: ${row.ready}\"\n"
)

func uiPlugin(t *testing.T, files map[string]string) (*Loader, string) {
	t.Helper()
	loader, dir := makeLoader(t)
	m := validManifest()
	m["name"] = "ui-plugin"
	m["extensions"] = map[string]any{"ui": []any{"ui/"}, "listColumns": []any{map[string]any{"id": "c", "gvr": "apps.v1.deployments", "label": "C", "component": ""}}}
	pluginDir := writeManifest(t, dir, "ui-plugin", m)
	for name, body := range files {
		p := filepath.Join(pluginDir, filepath.FromSlash(name))
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		testza.AssertNoError(t, os.WriteFile(p, []byte(body), 0o644))
	}
	return loader, pluginDir
}

// A plugin with valid templates loads them, holds them inactive, and
// changes nothing else.
func TestLoaderLoadsTemplatesInactive(t *testing.T) {
	loader, dir := uiPlugin(t, map[string]string{"ui/tab.yaml": goodTab})
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, p.UI)
	testza.AssertLen(t, p.UI.Problems, 0)
	testza.AssertLen(t, p.UI.Templates, 1)
	testza.AssertNotNil(t, p.UI.Template("detailTab", "status"))

	reg := NewRegistry(context.Background())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	testza.AssertEqual(t, StatusActive, p.Status)
	testza.AssertLen(t, reg.GetDetailTabs(), 0)
	testza.AssertLen(t, reg.GetSidebarEntries(), 0)
	testza.AssertLen(t, reg.GetListColumns(""), 1)
	testza.AssertEqual(t, p.UI, reg.UI("ui-plugin"))
	info := reg.GetPlugins()
	testza.AssertLen(t, info, 1)
	testza.AssertEqual(t, "active", info[0].Status)
	testza.AssertLen(t, info[0].UI.Files, 1)
	testza.AssertTrue(t, info[0].UI.Files[0].Loaded)
}

// A broken template is refused with its problems; the plugin and its other
// templates load.
func TestLoaderBrokenTemplateKeepsPlugin(t *testing.T) {
	loader, dir := uiPlugin(t, map[string]string{
		"ui/tab.yaml":   goodTab,
		"ui/other.yaml": "schema: ui/1.0\nslot: detailTab\nid: other\ngvr: apps.v1.deployments\nblocks:\n  - tabel: {}\n",
	})
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, p.UI.Templates, 1)
	testza.AssertLen(t, p.UI.Problems, 1)
	testza.AssertEqual(t, ui.Problem{File: "ui/other.yaml", Line: 6, Column: 5, Path: "/blocks/0/tabel",
		Message: "`tabel` is not a field of a block, nor a block type", Fix: "did you mean table?", Severity: ui.SeverityError, Pass: 2}, p.UI.Problems[0])

	reg := NewRegistry(context.Background())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	info := reg.GetPlugins()[0]
	testza.AssertEqual(t, "active", info.Status)
	testza.AssertEqual(t, "", info.Error)
	testza.AssertLen(t, info.UI.Problems, 1)
	testza.AssertLen(t, reg.GetListColumns(""), 1)
	files := map[string]bool{}
	for _, f := range info.UI.Files {
		files[f.File] = f.Loaded
	}
	testza.AssertEqual(t, map[string]bool{"ui/tab.yaml": true, "ui/other.yaml": false}, files)
}

// Changing a template file reloads the plugin, and the registry swaps the
// whole template set at once: a reader sees the old set, no set while the
// plugin re-registers, or the new set, never a mix.
func TestHotReloadReplacesTemplates(t *testing.T) {
	loader, dir := uiPlugin(t, map[string]string{"ui/tab.yaml": brokenTab})
	descReg := newDescReg(t)
	reg := NewRegistry(context.Background())
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, reg.Register(p, descReg))
	testza.AssertLen(t, reg.UI("ui-plugin").Problems, 1)

	reloaded := make(chan struct{}, 4)
	w, err := NewPluginWatcher(t.Context(), func(name string) {
		reg.Remove(name)
		np, err := loader.LoadPlugin(dir)
		if err == nil {
			err = reg.Register(np, descReg)
		}
		testza.AssertNoError(t, err)
		reloaded <- struct{}{}
	})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, w.Watch("ui-plugin", dir))
	w.Start()
	t.Cleanup(w.Stop)

	var stop atomic.Bool
	var torn atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				s := reg.UI("ui-plugin")
				if s == nil {
					continue
				}
				old := len(s.Problems) == 1 && len(s.Templates) == 0
				fresh := len(s.Problems) == 0 && len(s.Templates) == 1
				if !old && !fresh {
					torn.Add(1)
				}
			}
		})
	}

	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(goodTab), 0o644))
	select {
	case <-reloaded:
	case <-time.After(10 * time.Second):
		t.Fatal("the template change did not reload the plugin")
	}
	stop.Store(true)
	wg.Wait()
	testza.AssertEqual(t, int32(0), torn.Load())
	s := reg.UI("ui-plugin")
	testza.AssertNotNil(t, s)
	testza.AssertLen(t, s.Problems, 0)
	testza.AssertLen(t, s.Templates, 1)
}
