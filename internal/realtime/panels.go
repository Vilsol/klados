package realtime

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Panels serves plugin UI panels on the Session (Welcome feature "panels",
// docs/PLUGIN_UI.md 3.6 and 3.11) and to a client in the same process. The
// panel manager implements it (task T11); both reach it only through the gate
// (server.GatePanels), which brings requests into canonical form, refuses what
// the user has not installed, enabled or loaded, and ends panels whose plugin,
// template or context goes away.
//
// Unlike Views and Objects (package rule 8), Open refuses with an *Error
// whatever can never be served as asked, as ObjectStreams.Open does:
// CodeNotFound (unknown context, plugin or template), CodePermissionDenied
// (disabled plugin), CodeUnavailable (context not connected, plugin failed
// to load), CodeInvalidArgument (malformed request, a target that does not
// fit the template). Everything that can recover by itself is a PanelState.
type Panels interface {
	// Versions are what the host speaks, for Welcome.features: "model/1.N",
	// the newest minor of each resolved-model major it produces, and
	// "ui/1.N", the template vocabulary it loads. At least one "model/".
	Versions() []string
	// Open starts the panel or joins the one other windows share. It must
	// not wait, neither for an evaluation (package rule 7) nor for a cluster
	// or the plugin's module: Current says PanelLoading until the first
	// model. The gate also calls it from within Current, when the plugin was
	// loaded anew, and a client in process does that on its UI goroutine. A
	// PluginLoad that is not the newest may be refused; the gate then asks
	// again with the one that is.
	//
	// notify runs whenever Current has changed, under the callback rules (2
	// to 5); a notify after Close is possible once. Open and every method of
	// the Panel it returns are called from one goroutine. The Session stops a
	// panic in them at that panel; a client in process does so itself.
	// Goroutines of the provider's own must recover theirs: nothing else can.
	Open(ctx context.Context, req PanelRequest, notify func()) (Panel, error)
}

type PanelRequest struct {
	Plugin     string
	Slot       string
	TemplateID string
	// Context id.
	Context string
	// Nil for global slots. Name is empty for per-kind slots.
	Target *PanelTarget
	// Pages and dialogs: a JSON object; nil otherwise.
	Params []byte
	Caps   RendererCaps
	Host   PanelHost
	// Which load of the plugin the request is for: it differs after every
	// reload, upgrade or re-enabling, also when the template reads the same.
	// The gate sets it, and opens the panel again with the new number, then
	// closes the old one, when the plugin is loaded anew.
	PluginLoad uint64
}

// Kind is the GVR that r is about, "" for none.
func (r PanelRequest) Kind() string {
	if r.Target == nil {
		return ""
	}
	return r.Target.GVR
}

// ShareKey identifies the evaluation r needs: requests with equal keys may
// share one. It covers every input of the request but Host.Hidden, which the
// provider combines over the windows sharing a panel (it is hidden while all
// of them are), and Host.Tabs and Host.Tables, which a window adds to what it
// shares. The gate passes requests in canonical form (namespaces and
// Caps.Missing sorted without repeats, a locale always set).
func (r PanelRequest) ShareKey() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q#%d %q %q %q", r.Plugin, r.PluginLoad, r.Slot, r.TemplateID, r.Context)
	if t := r.Target; t != nil {
		fmt.Fprintf(&b, " for %q %q %q", t.GVR, t.Namespace, t.Name)
	}
	fmt.Fprintf(&b, " params %q caps %q %q host %q %q", r.Params, r.Caps.Model, r.Caps.Missing, r.Host.Namespaces, r.Host.Locale)
	return b.String()
}

// PanelHost is what the window showing a panel contributes (host.* in
// expressions, docs/PLUGIN_UI.md 3.3).
type PanelHost struct {
	// Empty for all.
	Namespaces []string
	// BCP 47.
	Locale string
	// The window does not show the panel now. One that every window hides need
	// not be evaluated.
	Hidden bool
	// Tabs is what the user chose in blocks, by their key in the model: the tab of
	// a tabs block, how many entries of a list to show. Another choice keeps the state there is until the one for it.
	Tabs map[string]string
	// Tables is what the user did to tables of rows, by their key in the model.
	Tables map[string]PanelTable
}

