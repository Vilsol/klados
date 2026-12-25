package ui

// The resolved view model (docs/PLUGIN_UI.md, section 3.8;
// schemas/ui-model.v1.json). The generated types in internal/plugin/ui/model
// are the contract renderers decode into; these are the evaluator's own
// nodes, one struct per kind of node, so that a value or a block of any
// type is one allocation. Fields carry omitzero, and the evaluator sets only
// the fields the node's type has: every model is validated against the
// schema in the tests. Field order is the JSON order: t and k first.

// ModelVersion is the model this evaluator produces.
const ModelVersion = "model/1.0"

// Model is a panel's resolved model.
type Model struct {
	Model    string    `json:"model"`
	Slot     string    `json:"slot"`
	Template string    `json:"template"`
	Label    string    `json:"label,omitzero"`
	ReadOnly *ReadOnly `json:"readOnly,omitzero"`
	Notices  []string  `json:"notices,omitzero"`
	Blocks   []*Block  `json:"blocks,omitzero"`
	Value    *Value    `json:"value,omitzero"`
	OnClick  *Action   `json:"onClick,omitzero"`
	Action   *Action   `json:"action,omitzero"`
	Actions  []*Action `json:"actions,omitzero"`
	Entry    *Entry    `json:"entry,omitzero"`
	Dialog   *Dialog   `json:"dialog,omitzero"`
	Draft    *Draft    `json:"draft,omitzero"`
}

// ReadOnly says a cluster is in read-only mode.
type ReadOnly struct {
	Cluster string `json:"cluster,omitzero"`
	Reason  string `json:"reason"`
}

// Ref is an object reference.
type Ref struct {
	GVR       string `json:"gvr,omitzero"`
	Group     string `json:"group,omitzero"`
	Kind      string `json:"kind,omitzero"`
	Namespace string `json:"namespace,omitzero"`
	Name      string `json:"name"`
	Text      string `json:"text,omitzero"`
	Served    *bool  `json:"served,omitzero"`
	// Health is for the user, and never read by an expression.
	Health *Health `json:"health,omitzero"`
	// own: the panel's own object, or the view table row an action runs on, as
	// the host bound it.
	own bool
}

// Health is the dot of an object in the list of its kind, and why it is so; Missing
// is one that does not exist.
type Health struct {
	Level  string `json:"level"`
	Reason string `json:"reason,omitzero"`
}

const Missing = "missing"

func (r *Ref) clone() *Ref {
	c := *r
	return &c
}

// TimeRange is a resolved time range, RFC 3339.
type TimeRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// Threshold and Marker belong to meter values.
type Threshold struct {
	At   float64 `json:"at"`
	Tone string  `json:"tone"`
}

type Marker struct {
	At    float64 `json:"at"`
	Label string  `json:"label"`
}

// Chip is one item of a chips value.
type Chip struct {
	Text    string  `json:"text"`
	Tone    string  `json:"tone,omitzero"`
	Tooltip string  `json:"tooltip,omitzero"`
	Ref     *Ref    `json:"ref,omitzero"`
	OnClick *Action `json:"onClick,omitzero"`
}

// LabelItem is one key=value of a labels value.
type LabelItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Value is a resolved value of any of the 17 types (4.3). The fields most
// values have are inline; the rest sit in ValueDetail, allocated only by
// the types that use it, so a table of values stays small.
type Value struct {
	T     string `json:"t"`
	K     string `json:"k,omitzero"`
	State string `json:"state,omitzero"`
	Error string `json:"error,omitzero"`

	Text     string   `json:"text,omitzero"`
	Mono     bool     `json:"mono,omitzero"`
	MaxLines *int     `json:"maxLines,omitzero"`
	At       string   `json:"at,omitzero"`
	Format   string   `json:"format,omitzero"`
	Seconds  *float64 `json:"seconds,omitzero"`
	Value    any      `json:"value,omitzero"`
	Fraction *float64 `json:"fraction,omitzero"`
	*ValueDetail
	Ref      *Ref `json:"ref,omitzero"`
	ShowKind bool `json:"showKind,omitzero"`

	Tone    string  `json:"tone,omitzero"`
	Tooltip string  `json:"tooltip,omitzero"`
	Empty   string  `json:"empty,omitzero"`
	Copy    string  `json:"copy,omitzero"`
	OnClick *Action `json:"onClick,omitzero"`
	Sort    any     `json:"sort,omitzero"`
}

