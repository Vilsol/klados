package realtime

import "context"

// Panels serves plugin UI panels on the Session (Welcome feature "panels",
// docs/PLUGIN_UI.md 3.6 and 3.11). The panel manager implements it (task
// T11); the server puts a gate in front that refuses what the user has not
// installed, enabled or loaded, and ends panels whose plugin, template or
// context goes away.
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
	// Open starts the panel or joins the one other windows share. It never
	// waits for an evaluation (package rule 7): Current may say
	// PanelLoading until the first model. notify runs whenever Current has
	// changed, under the callback rules (2 to 5); a notify after Close is
	// possible once.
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
}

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
	// Current is the newest state. It never waits for an evaluation, and
	// the Session calls it only when it may send, so a slow window holds
	// nothing: only the newest model of a panel is kept, by the panel.
	Current() PanelState
	// Close ends this window's interest. Idempotent.
	Close()
}

type PanelState struct {
	// Increases with every change of Status, Message or Model. 0 before
	// anything is known.
	Revision uint64
	Status   PanelStatus
	Message  string
	// The resolved model, a JSON document of schemas/ui-model.v1.json; nil
	// before the first. Immutable once returned.
	Model []byte
	// Set when the panel can no longer be served (its context was
	// disconnected or left the kubeconfig files, its plugin or template went
	// away); an *Error says how. The Session then closes the panel and sends
	// SubError; the other fields are ignored.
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
