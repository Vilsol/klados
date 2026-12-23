// Package ui is the native client without its toolkit: everything that is not
// drawing or mapping of window events. docs/NATIVE_PORT_PLAN.md section 3 is
// the design.
//
// What belongs where (the task that adds it, for what does not exist yet):
//
//	internal/ui/boot       starts klados' services in this process, and makes
//	                       them harmless beside a running desktop app
//	internal/ui/backend    the interface screens and state use, with the rules
//	                       for calling it; backend/inproc is its adapter over
//	                       boot.Services. Every request to a cluster goes
//	                       through services.AppService.Serve or services.Ask,
//	                       a write's by its service method
//	internal/ui/state      client state, fed by backend only
//	internal/ui/shell      the window without its drawing: where the user is and
//	                       was, the open lists and object, sidebar, pickers
//	internal/ui/uitest     for tests: the services on synthetic clusters whose
//	                       network can fail, and a UI goroutine
//	internal/ui/list       the list core: rows, columns, scroll, selection
//	internal/ui/search     the language of the filter box, the box and what it
//	                       offers
//	internal/ui/editor/…   the editor core: text, YAML highlighting, folding,
//	                       wrapping, selection, search, line diff
//	internal/ui/yamlview   the YAML of one object: read, compared with its
//	                       watch, edited and saved
//	internal/ui/yamledit   texts of objects: parse, merge, compare, and the
//	                       lines of what a cluster refuses
//	internal/ui/panelview  a UI template's model for drawing: typed nodes, what an
//	                       update changed, what the user chose, formats
//	internal/ui/term       the terminal core: escape sequences, screen,
//	                       scrollback, selection, search, keys for the program
//	internal/ui/logview    the log viewer: lines, follow, wrap, search,
//	                       selection
//	internal/ui/podlogs    the logs of a pod: what is read, older lines,
//	                       restarts, outages
//	internal/ui/chart      a chart of values over time: gaps, scales, ticks, what
//	                       the cursor reads, the time that a page shares
//	internal/ui/usage      the metrics of an object: where they are from, when
//	                       they are read again, the charts of the Metrics tab
//	internal/native        a Go module of its own: the go-gui half and the
//	                       binary (app/ has the window and screens, widgets/ the
//	                       widgets, look/ what those share)
//
// Started in the order boot, inproc, state, and ended in the other: cancel the
// ctx of the state and screens, close the backend, then the services.
//
// Nothing under internal/ui may depend on go-gui, so that all of it can be
// tested anywhere and outlives the toolkit (TestToolkitFree).
package ui