// ValueDetail holds the fields of the less common value types.
type ValueDetail struct {
	Variant       string      `json:"variant,omitzero"`
	Since         string      `json:"since,omitzero"`
	Until         string      `json:"until,omitzero"`
	Precision     int         `json:"precision,omitzero"`
	Raw           string      `json:"raw,omitzero"`
	Of            string      `json:"of,omitzero"`
	TimeRange     *TimeRange  `json:"timeRange,omitzero"`
	Min           *float64    `json:"min,omitzero"`
	Max           *float64    `json:"max,omitzero"`
	Label         string      `json:"label,omitzero"`
	Indeterminate bool        `json:"indeterminate,omitzero"`
	Thresholds    []Threshold `json:"thresholds,omitzero"`
	Markers       []Marker    `json:"markers,omitzero"`
	URL           string      `json:"url,omitzero"`
	Safe          *bool       `json:"safe,omitzero"`
	Items         any         `json:"items,omitzero"`
	More          int         `json:"more,omitzero"`
	Next          int         `json:"next,omitzero"`
	FilterLink    *bool       `json:"filterLink,omitzero"`
	GVR           string      `json:"gvr,omitzero"`
	Icon          string      `json:"icon,omitzero"`
	Src           string      `json:"src,omitzero"`
	Alt           string      `json:"alt,omitzero"`
	Size          string      `json:"size,omitzero"`
	Key           string      `json:"key,omitzero"`
	Name          string      `json:"name,omitzero"`
	Namespace     string      `json:"namespace,omitzero"`
	Decode        string      `json:"decode,omitzero"`
	Rev           string      `json:"rev,omitzero"`
	Usage         string      `json:"usage,omitzero"`
	Points        []float64   `json:"points,omitzero"`
	Unit          string      `json:"unit,omitzero"`
}

// d gives the value's detail fields, allocating them on first use.
func (v *Value) d() *ValueDetail {
	if v.ValueDetail == nil {
		v.ValueDetail = &ValueDetail{}
	}
	return v.ValueDetail
}

