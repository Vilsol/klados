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

static void dialog_said(GtkDialog *dialog, gint what, gpointer answer) {
	gtk_widget_destroy(GTK_WIDGET(dialog));
	kladosPageSaid((uintptr_t)answer, what == GTK_RESPONSE_ACCEPT);
}

// Without gtk_dialog_run, in which klados would not end by a signal.
static void klados_ask_to_quit(void *window, const char *title, const char *text, uintptr_t answer) {
	GtkWidget *dialog = gtk_message_dialog_new(window, GTK_DIALOG_MODAL, GTK_MESSAGE_WARNING, GTK_BUTTONS_NONE, "%s", title);
	gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(dialog), "%s", text);
	gtk_window_set_title(GTK_WINDOW(dialog), title);
	gtk_dialog_add_buttons(GTK_DIALOG(dialog), "_Stay", GTK_RESPONSE_CANCEL, "_Quit", GTK_RESPONSE_ACCEPT, NULL);
	gtk_dialog_set_default_response(GTK_DIALOG(dialog), GTK_RESPONSE_CANCEL);
	g_signal_connect(dialog, "response", G_CALLBACK(dialog_said), (gpointer)answer);
	gtk_window_present(GTK_WINDOW(dialog));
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
	halfDone func() string // nil for a window that is not the main one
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
//   - The user is asked before the window closes if something in it is unsaved, and before the main window does if klados
//     would leave something half done. halfDone says what, and is nil for the others. Not if unasked says that klados
//     closes the window by itself.
//
// Call it before the other hooks of win for WindowClosing, which then see only a window that does close.
func followPage(ctx context.Context, win *application.WebviewWindow, unasked func() bool, halfDone func() string) {
	p := &page{ctx: ctx, win: win, halfDone: halfDone}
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
		if !unasked() && !p.mayClose() {
			e.Cancel()
			return
		}
		pages.Delete(win.ID())
	})
}

// mayClose reports whether the window may close, and asks the user if something unsaved would go with it, or be left
// half done: with the main window all others end, and klados. It says no while it is asking.
func (p *page) mayClose() bool {
	if !p.closing.CompareAndSwap(false, true) {
		return false
	}
	defer p.closing.Store(false)

	mine := p.unsaved()
	question, loses := "Close this window? ", "What you typed in it and did not save will be lost."
	ask := []*page{p}
	if p.halfDone != nil {
		question, loses = "Close klados? ", "What you typed and did not save will be lost."
		if !mine {
			loses = "What you typed in another of its windows and did not save will be lost."
		}
		pages.Range(func(_, v any) bool {
			if other := v.(*page); other != p && other.unsaved() {
				ask = append(ask, other)
			}
			return true
		})
	}
	typed := mine || len(ask) > 1
	if p.halfDone != nil {
		// Not by the page, which may hang or be dead.
		if text := p.halfDone(); text != "" {
			if typed {
				text = loses + " " + text
			}
			return asksToQuit(p.win, text)
		}
	}
	if !typed {
		return true
	}
	// In this window, if its page does not hang.
	for _, q := range ask {
		if yes, said := q.says("confirm(" + strconv.Quote(question+loses) + ")"); said {
			return yes
		}
	}
	return true
}

// unsaved asks the page as a browser does before it leaves one (leave-guard.ts).
func (p *page) unsaved() bool {
	if !p.followed.Load() {
		return false
	}
	leaves, said := p.says(`dispatchEvent(new Event("beforeunload", {cancelable: true}))`)
	return said && !leaves
}

// asksToQuit has the user agree in a dialog of the system over win.
func asksToQuit(win *application.WebviewWindow, text string) bool {
	answer := make(chan int, 1)
	title, says := C.CString(quitTitle), C.CString(text)
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(says))
	application.InvokeSync(func() {
		C.klados_ask_to_quit(win.NativeWindow(), title, says, C.uintptr_t(cgo.NewHandle(answer)))
	})
	return <-answer == 1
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
