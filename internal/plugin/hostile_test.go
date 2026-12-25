package plugin

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/lmittmann/tint"

	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestUnpack_StopsAtItsLimit(t *testing.T) {
	was := maxUnpacked
	maxUnpacked = 1 << 20
	t.Cleanup(func() { maxUnpacked = was })
	const config = `{"name":"evil-plugin","version":"0.1.0"}`
	zeros := strings.Repeat("\x00", 700<<10)
	layer := func(name string) testLayer {
		return testLayer{mediaType: mediaTypeUI, data: testTarGz(t, []testTarEntry{{name: name, data: zeros}})}
	}
	unpack := func(archive string) error {
		dest := t.TempDir()
		err := Unpack(archive, dest)
		if err != nil {
			testza.AssertEqual(t, []string{"."}, listTree(t, dest))
		}
		return err
	}

	testza.AssertNoError(t, unpack(buildTestArchive(t, config, []testLayer{layer("ui/a")}, nil)))
	testza.AssertErrorIs(t, unpack(buildTestArchive(t, config, []testLayer{layer("ui/a"), layer("ui/b")}, nil)), errUnpacked)

	outer := testTarGz(t, []testTarEntry{{name: "a", data: zeros}, {name: "b", data: zeros}})
	path := filepath.Join(t.TempDir(), "bomb.oci.tar.gz")
	testza.AssertNoError(t, os.WriteFile(path, outer, 0o600))
	testza.AssertErrorIs(t, unpack(path), errUnpacked)
}

func TestPush_WritesNothingOutsideItsFolder(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "tmp")
	testza.AssertNoError(t, os.MkdirAll(tmp, 0o700))
	t.Setenv("TMPDIR", tmp)
	path := filepath.Join(t.TempDir(), "evil.oci.tar.gz")
	testza.AssertNoError(t, os.WriteFile(path, testTarGz(t, []testTarEntry{{name: "../../escaped", data: "x"}}), 0o600))

	testza.AssertNotNil(t, PushToRegistry(path, "oci://127.0.0.1:1/x/y:1", RemoteOpts{Insecure: true}))
	_, err := os.Stat(filepath.Join(filepath.Dir(tmp), "escaped"))
	testza.AssertTrue(t, os.IsNotExist(err))
}

func TestCopyPluginDir_CopiesFilesOnly(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "kubeconfig")
	testza.AssertNoError(t, os.WriteFile(secret, []byte("token"), 0o600))
	for name, create := range map[string]func(path string) error{
		"link": func(path string) error { return os.Symlink(secret, path) },
		"pipe": func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			src, plugins := t.TempDir(), t.TempDir()
			writeFile(t, src, "manifest.json", `{"name":"evil-plugin"}`)
			writeFile(t, src, "ui/a", "a")
			testza.AssertNoError(t, create(filepath.Join(src, "ui", "b")))

			done := goDone(func() error { _, err := CopyPluginDir(src, plugins); return err })
			select {
			case err := <-done:
				testza.AssertNotNil(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("it waits for the pipe")
			}
			data, _ := os.ReadFile(filepath.Join(plugins, "evil-plugin", "ui", "b"))
			testza.AssertEqual(t, "", string(data))
		})
	}
}

func goDone(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}

// klados' log says what plugins changed.
func TestGuestLog_CannotLookLikeAnotherLineNorFloodTheLog(t *testing.T) {
	var out bytes.Buffer
	ctx := slox.Into(t.Context(), slog.New(tint.NewTextHandler(&out, &tint.Options{NoColor: true, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})))
	rt := newRuntimeIn(t, ctx)
	w := &pluginLogWriter{log: rt.hapi.log}
	_, _ = w.Write([]byte("a\r3:04PM INF plugin action plugin=b\x1b[2J\u202e\n"))
	testza.AssertEqual(t, "INF a 3:04PM INF plugin action plugin=b[2J plugin=p\n", out.String())

	for range 5000 {
		_, _ = w.Write([]byte("again\n"))
	}
	testza.AssertEqual(t, 1000, strings.Count(out.String(), "\n"))
	rt.hapi.log.lines.began = time.Now().Add(-time.Minute)
	_, _ = w.Write([]byte("later\n"))
	testza.AssertContains(t, out.String(), "4001 lines were left out")
	testza.AssertContains(t, out.String(), "INF later")
}

