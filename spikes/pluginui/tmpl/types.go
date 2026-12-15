// Package tmpl is the plugin UI template spike: a YAML template per UI slot,
// validated at load against schema/ui.v1.json and compiled with cel-go, and
// one evaluator that turns a template and its inputs (the object, the
// plugin's enricher output, a data function's result, host state) into a
// resolved view model that every frontend draws the same way.
package tmpl

// Template is one UI slot of a plugin, as written in YAML.
type Template struct {
	Schema string      `json:"schema"`
	Slot   Slot        `json:"slot"`
	ID     string      `json:"id"`
	Label  string      `json:"label,omitempty"`
	GVR    string      `json:"gvr,omitempty"`
	Data   *DataSource `json:"data,omitempty"`
	Blocks []Block     `json:"blocks,omitempty"`
	Value  *Value      `json:"value,omitempty"`
	Sort   string      `json:"sort,omitempty"`
	Width  int         `json:"width,omitempty"`
	Action *Action     `json:"action,omitempty"`
}

type Slot string

const (
	SlotDetailTab      Slot = "detailTab"
	SlotOverviewField  Slot = "overviewField"
	SlotListColumn     Slot = "listColumn"
	SlotContextMenu    Slot = "contextMenu"
	SlotHeaderWidget   Slot = "headerWidget"
	SlotStatusBar      Slot = "statusBar"
	SlotCommandOverlay Slot = "commandOverlay"
)

// PerObject reports whether the slot is drawn for one object.
func (s Slot) PerObject() bool {
	switch s {
	case SlotDetailTab, SlotOverviewField, SlotListColumn, SlotContextMenu:
		return true
	}
	return false
}

type DataSource struct {
	Fn string `json:"fn"`
}

type Block struct {
	When    string    `json:"when,omitempty"`
	Section *Section  `json:"section,omitempty"`
	Fields  *Fields   `json:"fields,omitempty"`
	Table   *Table    `json:"table,omitempty"`
	Text    *string   `json:"text,omitempty"`
	Tone    string    `json:"tone,omitempty"`
	Actions []*Action `json:"actions,omitempty"`
}

type Section struct {
	Title  string  `json:"title,omitempty"`
	Blocks []Block `json:"blocks"`
}

type Fields struct {
	Inline bool    `json:"inline,omitempty"`
	Items  []Field `json:"items"`
}

type Field struct {
	Label string `json:"label"`
	When  string `json:"when,omitempty"`
	Value Value  `json:"value"`
}

type Table struct {
	View    *ViewSpec `json:"view,omitempty"`
	Rows    string    `json:"rows,omitempty"`
	Columns []Column  `json:"columns"`
	Title   string    `json:"title,omitempty"`
	Empty   string    `json:"empty,omitempty"`
	Footer  string    `json:"footer,omitempty"`
}

type ViewSpec struct {
	GVR        string `json:"gvr"`
	Namespaces string `json:"namespaces,omitempty"`
	Filter     string `json:"filter,omitempty"`
	Sort       string `json:"sort,omitempty"`
	Desc       bool   `json:"desc,omitempty"`
}

type Column struct {
	Label string `json:"label"`
	Align string `json:"align,omitempty"`
	Value Value  `json:"value"`
}

type Value struct {
	Text     string `json:"text,omitempty"`
	Badge    string `json:"badge,omitempty"`
	Age      string `json:"age,omitempty"`
	Progress string `json:"progress,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Chips    string `json:"chips,omitempty"`
	Item     *Item  `json:"item,omitempty"`
	Label    string `json:"label,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Tooltip  string `json:"tooltip,omitempty"`
}

type Item struct {
	Text    string `json:"text,omitempty"`
	Tone    string `json:"tone,omitempty"`
	Tooltip string `json:"tooltip,omitempty"`
}

// Kind and main expression of v (the schema guarantees exactly one).
func (v *Value) kindExpr() (Kind, string) {
	switch {
	case v.Text != "":
		return KindText, v.Text
	case v.Badge != "":
		return KindBadge, v.Badge
	case v.Age != "":
		return KindAge, v.Age
	case v.Progress != "":
		return KindProgress, v.Progress
	case v.Ref != "":
		return KindRef, v.Ref
	}
	return KindChips, v.Chips
}

type Action struct {
	ID             string `json:"id,omitempty"`
	Label          string `json:"label"`
	Open           string `json:"open,omitempty"`
	Copy           string `json:"copy,omitempty"`
	Command        string `json:"command,omitempty"`
	Mutates        *bool  `json:"mutates,omitempty"`
	Confirm        string `json:"confirm,omitempty"`
	When           string `json:"when,omitempty"`
	DisabledWhen   string `json:"disabledWhen,omitempty"`
	DisabledReason string `json:"disabledReason,omitempty"`
}
