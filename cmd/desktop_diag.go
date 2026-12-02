//go:build !headless

package cmd

import (
	"context"
	_ "embed"
	"os"

	"github.com/Vilsol/slox"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed framemeter.js
var frameMeterJS string

// applyWebviewDiagnostics reads the rendering-diagnostic environment
// variables. Unset, the window options are left exactly as they were.
//   - KLADOS_WEBVIEW_GPU_POLICY=always|ondemand|never: WebKit's hardware acceleration policy
//   - KLADOS_FRAME_METER=1: a frame-time overlay with a scripted scroll test
//   - KLADOS_START_URL=webkit://gpu: load that URL instead of the app
func applyWebviewDiagnostics(ctx context.Context, o *application.WebviewWindowOptions) {
	// Wails' package init has already run here, so this is what WebKit will see.
	slox.Info(ctx, "webview rendering environment",
		"WEBKIT_DISABLE_DMABUF_RENDERER", os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER"),
		"WEBKIT_DMABUF_RENDERER_FORCE_SHM", os.Getenv("WEBKIT_DMABUF_RENDERER_FORCE_SHM"),
		"WEBKIT_DISABLE_COMPOSITING_MODE", os.Getenv("WEBKIT_DISABLE_COMPOSITING_MODE"),
		"WEBKIT_SKIA_ENABLE_CPU_RENDERING", os.Getenv("WEBKIT_SKIA_ENABLE_CPU_RENDERING"),
		"GDK_BACKEND", os.Getenv("GDK_BACKEND"),
		"__NV_DISABLE_EXPLICIT_SYNC", os.Getenv("__NV_DISABLE_EXPLICIT_SYNC"),
		"KLADOS_WEBVIEW_GPU_POLICY", os.Getenv("KLADOS_WEBVIEW_GPU_POLICY"))

	switch os.Getenv("KLADOS_WEBVIEW_GPU_POLICY") {
	case "always":
		o.Linux.WebviewGpuPolicy = application.WebviewGpuPolicyAlways
	case "ondemand":
		o.Linux.WebviewGpuPolicy = application.WebviewGpuPolicyOnDemand
	case "never":
		o.Linux.WebviewGpuPolicy = application.WebviewGpuPolicyNever
	}
	if os.Getenv("KLADOS_FRAME_METER") == "1" {
		o.JS = frameMeterJS
	}
	if u := os.Getenv("KLADOS_START_URL"); u != "" {
		o.URL = u
	}
}
