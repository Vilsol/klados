package list

import "github.com/Vilsol/klados/internal/realtime"

// Move is a step of the selection.
type Move uint8

const (
	Up Move = iota
	Down
	PageUp
	PageDown
	Home
	End
)

type selection struct {
	key   realtime.ObjectKey
	valid bool
	// index is where the object was last seen, or, once gone, where it would be.
	index int
	gone  bool
	// fromTop: the list is another one since; the keys start at its top.
	fromTop bool
}

// Selected is the selected object. It stays selected when it leaves the list.
func (t *Table) Selected() (realtime.ObjectKey, bool) { return t.sel.key, t.sel.valid }

// SelectedInList is the selected object while the list has it.
func (t *Table) SelectedInList() (realtime.ObjectKey, bool) {
	if t.src == nil || !t.sel.valid {
		return realtime.ObjectKey{}, false
	}
	_, ok := t.find(t.sel.key.UID)
	return t.sel.key, ok
}

// Select selects row i and returns its object; ok is false if there is none.
func (t *Table) Select(i int) (key realtime.ObjectKey, ok bool) {
	r := t.at(i)
	if r == nil {
		return realtime.ObjectKey{}, false
	}
	t.keyboard, t.touched = false, t.clock()
	t.setSelected(r.Key, i)
	return r.Key, true
}

func (t *Table) setSelected(key realtime.ObjectKey, i int) {
	t.sel = selection{key: key, valid: true, index: i}
	t.version++
}

// ClearSelection selects nothing.
func (t *Table) ClearSelection() {
	t.sel = selection{}
	t.version++
}

// SetOpened marks the object with this UID as the one shown beside the list,
// "" for none.
func (t *Table) SetOpened(uid string) {
	if t.opened != uid {
		t.opened = uid
		t.version++
	}
}

// Opened is the UID SetOpened was given.
func (t *Table) Opened() string { return t.opened }

// Move moves the selection and scrolls to it. ok is false if there is no row.
func (t *Table) Move(m Move) (key realtime.ObjectKey, ok bool) {
	if t.src == nil || t.total == 0 {
		return realtime.ObjectKey{}, false
	}
	page := max(int(float64(t.viewH)/t.rowH)-1, 1)
	from, at := t.origin()
	to := from
	switch m {
	case Down:
		if at {
			to++
		}
	case Up:
		if t.sel.valid {
			to--
		}
	case PageDown:
		to += page
	case PageUp:
		to -= page
	case Home:
		to = 0
	case End:
		to = t.total - 1
	}
	to = min(max(to, 0), t.total-1)

	r := t.at(to)
	if r != nil {
		key = r.Key
	} else {
		w := t.src.Window(realtime.WindowRequest{Offset: to, Limit: 1})
		if len(w.Records) == 0 && w.Total > 0 { // the list got shorter meanwhile
			to = w.Total - 1
			w = t.src.Window(realtime.WindowRequest{Offset: to, Limit: 1})
		}
		if len(w.Records) == 0 {
			return realtime.ObjectKey{}, false
		}
		rec := w.Records[0]
		key = realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	}
	t.setSelected(key, to)
	t.keyboard, t.touched = true, t.clock()
	t.Reveal()
	return key, true
}

// origin is the row the keys move from. at is false when they start beside it:
// it is the first of a list nothing was selected in, or it took the place of
// the selected one, which is gone.
func (t *Table) origin() (i int, at bool) {
	first, end := t.window()
	if !t.sel.valid {
		return first, false
	}
	i, ok := t.locate(t.sel.key.UID)
	if t.sel.fromTop && (!ok || i < first || i >= end) {
		return 0, false
	}
	if !ok {
		return t.sel.index, false
	}
	return i, true
}

// locate finds an object in the list, wherever it is.
func (t *Table) locate(uid string) (int, bool) {
	if i := t.indexOf(uid); i >= 0 {
		return i, true
	}
	w := t.src.Window(realtime.WindowRequest{Limit: 1, Anchors: []realtime.Anchor{{UID: uid}}})
	return w.Offset, w.AnchorUID == uid && uid != ""
}

// Reveal scrolls just as far as it takes to see the selected row.
func (t *Table) Reveal() {
	if !t.sel.valid {
		return
	}
	for range 3 { // rows may move between two windows
		top := float64(t.sel.index) * t.rowH
		if bottom := top + t.rowH - float64(t.viewH); top < t.top || t.viewH < float32(t.rowH) {
			t.scrollTo(top)
		} else if bottom > t.top {
			t.scrollTo(bottom)
		} else if t.covered() {
			return
		}
		if !t.covered() {
			t.read()
		}
	}
}

// Point says where the pointer is over the rows; a negative y is elsewhere.
func (t *Table) Point(y float32) {
	was := t.Hovered()
	if y >= 0 && y != t.pointer {
		t.touched = t.clock()
	}
	t.pointer, t.keyboard = y, false
	if t.Hovered() != was {
		t.version++
	}
}

// Hovered is the row under the pointer, -1 for none, also while the keys are
// in use.
func (t *Table) Hovered() int {
	if t.keyboard || t.pointer < 0 {
		return -1
	}
	return t.RowAt(t.pointer)
}
