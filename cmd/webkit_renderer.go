//go:build linux && !headless

package cmd

/*
#cgo pkg-config: webkit2gtk-4.1
#include <webkit2/webkit2.h>
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// WebKitGTK renderer modes (KLADOS_WEBKIT_RENDERER). NixOS sessions, and
// Wails on NVIDIA when the variable is unset, export
// WEBKIT_DISABLE_DMABUF_RENDERER=1, which since WebKitGTK 2.44 turns
// accelerated compositing off: every frame is painted on the CPU.
const (
	// GPU compositing, frames shared as DMA-BUF (WebKit's default).
	rendererDMABuf = "dmabuf"
	// DMA-BUF with NVIDIA explicit sync off. Plain DMA-BUF on NVIDIA under
	// Wayland dies with Gdk "Error 71": GTK3 commits to its egl-wayland
	// surface without an acquire point.
	rendererDMABufNoSync = "dmabuf-nosync"
	// GPU compositing, each frame read back into shared memory.
	rendererSHM = "shm"
	// No compositing, CPU painting.
	rendererCPU = "cpu"
	// The managed variables as the process was started with them, undoing
	// what Wails' package init set.
	rendererInherit = "inherit"
)

var rendererModes = []string{rendererDMABuf, rendererDMABufNoSync, rendererSHM, rendererCPU, rendererInherit}

const rendererOverrideHint = "KLADOS_WEBKIT_RENDERER=dmabuf|dmabuf-nosync|shm|cpu|inherit"

// managedEnv are the variables klados sets for its own webview. Children that
// are not part of the webview get them back as the process was started.
var managedEnv = []string{"WEBKIT_DISABLE_DMABUF_RENDERER", "WEBKIT_DMABUF_RENDERER_FORCE_SHM", "__NV_DISABLE_EXPLICIT_SYNC"}

// launchEnv is the managed variables as exec'd, read from /proc/self/environ,
// which setenv never rewrites, so neither Wails' package init nor klados can
// have changed them. nil if it cannot be read.
var launchEnv = sync.OnceValue(func() map[string]string {
	b, err := os.ReadFile("/proc/self/environ")
	if err != nil {
		return nil
	}
	return managedFrom(bytes.Split(b, []byte{0}))
})

func managedFrom(entries [][]byte) map[string]string {
	env := map[string]string{}
	for _, e := range entries {
		k, v, ok := strings.Cut(string(e), "=")
		if ok && slices.Contains(managedEnv, k) {
			env[k] = v
		}
	}
	return env
}

// childEnv is current with the managed variables put back as launch had them.
// With launch unknown (nil) they are dropped.
func childEnv(current []string, launch map[string]string) []string {
	out := make([]string, 0, len(current))
	for _, e := range current {
		k, _, _ := strings.Cut(e, "=")
		if !slices.Contains(managedEnv, k) {
			out = append(out, e)
		}
	}
	for _, k := range managedEnv {
		if v, ok := launch[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

type rendererHost struct {
	nvidia  bool
	wayland bool
	// fingerprint names the driver and WebKitGTK versions; failures recorded
	// under another fingerprint are forgotten.
	fingerprint string
}

// rendererChain is the order modes are tried on a host, best first.
func rendererChain(h rendererHost) (chain []string, why string) {
	switch {
	case h.nvidia && h.wayland:
		return []string{rendererDMABufNoSync, rendererSHM, rendererCPU}, "NVIDIA on Wayland: DMA-BUF needs explicit sync off"
	case h.nvidia:
		return []string{rendererSHM, rendererCPU}, "NVIDIA outside Wayland: DMA-BUF is reported to give black windows"
	default:
		return []string{rendererDMABuf, rendererSHM, rendererCPU}, "WebKitGTK's default"
	}
}

// rendererState survives launches in $XDG_STATE_HOME/klados/webkit-renderer.json.
type rendererState struct {
	// Probing is the mode of a launch that has neither confirmed a loaded
	// window nor exited cleanly: if set at startup, that launch died.
	Probing string `json:"probing,omitempty"`
	// Failed modes are skipped while Fingerprint matches the host.
	Failed      []string `json:"failed,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
}

// chooseRenderer picks this launch's mode and the state to record once the
// mode has proven itself. An explicit override is used as given.
func chooseRenderer(override string, h rendererHost, st rendererState) (mode, why string, next rendererState) {
	if slices.Contains(rendererModes, override) {
		return override, "set by KLADOS_WEBKIT_RENDERER", st
	}
	if st.Fingerprint != h.fingerprint {
		// New driver or WebKitGTK: earlier failures, and a probe that died
		// on the old versions, say nothing about this one.
		st = rendererState{Fingerprint: h.fingerprint}
	}
	if st.Probing != "" && !slices.Contains(st.Failed, st.Probing) {
		st.Failed = append(st.Failed, st.Probing)
	}
	st.Probing = ""
	chain, why := rendererChain(h)
	for _, m := range chain {
		if !slices.Contains(st.Failed, m) {
			if m != chain[0] {
				why += "; failed to start earlier with " + h.fingerprint + ": " + strings.Join(st.Failed, ", ")
			}
			return m, why, st
		}
	}
	return rendererCPU, why + "; every mode failed to start", st
}

// applyRenderer sets the managed variables for mode; launch is what the
// process was started with (inherit restores it).
func applyRenderer(mode string, launch map[string]string) {
	set := map[string]string{}
	switch mode {
	case rendererDMABuf:
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "0"
	case rendererDMABufNoSync:
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "0"
		// Read when NVIDIA's EGL initialises its Wayland display, which GTK3
		// does lazily for the first GL context, after this point. WebKit's
		// processes inherit it.
		set["__NV_DISABLE_EXPLICIT_SYNC"] = "1"
	case rendererSHM:
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "0"
		set["WEBKIT_DMABUF_RENDERER_FORCE_SHM"] = "1"
	case rendererCPU:
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
	case rendererInherit:
		if launch == nil {
			return
		}
		set = launch
	}
	for _, k := range managedEnv {
		if v, ok := set[k]; ok {
			_ = os.Setenv(k, v)
		} else if mode == rendererInherit || k != "__NV_DISABLE_EXPLICIT_SYNC" {
			// A user's own __NV_DISABLE_EXPLICIT_SYNC is kept in the other modes.
			_ = os.Unsetenv(k)
		}
	}
}

func loadRendererState(path string) rendererState {
	b, err := os.ReadFile(path)
	if err != nil {
		return rendererState{}
	}
	var st rendererState
	if json.Unmarshal(b, &st) != nil {
		return rendererState{}
	}
	return st
}

// saveRendererState replaces path atomically, so a crash mid-write never
// leaves a torn file.
func saveRendererState(path string, st rendererState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".webkit-renderer-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// rendererLaunch is one launch's probe of its mode.
type rendererLaunch struct {
	mu   sync.Mutex
	path string
	// settled is the state to record once the launch is over: the mode worked
	// (confirm) or the app exited cleanly before proving it (exit).
	settled rendererState
	done    bool
}

// confirm records that the mode worked. Working on the chain's first choice
// clears every recorded failure.
func (l *rendererLaunch) confirm(firstChoice bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done || l.path == "" {
		return nil
	}
	l.done = true
	if firstChoice {
		l.settled.Failed = nil
	}
	return saveRendererState(l.path, l.settled)
}

// exit clears the probe of a launch that ends normally before confirming:
// quitting within the grace period is not a renderer failure.
func (l *rendererLaunch) exit() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done || l.path == "" {
		return nil
	}
	l.done = true
	return saveRendererState(l.path, l.settled)
}

// startRenderer chooses and applies a mode and, unless it was forced or path
// is empty, records it as probing at path.
func startRenderer(path, override string, h rendererHost, launch map[string]string) (mode, why string, l *rendererLaunch, err error) {
	var st rendererState
	if path != "" {
		st = loadRendererState(path)
	}
	mode, why, settled := chooseRenderer(override, h, st)
	applyRenderer(mode, launch)
	l = &rendererLaunch{settled: settled}
	if path == "" || slices.Contains(rendererModes, override) {
		return mode, why, l, nil
	}
	probing := settled
	probing.Probing = mode
	if err := saveRendererState(path, probing); err != nil {
		return mode, why, l, err
	}
	l.path = path
	return mode, why, l, nil
}

func detectRendererHost() rendererHost {
	backend, _, _ := strings.Cut(os.Getenv("GDK_BACKEND"), ",")
	h := rendererHost{
		wayland: os.Getenv("WAYLAND_DISPLAY") != "" && (backend == "" || backend == "*" || backend == "wayland"),
	}
	h.fingerprint = fmt.Sprintf("webkitgtk %d.%d.%d", C.webkit_get_major_version(), C.webkit_get_minor_version(), C.webkit_get_micro_version())
	if v, err := os.ReadFile("/sys/module/nvidia/version"); err == nil {
		h.nvidia = true
		h.fingerprint += ", nvidia " + strings.TrimSpace(string(v))
	} else if _, err := os.Stat("/sys/module/nvidia"); err == nil {
		h.nvidia = true
		h.fingerprint += ", nvidia"
	}
	return h
}

// configureWebKitRenderer sets WebKit's environment before the first webview
// exists (WebKit reads it then; its processes inherit it). confirm, called
// once the main window has loaded, marks the mode as working after a grace
// period: a Wayland protocol error kills the process within the first frames,
// and the next launch then falls back one step. exit is for a normal return.
func configureWebKitRenderer(ctx context.Context) (confirm, exit func()) {
	override := os.Getenv("KLADOS_WEBKIT_RENDERER")
	if override != "" && override != "auto" && !slices.Contains(rendererModes, override) {
		slox.Warn(ctx, "unknown KLADOS_WEBKIT_RENDERER; choosing automatically", "value", override, "valid", rendererOverrideHint)
	}
	path, err := xdg.StateFile(filepath.Join("klados", "webkit-renderer.json"))
	if err != nil {
		slox.Warn(ctx, "webview renderer state unavailable; crash fallback disabled", "error", err)
		path = ""
	}
	host := detectRendererHost()
	mode, why, l, err := startRenderer(path, override, host, launchEnv())
	if err != nil {
		slox.Warn(ctx, "could not record the webview renderer probe; crash fallback disabled", "error", err)
	}
	slox.Info(ctx, "webview renderer", "mode", mode, "why", why, "host", host.fingerprint, "override", rendererOverrideHint, "state", path)

	chain, _ := rendererChain(host)
	first := mode == chain[0]
	confirm = func() {
		time.AfterFunc(5*time.Second, func() {
			if err := l.confirm(first); err != nil {
				slox.Warn(ctx, "could not confirm the webview renderer", "error", err)
			}
		})
	}
	exit = func() {
		if err := l.exit(); err != nil {
			slox.Warn(ctx, "could not clear the webview renderer probe", "error", err)
		}
	}
	return confirm, exit
}

// openURL hands url to the desktop's URL handler like pkg/browser (which
// Wails' Browser.OpenURL uses), but with the managed variables as klados was
// started: a browser it launches is not part of klados's webview.
func openURL(_ *application.App, url string) error {
	return runURLHandler(url, childEnv(os.Environ(), launchEnv()))
}

// showFile opens the folder of path like a URL.
func showFile(_ *application.App, path string) error {
	opened := make(chan error, 1)
	go func() { opened <- runURLHandler(filepath.Dir(path), childEnv(os.Environ(), launchEnv())) }()
	select {
	case err := <-opened:
		return err
	case <-time.After(2 * time.Second):
		// Without a desktop environment xdg-open is there until the file manager is closed.
		return nil
	}
}

var urlHandlers = []string{"xdg-open", "x-www-browser", "www-browser"}

func runURLHandler(url string, env []string) error {
	for _, name := range urlHandlers {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, url)
		cmd.Env = env
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	return &exec.Error{Name: strings.Join(urlHandlers, ","), Err: exec.ErrNotFound}
}