// Block is a resolved block of any type (4.4 to 4.8).
type Block struct {
	T     string `json:"t"`
	K     string `json:"k"`
	State string `json:"state,omitzero"`
	Error string `json:"error,omitzero"`

	ID          string        `json:"id,omitzero"`
	Source      any           `json:"source,omitzero"`
	SourcePath  string        `json:"sourcePath,omitzero"`
	Title       string        `json:"title,omitzero"`
	Footer      string        `json:"footer,omitzero"`
	Subtitle    string        `json:"subtitle,omitzero"`
	Description string        `json:"description,omitzero"`
	Text        string        `json:"text,omitzero"`
	Doc         *RichText     `json:"doc,omitzero"`
	Body        string        `json:"body,omitzero"`
	BodyRich    *RichText     `json:"bodyRich,omitzero"`
	Icon        string        `json:"icon,omitzero"`
	Badge       *Value        `json:"badge,omitzero"`
	Language    string        `json:"language,omitzero"`
	MaxLines    *int          `json:"maxLines,omitzero"`
	Wrap        bool          `json:"wrap,omitzero"`
	Left        *string       `json:"left,omitzero"`
	Right       *string       `json:"right,omitzero"`
	LeftLabel   string        `json:"leftLabel,omitzero"`
	RightLabel  string        `json:"rightLabel,omitzero"`
	Mode        string        `json:"mode,omitzero"`
	Truncated   bool          `json:"truncated,omitzero"`
	Size        int           `json:"size,omitzero"`
	Lines       int           `json:"lines,omitzero"`
	Sum         string        `json:"sum,omitzero"`
	Collapsible bool          `json:"collapsible,omitzero"`
	Collapsed   bool          `json:"collapsed,omitzero"`
	Layout      string        `json:"layout,omitzero"`
	MinWidth    string        `json:"minWidth,omitzero"`
	For         *Ref          `json:"for,omitzero"`
	Query       any           `json:"query,omitzero"`
	About       string        `json:"about,omitzero"`
	Owner       *Ref          `json:"owner,omitzero"`
	Pod         *Ref          `json:"pod,omitzero"`
	Selector    *Selector     `json:"selector,omitzero"`
	Container   string        `json:"container,omitzero"`
	Command     []string      `json:"command,omitzero"`
	Follow      *bool         `json:"follow,omitzero"`
	Previous    bool          `json:"previous,omitzero"`
	Timestamps  bool          `json:"timestamps,omitzero"`
	Tail        int           `json:"tail,omitzero"`
	Types       []string      `json:"types,omitzero"`
	Limit       int           `json:"limit,omitzero"`
	Compact     bool          `json:"compact,omitzero"`
	Editable    bool          `json:"editable,omitzero"`
	Kind        string        `json:"kind,omitzero"`
	Unit        string        `json:"unit,omitzero"`
	Range       string        `json:"range,omitzero"`
	RangeKey    string        `json:"rangeKey,omitzero"`
	Min         string        `json:"min,omitzero"`
	Height      string        `json:"height,omitzero"`
	Series      []*Series     `json:"series,omitzero"`
	Markers     []ChartMarker `json:"markers,omitzero"`
	Total       *int          `json:"total,omitzero"`
	Columns     any           `json:"columns,omitzero"`
	Rows        any           `json:"rows,omitzero"`
	Window      *Window       `json:"window,omitzero"`
	View        *ViewRef      `json:"view,omitzero"`
	DefaultSort *DefaultSort  `json:"defaultSort,omitzero"`
	Search      *bool         `json:"search,omitzero"`
	Select      string        `json:"select,omitzero"`
	Items       any           `json:"items,omitzero"`
	Tabs        []*Tab        `json:"tabs,omitzero"`
	Steps       []Step        `json:"steps,omitzero"`
	Nodes       []*TreeNode   `json:"nodes,omitzero"`
	ExpandDepth *int          `json:"expandDepth,omitzero"`
	Graph       *Graph        `json:"graph,omitzero"`
	Picture     *Picture      `json:"picture,omitzero"`
	Order       string        `json:"order,omitzero"`
	Orientation string        `json:"orientation,omitzero"`
	More        int           `json:"more,omitzero"`
	Next        int           `json:"next,omitzero"`
	Inputs      []*FormInput  `json:"inputs,omitzero"`
	Submit      *Action       `json:"submit,omitzero"`
	Live        bool          `json:"live,omitzero"`
	InputRev    *int          `json:"inputRev,omitzero"`
	Errors      []string      `json:"errors,omitzero"`
	ReadOnly    *ReadOnly     `json:"readOnly,omitzero"`
	Blocks      []*Block      `json:"blocks,omitzero"`
	Empty       any           `json:"empty,omitzero"`
	Tone        string        `json:"tone,omitzero"`
	Align       string        `json:"align,omitzero"`
	OnClick     *Action       `json:"onClick,omitzero"`
	OnRowClick  *Action       `json:"onRowClick,omitzero"`
	Action      *Action       `json:"action,omitzero"`
	Actions     []*Action     `json:"actions,omitzero"`
	RowActions  []*Action     `json:"rowActions,omitzero"`
	BulkActions []*Action     `json:"bulkActions,omitzero"`
}

// RichText is a markdown block's document (markdown.go).
type RichText struct {
	Blocks []RichBlock `json:"blocks"`
}

type RichBlock struct {
	Kind     string           `json:"kind"`
	Level    int              `json:"level,omitzero"`
	Inlines  []RichInline     `json:"inlines,omitzero"`
	Ordered  bool             `json:"ordered,omitzero"`
	Start    *int             `json:"start,omitzero"`
	Items    [][]RichBlock    `json:"items,omitzero"`
	Blocks   []RichBlock      `json:"blocks,omitzero"`
	Text     string           `json:"text,omitzero"`
	Language string           `json:"language,omitzero"`
	Header   [][]RichInline   `json:"header,omitzero"`
	Rows     [][][]RichInline `json:"rows,omitzero"`
}

type RichInline struct {
	Kind    string       `json:"kind"`
	Text    string       `json:"text,omitzero"`
	Em      bool         `json:"em,omitzero"`
	Strong  bool         `json:"strong,omitzero"`
	Href    string       `json:"href,omitzero"`
	Safe    *bool        `json:"safe,omitzero"`
	Src     string       `json:"src,omitzero"`
	Inlines []RichInline `json:"inlines,omitzero"`
}

type Selector struct {
	Namespace string            `json:"namespace"`
	Labels    map[string]string `json:"labels"`
}

type Series struct {
	Label  string  `json:"label"`
	Unit   string  `json:"unit,omitzero"`
	Points []Point `json:"points,omitzero"`
	State  string  `json:"state,omitzero"`
	Error  string  `json:"error,omitzero"`
}

type Point struct {
	T string  `json:"t"`
	V float64 `json:"v"`
}

