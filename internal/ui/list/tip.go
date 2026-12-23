package list

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Owner is the controller of an object, as a reference to it says.
type Owner struct{ APIVersion, Kind, Name string }

func ownerOf(c realtime.Cell) Owner {
	var o Owner
	if c.Kind() == realtime.CellJSON {
		_ = json.Unmarshal(c.JSON(), &o) // no owner: null
	}
	return o
}

// Owner is that of an object whose row is loaded, if it has one.
func (t *Table) Owner(uid string) (Owner, bool) {
	r := t.byUID[uid]
	if r == nil {
		return Owner{}, false
	}
	c, _ := r.rec.Cell(resource.ControlledByColumn.ColumnID())
	o := ownerOf(c)
	return o, o.Kind != "" && o.Name != ""
}

// Tip is what a cell tells somebody who points at it and that is not drawn, ""
// for nothing.
func (t *Table) Tip(row, col int) string {
	r := t.at(row)
	if r == nil || col < 0 || col >= len(r.Cells) {
		return ""
	}
	c, column := &r.Cells[col], t.cols()[col]
	if c.Tip != "" {
		return c.Tip
	}
	switch c.Kind {
	case Loading:
		return "Loading details…"
	case NotLoaded:
		return "Details not loaded"
	case Pending:
		return "Computing…"
	case Unavailable:
		return "Not available"
	case Failed:
		return "Evaluation failed"
	case Age:
		return c.at.Local().Format("Mon 2 Jan 2006, 15:04:05 MST")
	case Containers:
		var lines []string
		for _, sq := range c.Containers {
			lines = append(lines, sq.Name+": "+sq.says())
			if _, more, ok := strings.Cut(sq.Message, "\n"); ok {
				lines = append(lines, "    "+strings.ReplaceAll(more, "\n", "\n    "))
			}
		}
		return strings.Join(lines, "\n")
	}
	if column.Type == resource.RenderControlledBy {
		cell, _ := r.rec.Cell(column.ID)
		if o := ownerOf(cell); o.Name != "" {
			return o.Kind + "/" + o.Name
		}
		return ""
	}
	var lines []string
	if c.fitText == c.Text && c.fitted != c.Text {
		lines = append(lines, c.Text) // it is cut
	}
	if column.ID == NameID && r.HealthReason != "" {
		lines = append(lines, r.HealthReason)
	}
	return strings.Join(lines, "\n")
}

// says is the first line of the message, or the state, and the restarts.
func (c Container) says() string {
	s, _, _ := strings.Cut(c.Message, "\n")
	if s == "" {
		s = c.State
	}
	if c.Restarts > 0 {
		s += ", restarted ×" + strconv.Itoa(c.Restarts)
	}
	return s
}