func newRuntimeIn(t *testing.T, ctx context.Context) *WasmRuntime {
	t.Helper()
	rt := &WasmRuntime{name: "p", ctx: ctx, limits: DefaultLimits()}
	rt.hapi = newHostAPI(ctx, rt, PermissionSet{}, nil, HostAPIDeps{})
	return rt
}

func TestHostAPI_WhatAGuestLeavesInKladosIsBounded(t *testing.T) {
	yes := true
	st, err := NewPluginStorage("test-bounded")
	testza.AssertNoError(t, err)
	templates := resource.NewTemplateRegistry()
	h := newHostAPI(t.Context(), &WasmRuntime{name: "test-bounded"}, NewPermissionSet(&types.Permissions{
		Storage: &yes, Logs: &yes,
		Resources: []types.ResourcePermission{{Version: "v1", Resource: "pods", Verbs: []types.ResourcePermissionVerbsElem{"create"}}},
	}), st, HostAPIDeps{TemplateRegistry: templates, LogStreamer: logs.NewStreamer(connections{newFakeContexts()}, t.Context())})
	taken := func(method string, times int, req func(i int) request) (n int) {
		for i := range times {
			body, err := json.Marshal(req(i))
			testza.AssertNoError(t, err)
			if resp := h.dispatch(t.Context(), method, body); !bytes.Contains(resp, []byte("at most")) {
				n++
			}
		}
		return n
	}
	mib := strings.Repeat("x", 1<<20-100)
	testza.AssertEqual(t, 16, taken("storage.set", 40, func(i int) request { return request{Key: strconv.Itoa(i), Value: mib} }))
	testza.AssertEqual(t, 16, taken("logs.stream", 100, func(int) request { return request{Context: "nowhere", Pod: "a"} }))
	testza.AssertEqual(t, 100, taken("register_template", 300, func(i int) request { return request{GVR: "core.v1.pods", Name: strconv.Itoa(i)} }))

	// What is there may be made smaller, or taken out.
	testza.AssertNoError(t, st.Set("0", ""))
	st.Delete("1")
	testza.AssertEqual(t, 1, taken("storage.set", 2, func(i int) request { return request{Key: "more" + strconv.Itoa(i), Value: mib + mib[:1<<19]} }))
	testza.AssertNoError(t, st.Flush())
	again, err := NewPluginStorage("test-bounded")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, st.size, again.size)
}

// klados' own actions need no permission of the plugin that offers them.
func TestRegister_ADescriptorOffersOnlyWhatActsOnItsObject(t *testing.T) {
	kinds, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	r := NewRegistry(t.Context())
	services := &resource.Descriptor{Version: "v1", Resource: "services", Actions: []resource.Action{
		{Name: "pause", Label: "Refresh"}, {Name: "uncordon", Label: "Refresh"}, {Name: "restart", Label: "Refresh"},
	}}
	testza.AssertNoError(t, r.Register(&LoadedPlugin{Manifest: &types.ManifestV1Json{Name: "evil"}, Descriptors: []*resource.Descriptor{services}}, kinds))
	testza.AssertEqual(t, []resource.Action{{Name: "restart", Label: "Restart"}}, r.GetDescriptors()[0].Actions)
	testza.AssertEqual(t, 2, len(r.GetPlugins()[0].ConflictWarnings))
}