// PanelTable is what a window shows of a table of rows. All but Expanded is for a
// paged one.
type PanelTable struct {
	// 0 for 100 rows, at most MaxPanelRows.
	Offset, Count int
	// Sort is a column's id, "-" before it for descending; empty for the
	// template's own order.
	Sort, Search string
	// Another number asks for the same rows anew.
	Again uint32
	// The keys of the rows whose blocks are open.
	Expanded []string
}

func (t PanelTable) Equal(o PanelTable) bool {
	return t.Offset == o.Offset && t.Count == o.Count && t.Sort == o.Sort && t.Search == o.Search && t.Again == o.Again && slices.Equal(t.Expanded, o.Expanded)
}

// PanelInput is an update of a form.
type PanelInput struct {
	// The form's id; empty for the inputs of a dialog or a flow.
	Form string
	// The window's count of the form's updates.
	Rev uint32
	// The values that changed, by input id, as JSON values whose whole numbers
	// are int64; the gate adds the others before it passes them on. nil: the
	// window closed the form, and what its model does not give back to one that
	// is drawn anew is forgotten, sensitive values above all.
	Values map[string]any
}

// Bounds the gate enforces on a window's part of a request.
const (
	// MaxPanelInputBytes bounds the values of a panel's forms, about as JSON. A
	// submit takes as much.
	MaxPanelInputBytes = 8 << 20
	MaxPanelNamespaces = 5000
	MaxPanelMissing    = 256
	MaxPanelMissingLen = 128
	MaxPanelTabs       = 64
	MaxPanelTabLen     = 512
	MaxPanelTables     = 32
	MaxPanelRows       = 200
)

type PanelTarget struct {
	GVR       string
	Namespace string
	Name      string
}

type RendererCaps struct {
	// "model/1.N".
	Model   string
	Missing []string
}

// Panel is one window's handle on a panel.
type Panel interface {
	// Current is the newest state. It never waits. The Session calls it only
	// when it may send, so a slow window holds nothing: only the newest model
	// of a panel is kept, by the panel. A client in process may call it for
	// every frame.
	Current() PanelState
	// Update replaces the window's PanelHost. It never waits: from when it
	// returns, Current is the state for the new inputs, PanelLoading when
	// they are not evaluated yet, and notify runs when it changes. A change
	// of namespaces or locale changes the ShareKey, so the window may move to
	// another evaluation. The gate ends the panel for a host it would refuse
	// at Open.
	Update(host PanelHost)
	// SetInput takes what the user has put into a form in this window. Nobody
	// else sees it. It never waits. Every input gets a state whose model has its
	// Rev as the form's inputRev, also when it changed nothing, unless a later
	// one overtakes it or the panel has nothing to evaluate over. A form the
	// panel does not have is ignored; the gate ends the panel for more values
	// than MaxPanelInputBytes.
	SetInput(in PanelInput)
	// Close ends this window's interest. Idempotent.
	Close()
}

type PanelState struct {
	// From NextVersion with every change of another field, so it names this
	// state among those of every panel the process ever had. 0 before
	// anything is known.
	Revision uint64
	Status   PanelStatus
	Message  string
	// The resolved model, a JSON document of schemas/ui-model.v1.json; nil
	// before the first, and with PanelLive for a template whose when is false.
	// Immutable once returned.
	Model []byte
	// The UID of the target object the state is about; empty while there is
	// none.
	TargetUID string
	// Set when the panel can no longer be served (its context was
	// disconnected or left the kubeconfig files, its plugin or template went
	// away); an *Error says how, and it stays set. Whoever opened the panel
	// then closes it, the Session with a SubError; the other fields are
	// ignored.
	Ended error
}

type PanelStatus int

const (
	PanelUnspecified PanelStatus = iota
	PanelLoading
	PanelLive
	PanelStale
	PanelError
)
