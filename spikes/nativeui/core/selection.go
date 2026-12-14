package core

import (
	"github.com/Vilsol/klados/internal/realtime"
)

// Selection is the selected row: its key, and the index it had when last
// seen, which keyboard moves start from when the row has scrolled away.
type Selection struct {
	Key   realtime.ObjectKey
	Index int
	Valid bool
}

// Track updates Index when the selected row is in the rows on screen
// (offset is the index of rows[0]); rows move as the source churns.
func (s *Selection) Track(offset int, rows []*realtime.Record) {
	if !s.Valid {
		return
	}
	for i, r := range rows {
		if r.UID == s.Key.UID {
			s.Index = offset + i
			return
		}
	}
}

// Target is where a navigation key moves the selection, clamped to
// [0, total). page is the number of rows on screen.
func (s *Selection) Target(nav Nav, page, total int) int {
	if total == 0 {
		return -1
	}
	i := s.Index
	if !s.Valid {
		i = -1
	}
	switch nav {
	case NavDown:
		i++
	case NavUp:
		i--
	case NavPageDown:
		i += max(page-1, 1)
	case NavPageUp:
		i -= max(page-1, 1)
	case NavHome:
		i = 0
	case NavEnd:
		i = total - 1
	}
	return min(max(i, 0), total-1)
}

// Nav is a navigation key.
type Nav int

const (
	NavNone Nav = iota
	NavUp
	NavDown
	NavPageUp
	NavPageDown
	NavHome
	NavEnd
)

// ScrollTo returns the first visible row that keeps row i on screen, given
// the current first row and the number of fully visible rows.
func ScrollTo(i, first, visible int) int {
	switch {
	case i < first:
		return i
	case i >= first+visible:
		return i - visible + 1
	}
	return first
}
