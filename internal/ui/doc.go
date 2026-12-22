// Package ui is the native client without its toolkit: everything that is not
// drawing or mapping of window events. docs/NATIVE_PORT_PLAN.md section 3 is
// the design.
//
// What belongs where (the task that adds it, for what does not exist yet):
//
//	internal/ui/boot       starts klados' services in this process, and makes
//	                       them harmless beside a running desktop app
//	internal/ui/backend    N1.2: the interface screens and state use, and its
//	                       adapter over boot.Services. Every request to a
//	                       cluster goes through services.AppService.Serve or
//	                       services.Ask
//	internal/ui/state      N1.3: client state, fed by backend only
//	internal/ui/list       the list core: rows, columns, scroll, selection
//	internal/ui/editor/…   N1.6: the editor core, from spikes/nativeui/editor
//	internal/native        a Go module of its own: the go-gui half and the
//	                       binary (app/ has the window and screens, widgets/ the
//	                       widgets of N1.5 and N1.6)
//
// Nothing under internal/ui may depend on go-gui, so that all of it can be
// tested anywhere and outlives the toolkit (TestToolkitFree).
package ui
