//go:build linux && !headless

package cmd

/*
#cgo pkg-config: webkit2gtk-4.1
#include <string.h>
#include <webkit2/webkit2.h>

extern void kladosPageDied(guint window, char *reason);
extern void kladosPageAgrees(guint window);

static void page_died(WebKitWebView *view, WebKitWebProcessTerminationReason reason, gpointer window) {
	kladosPageDied(GPOINTER_TO_UINT(window), reason == WEBKIT_WEB_PROCESS_EXCEEDED_MEMORY_LIMIT ? "too much memory" : "it crashed or was killed");
}

static void page_agrees(WebKitWebView *view, gpointer window) {
	kladosPageAgrees(GPOINTER_TO_UINT(window));
}

static gboolean page_wants(WebKitWebView *view, WebKitPermissionRequest *request, gpointer window) {
	if (!WEBKIT_IS_CLIPBOARD_PERMISSION_REQUEST(request)) return FALSE;
	webkit_permission_request_allow(request);
	return TRUE;
}

static void find_view(GtkWidget *w, gpointer found) {
	if (WEBKIT_IS_WEB_VIEW(w)) *(WebKitWebView **)found = WEBKIT_WEB_VIEW(w);
	else if (GTK_IS_CONTAINER(w)) gtk_container_foreach(GTK_CONTAINER(w), find_view, found);
}

static WebKitWebView *web_view(void *window) {
	WebKitWebView *found = NULL;
	if (window != NULL) find_view(GTK_WIDGET(window), &found);
	return found;
}

static gboolean klados_follow_page(void *gtk_window, guint window) {
	WebKitWebView *view = web_view(gtk_window);
	if (view == NULL) return FALSE;
	g_signal_connect(view, "web-process-terminated", G_CALLBACK(page_died), GUINT_TO_POINTER(window));
	g_signal_connect(view, "close", G_CALLBACK(page_agrees), GUINT_TO_POINTER(window));
	g_signal_connect(view, "permission-request", G_CALLBACK(page_wants), GUINT_TO_POINTER(window));
	return TRUE;
}

static void klados_try_close(void *gtk_window) {
	WebKitWebView *view = web_view(gtk_window);
	if (view != NULL) webkit_web_view_try_close(view);
}

static void klados_reload(void *gtk_window) {
	WebKitWebView *view = web_view(gtk_window);
	if (view != NULL) webkit_web_view_reload(view);
}

static int klados_screens(GdkRectangle *found, int most) {
	GdkDisplay *display = gdk_display_get_default();
	if (display == NULL || strcmp(G_OBJECT_TYPE_NAME(display), "GdkX11Display") != 0) return 0;
	int n = MIN(gdk_display_get_n_monitors(display), most);
	for (int i = 0; i < n; i++) gdk_monitor_get_geometry(gdk_display_get_monitor(display, i), &found[i]);
	return n;
}
*/
import "C"

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// page is what a window shows, as far as Wails leaves it alone.
type page struct {
	ctx      context.Context
	win      *application.WebviewWindow
	connect  sync.Once
	followed atomic.Bool
	agreed   atomic.Bool
	mu       sync.Mutex
	died     time.Time
}

// pages has the *page of each open window by its ID.
var pages sync.Map

// followPage does for the page of win what Wails does not do on WebKitGTK:
//   - One whose process died is loaded again. The window would keep its last frame and answer nothing.
//   - It may read the clipboard, when the user clicks "Paste from Clipboard". WebKit refuses it unless the app agrees.
//   - It is asked before the window closes (beforeunload), and asks the user if something in it is unsaved. Not if
//     unasked says that klados closes the window by itself.
//
// Call it before the other hooks of win for WindowClosing, which then see only a window that does close.
func followPage(ctx context.Context, win *application.WebviewWindow, unasked func() bool) {
	p := &page{ctx: ctx, win: win}
	pages.Store(win.ID(), p)
	win.RegisterHook(events.Linux.WindowLoadFinished, func(*application.WindowEvent) {
		p.connect.Do(func() {
			application.InvokeAsync(func() {
				p.followed.Store(C.klados_follow_page(win.NativeWindow(), C.guint(win.ID())) != 0)
			})
		})
	})
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !p.followed.Load() || p.agreed.Load() || unasked() {
			pages.Delete(win.ID())
			return
		}
		e.Cancel()
		// WebKit answers for a page that hangs or is dead.
		application.InvokeAsync(func() { C.klados_try_close(win.NativeWindow()) })
	})
}

//export kladosPageAgrees
func kladosPageAgrees(window C.guint) {
	if p, ok := pages.Load(uint(window)); ok {
		p.(*page).agreed.Store(true)
		go p.(*page).win.Close()
	}
}

// diesAgain is how soon after it was loaded again a page has to die to be left as it is.
const diesAgain = 10 * time.Second

//export kladosPageDied
func kladosPageDied(window C.guint, reason *C.char) {
	v, ok := pages.Load(uint(window))
	if !ok {
		return
	}
	p := v.(*page)
	p.mu.Lock()
	again := time.Since(p.died) < diesAgain
	p.died = time.Now()
	p.mu.Unlock()
	slox.Error(p.ctx, "the page of a window ended", "window", p.win.Name(), "reason", C.GoString(reason), "loadedAgain", !again)
	if !again {
		application.InvokeAsync(func() { C.klados_reload(p.win.NativeWindow()) })
	}
}

// screensOf are the screens on which klados can place a window. On Wayland there are none: only the system places one there.
func screensOf(*application.App) []application.Rect {
	var found [16]C.GdkRectangle
	var screens []application.Rect
	application.InvokeSync(func() {
		for _, s := range found[:C.klados_screens(&found[0], C.int(len(found)))] {
			screens = append(screens, application.Rect{X: int(s.x), Y: int(s.y), Width: int(s.width), Height: int(s.height)})
		}
	})
	return screens
}
