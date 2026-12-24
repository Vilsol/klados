//go:build linux && !headless

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

// isolateRendererEnv restores every variable applyRenderer touches.
func isolateRendererEnv(t *testing.T) {
	for _, k := range append([]string{"KLADOS_WEBKIT_RENDERER"}, managedEnv...) {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

const fp = "webkitgtk 2.52.1, nvidia 615.78.08"

func TestChooseRendererTable(t *testing.T) {
	nvWayland := rendererHost{nvidia: true, wayland: true, fingerprint: fp}
	nvX11 := rendererHost{nvidia: true, fingerprint: fp}
	other := rendererHost{wayland: true, fingerprint: fp}

	for _, tc := range []struct {
		name     string
		override string
		host     rendererHost
		state    rendererState
		want     string
		failed   []string
	}{
		{"nvidia wayland first choice", "", nvWayland, rendererState{}, rendererDMABufNoSync, nil},
		{"nvidia wayland after a dead nosync launch", "", nvWayland, rendererState{Probing: rendererDMABufNoSync, Fingerprint: fp}, rendererSHM, []string{rendererDMABufNoSync}},
		{"nvidia wayland after shm also died", "", nvWayland, rendererState{Probing: rendererSHM, Failed: []string{rendererDMABufNoSync}, Fingerprint: fp}, rendererCPU, []string{rendererDMABufNoSync, rendererSHM}},
		{"a driver or WebKitGTK update forgets failures", "", nvWayland, rendererState{Probing: rendererSHM, Failed: []string{rendererDMABufNoSync}, Fingerprint: "webkitgtk 2.50.0, nvidia 580"}, rendererDMABufNoSync, nil},
		{"nvidia x11", "", nvX11, rendererState{}, rendererSHM, nil},
		{"other gpu", "", other, rendererState{}, rendererDMABuf, nil},
		{"other gpu after a dead dmabuf launch", "", other, rendererState{Probing: rendererDMABuf, Fingerprint: fp}, rendererSHM, []string{rendererDMABuf}},
		{"everything failed", "", other, rendererState{Failed: []string{rendererDMABuf, rendererSHM, rendererCPU}, Fingerprint: fp}, rendererCPU, []string{rendererDMABuf, rendererSHM, rendererCPU}},
		{"override wins over failures", rendererDMABuf, nvWayland, rendererState{Failed: []string{rendererDMABuf}, Fingerprint: fp}, rendererDMABuf, []string{rendererDMABuf}},
		{"inherit", rendererInherit, nvWayland, rendererState{}, rendererInherit, nil},
		{"unknown override chooses automatically", "fast", nvWayland, rendererState{}, rendererDMABufNoSync, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, why, st := chooseRenderer(tc.override, tc.host, tc.state)
			testza.AssertEqual(t, tc.want, mode)
			testza.AssertNotEqual(t, "", why)
			testza.AssertEqual(t, tc.failed, st.Failed)
			testza.AssertEqual(t, "", st.Probing)
		})
	}
}

func TestApplyRenderer(t *testing.T) {
	isolateRendererEnv(t)
	t.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1") // as NixOS exports it

	applyRenderer(rendererDMABufNoSync, nil)
	testza.AssertEqual(t, "0", os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER"))
	testza.AssertEqual(t, "1", os.Getenv("__NV_DISABLE_EXPLICIT_SYNC"))
	_, shm := os.LookupEnv("WEBKIT_DMABUF_RENDERER_FORCE_SHM")
	testza.AssertFalse(t, shm)

	applyRenderer(rendererSHM, nil)
	testza.AssertEqual(t, "0", os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER"))
	testza.AssertEqual(t, "1", os.Getenv("WEBKIT_DMABUF_RENDERER_FORCE_SHM"))

	applyRenderer(rendererCPU, nil)
	testza.AssertEqual(t, "1", os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER"))
	_, shm = os.LookupEnv("WEBKIT_DMABUF_RENDERER_FORCE_SHM")
	testza.AssertFalse(t, shm)
}

func TestApplyRendererInheritRestoresTheLaunchValues(t *testing.T) {
	isolateRendererEnv(t)
	// What Wails' init and an earlier mode left behind.
	t.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1")
	t.Setenv("WEBKIT_DMABUF_RENDERER_FORCE_SHM", "1")
	t.Setenv("__NV_DISABLE_EXPLICIT_SYNC", "1")

	applyRenderer(rendererInherit, map[string]string{"__NV_DISABLE_EXPLICIT_SYNC": "0"})
	_, ok := os.LookupEnv("WEBKIT_DISABLE_DMABUF_RENDERER")
	testza.AssertFalse(t, ok)
	_, ok = os.LookupEnv("WEBKIT_DMABUF_RENDERER_FORCE_SHM")
	testza.AssertFalse(t, ok)
	testza.AssertEqual(t, "0", os.Getenv("__NV_DISABLE_EXPLICIT_SYNC"))

	// Unknown launch values leave everything alone.
	t.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "7")
	applyRenderer(rendererInherit, nil)
	testza.AssertEqual(t, "7", os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER"))
}

func TestApplyRendererKeepsAUsersExplicitSyncSettingOutsideNoSync(t *testing.T) {
	isolateRendererEnv(t)
	t.Setenv("__NV_DISABLE_EXPLICIT_SYNC", "0")
	applyRenderer(rendererSHM, nil)
	testza.AssertEqual(t, "0", os.Getenv("__NV_DISABLE_EXPLICIT_SYNC"))
}

func TestChildEnv(t *testing.T) {
	current := []string{
		"PATH=/bin",
		"WEBKIT_DISABLE_DMABUF_RENDERER=0",
		"WEBKIT_DMABUF_RENDERER_FORCE_SHM=1",
		"__NV_DISABLE_EXPLICIT_SYNC=1",
		"WAYLAND_DISPLAY=wayland-1",
		"WEBKIT_UNRELATED=keep",
	}

	// The NixOS session started klados with =1 and nothing else.
	got := childEnv(current, map[string]string{"WEBKIT_DISABLE_DMABUF_RENDERER": "1"})
	testza.AssertEqual(t, []string{"PATH=/bin", "WAYLAND_DISPLAY=wayland-1", "WEBKIT_UNRELATED=keep", "WEBKIT_DISABLE_DMABUF_RENDERER=1"}, got)

	// A value the user exported is passed on unchanged, even an empty one.
	got = childEnv(current, map[string]string{"__NV_DISABLE_EXPLICIT_SYNC": ""})
	testza.AssertEqual(t, []string{"PATH=/bin", "WAYLAND_DISPLAY=wayland-1", "WEBKIT_UNRELATED=keep", "__NV_DISABLE_EXPLICIT_SYNC="}, got)

	// Launch values unknown: drop what klados set.
	got = childEnv(current, nil)
	testza.AssertEqual(t, []string{"PATH=/bin", "WAYLAND_DISPLAY=wayland-1", "WEBKIT_UNRELATED=keep"}, got)
}

func TestManagedFrom(t *testing.T) {
	raw := "PATH=/bin\x00WEBKIT_DISABLE_DMABUF_RENDERER=1\x00__NV_DISABLE_EXPLICIT_SYNC=\x00X=a=b\x00"
	var entries [][]byte
	for _, e := range strings.Split(raw, "\x00") {
		entries = append(entries, []byte(e))
	}
	testza.AssertEqual(t, map[string]string{"WEBKIT_DISABLE_DMABUF_RENDERER": "1", "__NV_DISABLE_EXPLICIT_SYNC": ""}, managedFrom(entries))
}

func TestLaunchEnvReadsTheExecTimeEnvironment(t *testing.T) {
	// Whatever the process sets later is not what it was exec'd with.
	t.Setenv("__NV_DISABLE_EXPLICIT_SYNC", "set-after-exec")
	env := launchEnv()
	testza.AssertNotNil(t, env)
	testza.AssertNotEqual(t, "set-after-exec", env["__NV_DISABLE_EXPLICIT_SYNC"])
}

var nvHost = rendererHost{nvidia: true, wayland: true, fingerprint: fp}

func TestStartRendererFallsBackAfterADeadLaunch(t *testing.T) {
	isolateRendererEnv(t)
	path := filepath.Join(t.TempDir(), "webkit-renderer.json")

	// First launch probes nosync and dies before confirming.
	mode, _, _, err := startRenderer(path, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertEqual(t, rendererState{Probing: rendererDMABufNoSync, Fingerprint: fp}, loadRendererState(path))

	// Second launch falls back to shm and confirms; the failure is kept so
	// the next launch does not crash again.
	mode, _, l, err := startRenderer(path, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererSHM, mode)
	testza.AssertEqual(t, "1", os.Getenv("WEBKIT_DMABUF_RENDERER_FORCE_SHM"))
	testza.AssertNoError(t, l.confirm(false))
	testza.AssertEqual(t, rendererState{Failed: []string{rendererDMABufNoSync}, Fingerprint: fp}, loadRendererState(path))

	mode, _, l, err = startRenderer(path, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererSHM, mode)
	testza.AssertNoError(t, l.confirm(false))

	// A forced mode neither probes nor clears the record.
	mode, _, l, err = startRenderer(path, rendererDMABufNoSync, nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertNoError(t, l.confirm(true))
	testza.AssertNoError(t, l.exit())
	testza.AssertEqual(t, rendererState{Failed: []string{rendererDMABufNoSync}, Fingerprint: fp}, loadRendererState(path))

	// An update of the driver or WebKitGTK tries the first choice again, and
	// its success clears the record.
	updated := nvHost
	updated.fingerprint = "webkitgtk 2.52.6, nvidia 620.1"
	mode, _, l, err = startRenderer(path, "", updated, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertNoError(t, l.confirm(true))
	testza.AssertEqual(t, rendererState{Fingerprint: updated.fingerprint}, loadRendererState(path))
}

func TestStartRendererCleanExitIsNotAFailure(t *testing.T) {
	isolateRendererEnv(t)
	path := filepath.Join(t.TempDir(), "webkit-renderer.json")

	// Quit within the grace period: the exit clears the probe.
	_, _, l, err := startRenderer(path, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, l.exit())
	testza.AssertNoError(t, l.confirm(true)) // the late timer is a no-op
	testza.AssertEqual(t, rendererState{Fingerprint: fp}, loadRendererState(path))

	mode, _, _, err := startRenderer(path, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
}

func TestStartRendererCorruptOrUnreadableStateUsesTheDefault(t *testing.T) {
	isolateRendererEnv(t)
	dir := t.TempDir()

	corrupt := filepath.Join(dir, "corrupt.json")
	testza.AssertNoError(t, os.WriteFile(corrupt, []byte(`{"probing":`), 0o600))
	mode, _, _, err := startRenderer(corrupt, "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertEqual(t, rendererState{Probing: rendererDMABufNoSync, Fingerprint: fp}, loadRendererState(corrupt))

	// A directory where the file should be: unreadable and unwritable. The
	// launch still gets the default, without a crash fallback.
	blocked := filepath.Join(dir, "blocked.json")
	testza.AssertNoError(t, os.Mkdir(blocked, 0o700))
	mode, _, l, err := startRenderer(blocked, "", nvHost, nil)
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertNoError(t, l.confirm(true))
	testza.AssertNoError(t, l.exit())

	// No state path at all.
	mode, _, l, err = startRenderer("", "", nvHost, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, rendererDMABufNoSync, mode)
	testza.AssertNoError(t, l.confirm(true))
}

func TestSaveRendererStateIsAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "webkit-renderer.json")
	testza.AssertNoError(t, saveRendererState(path, rendererState{Probing: rendererSHM}))
	testza.AssertNoError(t, saveRendererState(path, rendererState{Failed: []string{rendererSHM}}))
	testza.AssertEqual(t, rendererState{Failed: []string{rendererSHM}}, loadRendererState(path))
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, entries, 1) // no temporary files left behind
}

func TestConfigureWebKitRendererUsesXDGStateHome(t *testing.T) {
	isolateRendererEnv(t)
	dir := t.TempDir()
	t.Cleanup(xdg.Reload) // runs after the Setenv below is undone
	t.Setenv("XDG_STATE_HOME", dir)
	xdg.Reload()

	confirm, exit := configureWebKitRenderer(context.Background())
	path := filepath.Join(dir, "klados", "webkit-renderer.json")
	st := loadRendererState(path)
	testza.AssertNotEqual(t, "", st.Probing)
	testza.AssertContains(t, st.Fingerprint, "webkitgtk 2.")
	_ = confirm
	exit()
	testza.AssertEqual(t, "", loadRendererState(path).Probing)
}

func TestShowFile_OpensItsFolder(t *testing.T) {
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "opened")
	t.Setenv("PATH", bin)
	t.Setenv("OUT", out)
	handler := func(end string) {
		t.Helper()
		testza.AssertNoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\necho \"$1\" > \"$OUT\"\n"+end), 0o700))
	}
	handler("")
	testza.AssertNoError(t, showFile(nil, "/state/klados/klados.log"))
	opened, err := os.ReadFile(out)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/state/klados\n", string(opened))

	handler("exit 3\n")
	testza.AssertNotNil(t, showFile(nil, "/state/klados/klados.log"))

	// The file manager itself, until the user closes it.
	handler("read forever < \"$OUT.pipe\"\n")
	testza.AssertNoError(t, syscall.Mkfifo(out+".pipe", 0o600))
	testza.AssertNoError(t, showFile(nil, "/state/klados/klados.log"))
	testza.AssertNoError(t, os.WriteFile(out+".pipe", []byte("closed\n"), 0o600))
}