type ChartMarker struct {
	Value float64 `json:"value"`
	Label string  `json:"label"`
	Tone  string  `json:"tone,omitzero"`
}

// FieldItem is a row of a fields block; StatItem a tile of stats.
type FieldItem struct {
	Label string `json:"label"`
	Value *Value `json:"value"`
	Help  string `json:"help,omitzero"`
}

// OverviewItem is a field of an overview block.
type OverviewItem struct {
	Label  string `json:"label"`
	Value  *Value `json:"value"`
	Plugin string `json:"plugin,omitzero"`
}

type StatItem struct {
	Label     string  `json:"label"`
	Value     *Value  `json:"value"`
	Sub       string  `json:"sub,omitzero"`
	Tone      string  `json:"tone,omitzero"`
	Sparkline *Value  `json:"sparkline,omitzero"`
	OnClick   *Action `json:"onClick,omitzero"`
}

type Tab struct {
	ID     string   `json:"id"`
	Label  string   `json:"label"`
	Badge  *Value   `json:"badge,omitzero"`
	State  string   `json:"state,omitzero"`
	Blocks []*Block `json:"blocks,omitzero"`
}

type ColumnEntry struct {
	Width  int      `json:"width"`
	Blocks []*Block `json:"blocks"`
}

type RepeatItem struct {
	K      string   `json:"k"`
	Blocks []*Block `json:"blocks"`
}

type TableColumn struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Align    string `json:"align,omitzero"`
	Width    string `json:"width,omitzero"`
	Hidden   bool   `json:"hidden,omitzero"`
	Sortable *bool  `json:"sortable,omitzero"`
	// Cell and Sort: a view table, whose cells are the engine's.
	Cell *ColumnCell `json:"cell,omitzero"`
	Sort string      `json:"sort,omitzero"`
	// OnClick: the cells of a list's column can be clicked.
	OnClick *Action `json:"onClick,omitzero"`
}

// ColumnCell is how a view table's column draws a row: the type of its
// value, the view column id of each computed field by the field's name
// (nested ones with dots: meter.value, markers.0.at), which of them is the
// value itself, and the constant fields. One struct holds any of the 17
// types, as Value does; the schema has one of each.
type ColumnCell struct {
	T       string            `json:"t"`
	Main    string            `json:"main,omitzero"`
	Parts   map[string]string `json:"parts"`
	Options *ColumnOptions    `json:"options"`
}

// ColumnOptions are the constant fields of a column's value, by the names of
// section 4.3.
type ColumnOptions struct {
	Tone       string         `json:"tone,omitzero"`
	Empty      string         `json:"empty"`
	Copy       bool           `json:"copy,omitzero"`
	Mono       bool           `json:"mono,omitzero"`
	MaxLines   *int           `json:"maxLines,omitzero"`
	Variant    string         `json:"variant,omitzero"`
	Format     string         `json:"format,omitzero"`
	Precision  *int           `json:"precision,omitzero"`
	Unit       string         `json:"unit,omitzero"`
	Base       string         `json:"base,omitzero"`
	Labels     []string       `json:"labels,omitzero"`
	Label      string         `json:"label,omitzero"`
	Thresholds []Threshold    `json:"thresholds,omitzero"`
	Markers    []ColumnMarker `json:"markers,omitzero"`
	ShowKind   bool           `json:"showKind,omitzero"`
	Text       string         `json:"text,omitzero"`
	Max        *int           `json:"max,omitzero"`
	FilterLink *bool          `json:"filterLink,omitzero"`
	GVR        string         `json:"gvr,omitzero"`
	Icon       string         `json:"icon,omitzero"`
	Src        string         `json:"src,omitzero"`
	Alt        string         `json:"alt,omitzero"`
	Size       string         `json:"size,omitzero"`
	Decode     string         `json:"decode,omitzero"`
	Usage      string         `json:"usage,omitzero"`
}

// ColumnMarker is a marker of a meter column; its place is the cell of the
// part markers.<i>.at.
type ColumnMarker struct {
	Label string `json:"label"`
}

type TableRow struct {
	K          string    `json:"k"`
	Cells      []*Value  `json:"cells"`
	Actions    []*Action `json:"actions,omitzero"`
	OnClick    *Action   `json:"onClick,omitzero"`
	Expandable bool      `json:"expandable,omitzero"`
	Expanded   []*Block  `json:"expanded,omitzero"`
}

type Window struct {
	Offset int `json:"offset"`
	Count  int `json:"count"`
	Found  int `json:"found"`
}