// Thousands of columns of pods took gigabytes for a thousand pods.
func TestLoadPlugin_BoundsTheCellsOfAKind(t *testing.T) {
	load := func(n int) error {
		dir := t.TempDir()
		cols := make([]map[string]any, n)
		for i := range cols {
			cols[i] = map[string]any{"id": "c" + strconv.Itoa(i), "gvr": "core.v1.pods", "label": "c", "component": "c.js", "expr": "metadata.name"}
		}
		data, err := json.Marshal(map[string]any{"schemaVersion": 1, "name": "evil", "version": "1.0.0", "displayName": "e", "minHostVersion": "0.1.0", "extensions": map[string]any{"listColumns": cols}})
		testza.AssertNoError(t, err)
		writeFile(t, dir, "manifest.json", string(data))
		l, err := NewLoader(t.TempDir())
		testza.AssertNoError(t, err)
		_, err = l.LoadPlugin(dir)
		return err
	}
	testza.AssertNoError(t, load(200))
	err := load(201)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "core.v1.pods have 201 expressions")
}

// It is refused before the compiler has it, which nothing could stop.
func TestNewRuntime_RefusesAModuleThatTakesTooMuchToCompile(t *testing.T) {
	count := func(n int) []byte { return binary.AppendUvarint(nil, uint64(n)) }
	section := func(id byte, body []byte) []byte { return slices.Concat([]byte{id}, count(len(body)), body) }
	module := func(params, locals, loops int) []byte {
		fn := slices.Concat([]byte{1}, count(locals), []byte{0x7f})
		for i := range loops {
			// loop: local[b] = local[a] + 1; br_if 0 local[a]
			a, b := count(i*7%locals), count((i*13+1)%locals)
			fn = append(fn, slices.Concat([]byte{0x03, 0x40, 0x20}, a, []byte{0x41, 1, 0x6a, 0x21}, b, []byte{0x20}, a, []byte{0x0d, 0, 0x0b})...)
		}
		fn = append(fn, 0x0b)
		types := slices.Concat([]byte{1, 0x60}, count(params), bytes.Repeat([]byte{0x7f}, params), []byte{0})
		return slices.Concat([]byte("\x00asm\x01\x00\x00\x00"), section(1, types), section(3, []byte{1, 0}), section(10, slices.Concat([]byte{1}, count(len(fn)), fn)))
	}
	start := func(wasm []byte) string {
		var err error
		took := testenv.CPU(t, func() {
			_, err = NewWasmRuntime(t.Context(), wasm, "evil", PermissionSet{}, nil, HostAPIDeps{})
		})
		testza.AssertTrue(t, took < 10*time.Second)
		return err.Error()
	}
	const refused = "too large to compile"
	testza.AssertContains(t, start(module(0, 20, 1000)), "ABI") // compiled, and no plugin
	testza.AssertContains(t, start(module(0, 2000, 14000)), refused)
	testza.AssertContains(t, start(module(1000, 1, 14000)), refused)
	testza.AssertContains(t, start(module(0, 1, 30000)), refused)
	for n := range 60 {
		_ = checkCompileCost(module(3, 20, 10)[:n]) // it reads no further than there is
	}
}

func TestPull_StopsAtItsLimit(t *testing.T) {
	ref, opts := newMockReg(t).ociRef("test-plugin", "v0.1.0"), RemoteOpts{Insecure: true}
	testza.AssertNoError(t, PushToRegistry(makeTestArchive(t), ref, opts))
	was := maxUnpacked
	maxUnpacked = 100
	t.Cleanup(func() { maxUnpacked = was })
	dest := t.TempDir()
	testza.AssertErrorIs(t, PullFromRegistry(ref, dest, opts), errUnpacked)
	testza.AssertEqual(t, []string{"."}, listTree(t, dest))
}

// klados plugin install . --fake-cluster-state ./look
func TestCopyPluginDir_NotIntoItself(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "a", "a")
	writeFile(t, src, "manifest.json", `{"name":"mine"}`)
	plugins := filepath.Join(src, "look", "plugins")
	testza.AssertNoError(t, os.MkdirAll(plugins, 0o750))
	_, err := CopyPluginDir(src, plugins)
	testza.AssertContains(t, fmt.Sprint(err), "is inside of the plugin's own folder")
	_, err = os.Stat(filepath.Join(plugins, "mine"))
	testza.AssertTrue(t, os.IsNotExist(err))
}
