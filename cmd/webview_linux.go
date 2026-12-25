//go:build linux && !headless

package cmd

/*
#cgo pkg-config: webkit2gtk-4.1
#include <stdlib.h>
#include <string.h>
#include <webkit2/webkit2.h>

extern void kladosPageDied(guint window, char *reason);
extern void kladosPageAsks(guint window);
extern void kladosPageSaid(uintptr_t answer, int what);

static void page_died(WebKitWebView *view, WebKitWebProcessTerminationReason reason, gpointer window) {
	kladosPageDied(GPOINTER_TO_UINT(window), reason == WEBKIT_WEB_PROCESS_EXCEEDED_MEMORY_LIMIT ? "too much memory" : "it crashed or was killed");
}

static gboolean page_asks(WebKitWebView *view, WebKitScriptDialog *question, gpointer window) {
	kladosPageAsks(GPOINTER_TO_UINT(window));
	return FALSE; // WebKit shows it
}

static void page_said(GObject *view, GAsyncResult *result, gpointer answer) {
	JSCValue *said = webkit_web_view_evaluate_javascript_finish(WEBKIT_WEB_VIEW(view), result, NULL);
	kladosPageSaid((uintptr_t)answer, said == NULL ? -1 : jsc_value_to_boolean(said));
	g_clear_object(&said);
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
	g_signal_connect(view, "script-dialog", G_CALLBACK(page_asks), GUINT_TO_POINTER(window));
	g_signal_connect(view, "permission-request", G_CALLBACK(page_wants), GUINT_TO_POINTER(window));
	return TRUE;
}

static void klados_evaluate(void *gtk_window, const char *js, uintptr_t answer) {
	WebKitWebView *view = web_view(gtk_window);
	if (view == NULL) kladosPageSaid(answer, -1);
	else webkit_web_view_evaluate_javascript(view, js, -1, NULL, NULL, NULL, page_said, (gpointer)answer);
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
	"runtime/cgo"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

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
	// closing is set while the window asks whether it may close.
	closing atomic.Bool
	// questions is how many of the page's wait for the user, and asked how many there were.
	questions, asked atomic.Int32
	mu               sync.Mutex
	died             time.Time
}

// pages has the *page of each open window by its ID.
var pages sync.Map

// followPage does for the page of win what Wails does not do on WebKitGTK:
//   - One whose process died is loaded again. The window would keep its last frame and answer nothing.
//   - It may read the clipboard, when the user clicks "Paste from Clipboard". WebKit refuses it unless the app agrees.
//   - The user is asked before the window closes if something in it is unsaved. Not if unasked says that klados closes
//     the window by itself.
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
	// Wails runs a hook on a goroutine of its own, which can wait for the user.
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if p.followed.Load() && !unasked() && !p.mayClose() {
			e.Cancel()
			return
		}
		pages.Delete(win.ID())
	})
}

// mayClose reports whether the window may close, and asks the user if something unsaved would go with it: with the main
// window all others end. It says no while it is asking.
func (p *page) mayClose() bool {
	if !p.closing.CompareAndSwap(false, true) {
		return false
	}
	defer p.closing.Store(false)

	mine := p.unsaved()
	question := "Close this window? What you typed in it and did not save will be lost."
	ask := []*page{p}
	if p.win.Name() == mainWindow {
		question = "Close klados? What you typed and did not save will be lost."
		if !mine {
			question = "Close klados? What you typed in another of its windows and did not save will be lost."
		}
		pages.Range(func(_, v any) bool {
			if other := v.(*page); other != p && other.unsaved() {
				ask = append(ask, other)
			}
			return true
		})
	}
	if !mine && len(ask) == 1 {
		return true
	}
	// In this window, if its page does not hang.
	for _, q := range ask {
		if yes, said := q.says("confirm(" + strconv.Quote(question) + ")"); said {
			return yes
		}
	}
	return true
}

// unsaved asks the page as a browser does before it leaves one (leave-guard.ts).
func (p *page) unsaved() bool {
	leaves, said := p.says(`dispatchEvent(new Event("beforeunload", {cancelable: true}))`)
	return said && !leaves
}

// hangs is how long a page may take for an answer, unless it waits for the user.
const hangs = 5 * time.Second

// says is what js is in the page. A page that is dead or hangs has said nothing, and so
// has one that asks the user one question after the other.
func (p *page) says(js string) (yes, said bool) {
	answer := make(chan int, 1)
	asked := p.asked.Load()
	p.evaluate(js, answer)
	for {
		select {
		case what := <-answer:
			return what == 1, what >= 0
		case <-time.After(hangs):
			if p.questions.Load() == 0 || p.asked.Load() > asked+1 {
				return false, false
			}
		}
	}
}

// evaluate sends what js is in the page: 1 for true, 0 for false, -1 if there is no page that could say it.
func (p *page) evaluate(js string, answer chan int) {
	code := C.CString(js)
	defer C.free(unsafe.Pointer(code))
	application.InvokeSync(func() {
		C.klados_evaluate(p.win.NativeWindow(), code, C.uintptr_t(cgo.NewHandle(answer)))
	})
}

//export kladosPageSaid
func kladosPageSaid(answer C.uintptr_t, what C.int) {
	h := cgo.Handle(answer)
	h.Value().(chan int) <- int(what)
	h.Delete()
}

//export kladosPageAsks
func kladosPageAsks(window C.guint) {
	v, ok := pages.Load(uint(window))
	if !ok {
		return
	}
	p := v.(*page)
	p.questions.Add(1)
	p.asked.Add(1)
	go func() {
		answer := make(chan int, 1)
		p.evaluate("0", answer) // which the page does when the user has answered
		<-answer
		p.questions.Add(-1)
	}()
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