// ViewRef is what a view table's renderer opens: a realtime ViewQuery in
// protobuf JSON, and the ids of every cell its columns read, which are the
// query's columnIds.
type ViewRef struct {
	Query     map[string]any `json:"query"`
	ColumnIDs []string       `json:"columnIds,omitzero"`
}

type DefaultSort struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitzero"`
}

type ListItem struct {
	K           string    `json:"k"`
	Title       string    `json:"title"`
	Subtitle    string    `json:"subtitle,omitzero"`
	Icon        string    `json:"icon,omitzero"`
	Accessories []*Value  `json:"accessories,omitzero"`
	Ref         *Ref      `json:"ref,omitzero"`
	OnClick     *Action   `json:"onClick,omitzero"`
	Actions     []*Action `json:"actions,omitzero"`
}

type TreeNode struct {
	K           string      `json:"k"`
	Label       string      `json:"label"`
	Value       *Value      `json:"value,omitzero"`
	Accessories []*Value    `json:"accessories,omitzero"`
	Icon        string      `json:"icon,omitzero"`
	Ref         *Ref        `json:"ref,omitzero"`
	Tone        string      `json:"tone,omitzero"`
	Detail      string      `json:"detail,omitzero"`
	Children    []*TreeNode `json:"children,omitzero"`
	More        int         `json:"more,omitzero"`
}

type ConditionRow struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitzero"`
	Message            string `json:"message,omitzero"`
	LastTransitionTime string `json:"lastTransitionTime,omitzero"`
	LastUpdateTime     string `json:"lastUpdateTime,omitzero"`
	ObservedGeneration *int64 `json:"observedGeneration,omitzero"`
	Tone               string `json:"tone,omitzero"`
}

type TimelineItem struct {
	K     string `json:"k"`
	Time  string `json:"time"`
	Title string `json:"title"`
	Body  string `json:"body,omitzero"`
	Tone  string `json:"tone,omitzero"`
	Icon  string `json:"icon,omitzero"`
	Ref   *Ref   `json:"ref,omitzero"`
	at    int64
}

type Step struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitzero"`
	State  string `json:"state"`
}

// Action is a resolved action (4.10). It never carries a patch, an apply
// object, command arguments or download content: RunAction resolves those.
type Action struct {
	T              string         `json:"t"`
	K              string         `json:"k"`
	State          string         `json:"state,omitzero"`
	Error          string         `json:"error,omitzero"`
	ID             string         `json:"id"`
	Label          string         `json:"label"`
	Kind           string         `json:"kind"`
	Intent         string         `json:"intent,omitzero"`
	Icon           string         `json:"icon,omitzero"`
	Mutates        bool           `json:"mutates"`
	Disabled       bool           `json:"disabled,omitzero"`
	DisabledReason string         `json:"disabledReason,omitzero"`
	ReadOnly       bool           `json:"readOnly,omitzero"`
	Confirm        *Confirm       `json:"confirm,omitzero"`
	Asks           bool           `json:"asks,omitzero"`
	Undo           bool           `json:"undo,omitzero"`
	Then           *Action        `json:"then,omitzero"`
	Target         *Ref           `json:"target,omitzero"`
	Ref            *Ref           `json:"ref,omitzero"`
	In             string         `json:"in,omitzero"`
	Navigate       *Navigate      `json:"navigate,omitzero"`
	Text           string         `json:"text,omitzero"`
	URL            string         `json:"url,omitzero"`
	Safe           *bool          `json:"safe,omitzero"`
	Filename       string         `json:"filename,omitzero"`
	Mime           string         `json:"mime,omitzero"`
	Refresh        []string       `json:"refresh,omitzero"`
	Dialog         string         `json:"dialog,omitzero"`
	Params         map[string]any `json:"params,omitzero"`
	Panel          string         `json:"panel,omitzero"`
	Container      string         `json:"container,omitzero"`
	Port           int            `json:"port,omitzero"`
}

type Confirm struct {
	Title         string `json:"title"`
	Body          string `json:"body,omitzero"`
	ConfirmLabel  string `json:"confirmLabel,omitzero"`
	TypeToConfirm string `json:"typeToConfirm,omitzero"`
	Preview       bool   `json:"preview,omitzero"`
}

