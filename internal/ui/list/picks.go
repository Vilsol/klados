package list

import (
	"maps"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// picks are the objects that the user picked to do something with: one by one,
// or all that the query finds, but for some. An object that leaves the list
// leaves them too, so nothing is ever done to one that the list does not have.
// The selected row (selection) is apart from them: it is where the keys are.
type picks struct {
	all bool
	// keys are those picked or, with all, those left out.
	keys map[string]realtime.ObjectKey
	// base is keys without the range that is being picked, which starts at from.
	base   map[string]realtime.ObjectKey
	from   string
	fromAt int
	// stale: the list has changed since they were looked for in it.
	stale  bool
	looked time.Time
}

// Picking is how many rows the user can pick.
type Picking uint8

const (
	PickMany Picking = iota
	PickOne
	PickNone
)

// To look for manyPicks in a list that changes all the time would cost too
// much, so that waits for picksPace.
const (
	manyPicks = 1000
	picksPace = time.Second
)

// IsPicked reports whether the user picked the object.
func (t *Table) IsPicked(uid string) bool {
	_, in := t.picks.keys[uid]
	return in != t.picks.all
}

// PickedCount is how many objects are picked.
func (t *Table) PickedCount() int {
	if t.picks.all {
		return max(0, t.total-len(t.picks.keys))
	}
	return len(t.picks.keys)
}

// AllPicked: what is picked is whatever the query finds, but for some.
func (t *Table) AllPicked() bool { return t.picks.all && t.PickedCount() > 0 }

// PicksKnown: which objects are picked is known. It is not while all that a
// query finds are picked and it was not answered yet.
func (t *Table) PicksKnown() bool { return !t.picks.all || !t.waiting }

// Picks are the picked objects as they are now, in the order of the list; none
// unless PicksKnown.
func (t *Table) Picks() []realtime.ObjectKey {
	if t.src == nil || t.PickedCount() == 0 || !t.PicksKnown() {
		return nil
	}
	keys, _, _ := t.src.Keys(0, 0)
	return slices.DeleteFunc(keys, func(k realtime.ObjectKey) bool { return !t.IsPicked(k.UID) })
}

// FewPicks are the picked objects in any order, without a look at the list; none
// if they are many, or all that the query finds.
func (t *Table) FewPicks() []realtime.ObjectKey {
	if t.picks.all || len(t.picks.keys) > manyPicks {
		return nil
	}
	return slices.Collect(maps.Values(t.picks.keys))
}

// Pick picks row i, or no longer, and selects it.
func (t *Table) Pick(i int) {
	if r := t.at(i); r != nil {
		t.setSelected(r.Key, i)
		t.PickSelected()
	}
}

// PickSelected picks the selected row, or no longer.
func (t *Table) PickSelected() {
	key, ok := t.SelectedInList()
	if !ok || t.picking == PickNone {
		return
	}
	keys := t.picked()
	if _, in := keys[key.UID]; in {
		delete(keys, key.UID)
	} else {
		if t.picking == PickOne {
			clear(keys)
		}
		keys[key.UID] = key
	}
	t.picks.base, t.picks.from, t.picks.fromAt = maps.Clone(keys), key.UID, t.sel.index
	t.version++
}

// SelectPicked selects a picked row, if the selected one is not picked.
func (t *Table) SelectPicked() {
	if t.sel.valid && t.IsPicked(t.sel.key.UID) {
		return
	}
	if keys := t.Picks(); len(keys) > 0 {
		at, _ := t.find(keys[0].UID)
		t.setSelected(keys[0], at)
	}
}

// PickTo picks the rows from the one picked last, or the selected one, to row
// i, in place of the last such range, and selects row i.
func (t *Table) PickTo(i int) {
	if r := t.at(i); r != nil && t.picking == PickMany {
		t.startRange()
		t.setSelected(r.Key, i)
		t.pickRange(r.Key)
	}
}

// MovePicking is Move, and picks the rows on the way as PickTo does.
func (t *Table) MovePicking(m Move) (key realtime.ObjectKey, ok bool) {
	t.startRange()
	if key, ok = t.Move(m); ok {
		t.pickRange(key)
	}
	return key, ok
}

// PickAll picks all that the query finds, loaded or not. If something is
// picked it picks nothing.
func (t *Table) PickAll() {
	if t.picking != PickMany {
		return
	}
	if !t.filterAt.IsZero() {
		t.askFilter() // what was typed last counts
	}
	if some := t.PickedCount() > 0; some || t.total == 0 {
		t.Unpick()
		return
	}
	t.picks = picks{all: true}
	t.version++
}

// Unpick picks nothing.
func (t *Table) Unpick() {
	t.picks = picks{}
	t.version++
}

func (t *Table) picked() map[string]realtime.ObjectKey {
	if t.picks.keys == nil {
		t.picks.keys = map[string]realtime.ObjectKey{}
	}
	return t.picks.keys
}

func (t *Table) startRange() {
	if t.picks.from == "" && t.sel.valid {
		t.picks.from, t.picks.fromAt = t.sel.key.UID, t.sel.index
	}
}

// pickRange picks what is between two objects now, which may be more or less
// than the rows drawn last.
func (t *Table) pickRange(to realtime.ObjectKey) {
	p := &t.picks
	if p.from == "" {
		p.from, p.fromAt = to.UID, t.sel.index
	}
	b, ok := t.find(to.UID)
	if !ok {
		return
	}
	a, ok := t.find(p.from)
	if !ok {
		a = min(p.fromAt, max(t.total-1, 0))
	}
	p.keys = maps.Clone(p.base)
	keys := t.picked()
	between, _, _ := t.src.Keys(min(a, b), max(a, b)-min(a, b)+1)
	for _, k := range between {
		if p.all {
			delete(keys, k.UID)
		} else {
			keys[k.UID] = k
		}
	}
	t.version++
}

// find is where the source has an object.
func (t *Table) find(uid string) (int, bool) {
	w := t.src.Window(realtime.WindowRequest{Anchors: []realtime.Anchor{{UID: uid}}})
	return w.Offset, uid != "" && w.AnchorUID == uid
}

// noteLive has the picks looked for again if the list is one that lacks no row.
func (t *Table) noteLive(s realtime.SourceState) {
	switch s {
	case realtime.StateLive, realtime.StatePolling, realtime.StatePartial:
		t.picks.stale = len(t.picks.keys) > 0
	}
}

// lookAt is when to look for the picks, if they are stale.
func (t *Table) lookAt() time.Time {
	if len(t.picks.keys) > manyPicks {
		return t.picks.looked.Add(picksPace)
	}
	return t.now
}

// dropGone lets go of the picks that are not in the list any more.
func (t *Table) dropGone() {
	p := &t.picks
	if !p.stale || t.now.Before(t.lookAt()) {
		return
	}
	there := func(uid string) bool { _, ok := t.find(uid); return ok }
	if len(p.keys) > manyPicks {
		all, _, _ := t.src.Keys(0, 0)
		in := make(map[string]bool, len(all))
		for _, k := range all {
			in[k.UID] = true
		}
		there = func(uid string) bool { return in[uid] }
	}
	p.stale, p.looked = false, t.now
	for uid := range p.keys {
		if !there(uid) {
			delete(p.keys, uid)
			delete(p.base, uid)
			t.version++
		}
	}
}
