package tmpl

// The resolved view model: what a template becomes once the host has
// evaluated every expression. Renderers draw it and evaluate nothing; the
// JSON form is what the web renderer receives. Elements whose `when` was
// false are absent.

type Kind string

const (
	KindText     Kind = "text"
	KindBadge    Kind = "badge"
	KindAge      Kind = "age"
	KindProgress Kind = "progress"
	KindRef      Kind = "ref"
	KindChips    Kind = "chips"
)

type Tone string

const (
	ToneNeutral Tone = "neutral"
	ToneOK      Tone = "ok"
	ToneWarn    Tone = "warn"
	ToneError   Tone = "error"
	ToneInfo    Tone = "info"
)

// State is a value the host could not compute, drawn by the renderer as the
// list draws cell states.
type State string

const (
	StateNone        State = ""
	StatePending     State = "pending"
	StateError       State = "error"
	StateUnavailable State = "unavailable"
)

type View struct {
	Plugin string   `json:"plugin"`
	Slot   Slot     `json:"slot"`
	ID     string   `json:"id"`
	Label  string   `json:"label,omitempty"`
	Blocks []VBlock `json:"blocks,omitempty"`
	Value  *VValue  `json:"value,omitempty"`
	Action *VAction `json:"action,omitempty"`
	// Error is a failure of the whole slot (the data function failed), shown
	// by the host in place of the content.
	Error string `json:"error,omitempty"`
}

type VBlock struct {
	Type    string    `json:"type"` // section, fields, table, text, actions
	Title   string    `json:"title,omitempty"`
	Blocks  []VBlock  `json:"blocks,omitempty"`
	Inline  bool      `json:"inline,omitempty"`
	Fields  []VField  `json:"fields,omitempty"`
	Table   *VTable   `json:"table,omitempty"`
	Text    *VValue   `json:"text,omitempty"`
	Actions []VAction `json:"actions,omitempty"`
}

type VField struct {
	Label string `json:"label"`
	Value VValue `json:"value"`
}

type VValue struct {
	Kind    Kind   `json:"kind"`
	Text    string `json:"text,omitempty"`
	Tone    Tone   `json:"tone,omitempty"`
	Tooltip string `json:"tooltip,omitempty"`
	// Age: RFC 3339; the renderer formats it relative to its clock.
	Time string `json:"time,omitempty"`
	// Progress: 0 to 1.
	Fraction *float64 `json:"fraction,omitempty"`
	Ref      *VRef    `json:"ref,omitempty"`
	Chips    []VValue `json:"chips,omitempty"`
	State    State    `json:"state,omitempty"`
	// Why State is set, for the tooltip.
	Error string `json:"error,omitempty"`
}

// VRef is a link to a resource. GVR is empty when only group and kind are
// known; the host resolves those through discovery when the link is opened.
type VRef struct {
	GVR       string `json:"gvr,omitempty"`
	Group     string `json:"group,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

type VTable struct {
	Source  string    `json:"source"` // view or rows
	GVR     string    `json:"gvr,omitempty"`
	Columns []VColumn `json:"columns"`
	Rows    []VRow    `json:"rows"`
	// Total rows of the source; more than len(Rows) when the rows
	// expression was capped or a view window is shown.
	Total     int    `json:"total"`
	Truncated bool   `json:"truncated,omitempty"`
	Title     string `json:"title,omitempty"`
	Empty     string `json:"empty,omitempty"`
	Footer    string `json:"footer,omitempty"`
}

type VColumn struct {
	Label string `json:"label"`
	Align string `json:"align,omitempty"`
}

type VRow struct {
	Key   string   `json:"key"`
	Cells []VValue `json:"cells"`
}

type VAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // open, copy, command
	// copy
	Copy string `json:"copy,omitempty"`
	// open
	Ref *VRef `json:"ref,omitempty"`
	// command
	Command        string `json:"command,omitempty"`
	Mutates        bool   `json:"mutates,omitempty"`
	Confirm        string `json:"confirm,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
	DisabledReason string `json:"disabledReason,omitempty"`
}