type Navigate struct {
	To            string         `json:"to"`
	GVR           string         `json:"gvr,omitzero"`
	Namespaces    []string       `json:"namespaces,omitzero"`
	LabelSelector string         `json:"labelSelector,omitzero"`
	Search        string         `json:"search,omitzero"`
	Types         []string       `json:"types,omitzero"`
	Page          string         `json:"page,omitzero"`
	Params        map[string]any `json:"params,omitzero"`
	Tab           string         `json:"tab,omitzero"`
}

// FormInput is a resolved form input (4.8), described for a renderer.
type FormInput struct {
	T              string         `json:"t"`
	K              string         `json:"k"`
	State          string         `json:"state,omitzero"`
	ID             string         `json:"id"`
	Type           string         `json:"type"`
	Label          string         `json:"label"`
	Help           string         `json:"help,omitzero"`
	Placeholder    string         `json:"placeholder,omitzero"`
	Value          any            `json:"value,omitzero"`
	Required       bool           `json:"required,omitzero"`
	Disabled       bool           `json:"disabled,omitzero"`
	DisabledReason string         `json:"disabledReason,omitzero"`
	Error          string         `json:"error,omitzero"`
	Sensitive      bool           `json:"sensitive,omitzero"`
	MinLength      *int           `json:"minLength,omitzero"`
	MaxLength      *int           `json:"maxLength,omitzero"`
	Pattern        string         `json:"pattern,omitzero"`
	Format         string         `json:"format,omitzero"`
	Rows           *int           `json:"rows,omitzero"`
	Min            any            `json:"min,omitzero"`
	Max            any            `json:"max,omitzero"`
	Step           *float64       `json:"step,omitzero"`
	Integer        *bool          `json:"integer,omitzero"`
	Unit           string         `json:"unit,omitzero"`
	DateOnly       bool           `json:"dateOnly,omitzero"`
	Options        []Option       `json:"options,omitzero"`
	Style          string         `json:"style,omitzero"`
	AllowCustom    bool           `json:"allowCustom,omitzero"`
	MinItems       *int           `json:"minItems,omitzero"`
	MaxItems       *int           `json:"maxItems,omitzero"`
	GVR            string         `json:"gvr,omitzero"`
	View           map[string]any `json:"view,omitzero"`
	Multi          bool           `json:"multi,omitzero"`
	KeyFormat      string         `json:"keyFormat,omitzero"`
	ValueFormat    string         `json:"valueFormat,omitzero"`
	MaxEntries     *int           `json:"maxEntries,omitzero"`
	ItemFormat     string         `json:"itemFormat,omitzero"`
	Language       string         `json:"language,omitzero"`
	Schema         any            `json:"schema,omitzero"`
	Accept         []string       `json:"accept,omitzero"`
	MaxSize        *int           `json:"maxSize,omitzero"`
	As             string         `json:"as,omitzero"`
}

type Option struct {
	Value       string `json:"value"`
	Label       string `json:"label,omitzero"`
	Description string `json:"description,omitzero"`
}

// Dialog is a resolved dialog or multi-step flow.
type Dialog struct {
	T           string        `json:"t"`
	K           string        `json:"k"`
	State       string        `json:"state,omitzero"`
	Error       string        `json:"error,omitzero"`
	Title       string        `json:"title"`
	Size        string        `json:"size,omitzero"`
	Blocks      []*Block      `json:"blocks,omitzero"`
	Inputs      []*FormInput  `json:"inputs,omitzero"`
	Layout      string        `json:"layout,omitzero"`
	Errors      []string      `json:"errors,omitempty"`
	Steps       []*DialogStep `json:"steps,omitzero"`
	Submit      *Action       `json:"submit,omitzero"`
	SubmitLabel string        `json:"submitLabel,omitzero"`
	CancelLabel string        `json:"cancelLabel,omitzero"`
	ReadOnly    *ReadOnly     `json:"readOnly,omitzero"`
	InputRev    *int          `json:"inputRev,omitzero"`
}

type DialogStep struct {
	ID     string       `json:"id"`
	Title  string       `json:"title"`
	Inputs []*FormInput `json:"inputs,omitzero"`
	Blocks []*Block     `json:"blocks,omitzero"`
	Errors []string     `json:"errors,omitempty"`
}

// Entry is a resolved sidebar entry.
type Entry struct {
	Category string  `json:"category"`
	Label    string  `json:"label"`
	Icon     string  `json:"icon,omitzero"`
	To       EntryTo `json:"to"`
	Badge    *Value  `json:"badge,omitzero"`
}

type EntryTo struct {
	GVR  string `json:"gvr,omitzero"`
	Page string `json:"page,omitzero"`
}
