// Package list is a list of Kubernetes objects without its drawing: the rows
// on screen out of a list that may have 100,000, their text, the columns, the
// scroll position and the selection. internal/native/widgets/list draws it.
//
// Sorting and filtering are the realtime engine's, never done here: a Table
// asks for a query and reads the window it shows. Objects come, go and move
// all the time, so a Table goes by which object a row is, not by its number:
//
//   - One row holds its place on screen while others move around it: the one
//     under the pointer; or the selected one, if it is on screen; or, once
//     scrolled, the first one. When it goes, its neighbour does.
//   - The selection is an object. The keys move from where it is now, and from
//     where it was if it is gone. So are the picks, those that something is to
//     be done to.
//   - Rows on screen stay until there is an answer to take their place: after
//     a change of the query, and while a list that was complete loads again.
//
// A Table belongs to one goroutine, the UI's. Its owner calls Changed when the
// source has news, then Poll, which says whether there is anything new to draw,
// and Poll again at Wake. So a list at rest costs nothing.
package list

import (
	"math"
	"reflect"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/search"
)

// Source has the rows. A realtime.View is one. A source that answers for the
// old query for a while after a new one was asked for has a method
// Pending() bool that says so; any other is replaced with SetSource.
type Source interface {
	Window(realtime.WindowRequest) realtime.WindowResult
	Keys(offset, limit int) (keys []realtime.ObjectKey, total int, version uint64)
	Status() realtime.Status
}

const (
	// overscan is how many rows past each edge are read, so that a small
	// scroll needs no other window.
	overscan = 8
	// pace is the least time between two reads for changes: rows that change
	// all the time are read as often as the web client gets them.
	pace = 50 * time.Millisecond
	// calm is how long a list whose order changes by itself stays as it is after
	// the user moved over it: they may be about to click a row.
	calm = 2 * time.Second
	// typing is how long a filter has to stay before it is asked for, as in the
	// web client.
	typing = 150 * time.Millisecond
)

// Options of a Table.
type Options struct {
	Layout Layout
	// RowHeight in pixels.
	RowHeight float32
	// Gutter is room before the first column, which does not scroll sideways.
	Gutter float32
	// Picking is how many rows the user can pick.
	Picking Picking
	// Follows: the newest rows come first. At the top only a selected row holds
	// its place, not the one under the pointer.
	Follows bool
	// Column changes a column of the kind for this list; nil changes none.
	Column func(*Column)
	// Query asks the source's owner for another query. It may call SetSource.
	Query func(realtime.Sort, realtime.Filter)
	// Save keeps what the user changed of the Layout; nil goes back to that of
	// the kind.
	Save func(*config.GVRColumnPrefs)
	// Seen is told of the objects on screen when the rows are drawn, and says when
	// it is to be told again at the latest, the zero time for never. Nil is
	// nobody.
	Seen func(now time.Time, rows []realtime.ObjectKey) (again time.Time)
	// Reading is told what the rows are sorted by from now on, for a column that
	// Records do not have (realtime.WindowResult), nil for any other.
	Reading func(*realtime.Reading)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Top is how far to scroll once there are so many rows.
	Top float64
}

type Table struct {
	src   Source
	query func(realtime.Sort, realtime.Filter)
	save  func(*config.GVRColumnPrefs)
	clock func() time.Time

	begin      float64 // Options.Top, until it is there
	lay        Layout
	filterText string
	filterAt   time.Time // when to ask for it; zero: that is done
	filter     realtime.Filter
	refused    string

	fitted         []Column // lay's, as they stand in this viewport
	held           []string // Hold
	oneNamespace   bool
	spans          []Span
	pinnedW, mainW float32
	pinnedRoom     float32
	viewW, viewH   float32
	under          float32 // Cover
	rowH           float64
	gutter, scale  float32
	picking        Picking
	follows        bool
	column         func(*Column)
	left           float32

	tell   func(time.Time, []realtime.ObjectKey) time.Time // Options.Seen
	tellAt time.Time

	learn   func(*realtime.Reading) // Options.Reading
	reading *realtime.Reading
	trouble string
	touched time.Time // the user moved the pointer over the rows, or a key was used

	now      time.Time
	openedAt time.Time
	readAt   time.Time
	dirty    bool // the source has news
	waiting  bool // for the answer to a new query
	swapped  bool // the source is a new one
	resumed  bool // it is one for the same rows, and has not answered yet
	answered bool // the source has answered the query
	complete bool // it had all rows of the query once
	filtered bool // the query it answered has a filter

	shown, coming Status
	comingAt      time.Time
	format        formatter

	// The window: rows[i] is row off+i of total.
	off         int
	rows        []*Row
	total       int
	provisional bool
	byUID, old  map[string]*Row
	anchors     []realtime.Anchor
	version     uint64
	body        Body // the one version is of
	seen        []*Row
	diag        Diag
	placed      map[string]int

	top      float64
	target   float64
	easing   bool
	easeStep time.Time

	pointer  float32 // y in the viewport; negative: elsewhere
	keyboard bool    // the last move was with the keys
	sel      selection
	picks    picks
	opened   string
}

// New is a Table without a source, which shows nothing yet.
func New(o Options) *Table {
	t := &Table{
		query: o.Query, save: o.Save, clock: o.Now, column: o.Column, rowH: float64(o.RowHeight), gutter: o.Gutter, scale: 1, picking: o.Picking, follows: o.Follows, begin: o.Top,
		tell: o.Seen, learn: o.Reading, byUID: map[string]*Row{}, old: map[string]*Row{}, placed: map[string]int{}, pointer: -1,
	}
	if t.clock == nil {
		t.clock = time.Now
	}
	t.lay = t.own(o.Layout)
	t.now = t.clock()
	t.openedAt = t.now
	t.shown = statusOf(realtime.Status{})
	return t
}

// SetSource gives the Table its source, or another one: one for the query it
// asked for, or for other namespaces. The rows of the one before stay until
// the new one answers.
func (t *Table) SetSource(src Source) {
	t.src = src
	t.waiting, t.swapped, t.resumed, t.dirty = true, true, false, true
	t.readAt = time.Time{}
}

// Resume gives the Table a source for the query it has, after a while in which
// nobody looked: the rows and the place on screen stay.
func (t *Table) Resume(src Source) {
	if !t.answered || t.waiting {
		t.SetSource(src)
		return
	}
	t.src, t.resumed, t.dirty, t.readAt = src, true, true, time.Time{}
}

// Picking is how many rows the user can pick.
func (t *Table) Picking() Picking { return t.picking }

// Columns are those that show, in order, the pinned ones first. Do not change
// them.
func (t *Table) Columns() []Column { return t.cols() }

func (t *Table) cols() []Column {
	if t.fitted == nil {
		t.fitted = t.lay.fit((t.viewW+t.under-t.gutter)/t.scale, t.oneNamespace)
		if t.held != nil {
			t.fitted = t.inPlace(t.fitted)
		}
	}
	return t.fitted
}

// SetRowHeight changes the height of the rows; the first one on screen stays.
func (t *Table) SetRowHeight(h float32) {
	first := t.top / t.rowH
	t.rowH = float64(h)
	t.scrollTo(first * t.rowH)
}

func (t *Table) RowHeight() float32 { return float32(t.rowH) }

// Sort is the order last asked for.
func (t *Table) Sort() realtime.Sort { return t.lay.Sort }

// Provisional: the rows are in the order they arrive, until all have.
func (t *Table) Provisional() bool { return t.provisional && t.total > 0 }

// Order says what is to be said about the order of the rows, "" for nothing, and
// why it is so.
func (t *Table) Order() (says, why string) {
	first, n := utf8.DecodeRuneInString(t.trouble)
	why = string(unicode.ToUpper(first)) + t.trouble[n:]
	by := ""
	if i := t.lay.index(t.lay.Sort.ColumnID); i >= 0 {
		by = " by " + t.lay.Shown[i].Title
	}
	switch {
	case t.total == 0:
	case t.waiting && t.Restless():
		return "sorting…", "Asking what all of them use"
	case t.trouble != "" && t.reading != nil:
		return "order of " + t.reading.At.Local().Format("15:04:05"), why
	case t.trouble != "":
		return "not sorted" + by, why
	case t.provisional:
		return "in load order", ""
	}
	return "", ""
}

// ToggleSort sorts by a column, upwards first, then the other way round; by one
// that is Restless the most comes first.
func (t *Table) ToggleSort(id string) {
	if t.lay.Sort.ColumnID == id {
		t.SortBy(id, !t.lay.Sort.Descending)
		return
	}
	t.SortBy(id, t.restless(id))
}

// restless says whether the order by a column changes while the objects do not.
func (t *Table) restless(id string) bool {
	i := t.lay.index(id)
	return i >= 0 && t.lay.Shown[i].Restless
}

// Restless says whether the rows change their order while the objects do not.
func (t *Table) Restless() bool { return t.restless(t.lay.Sort.ColumnID) }

// due is when to read news.
func (t *Table) due() time.Time {
	at := t.readAt.Add(pace)
	if still := t.touched.Add(calm); still.After(at) && t.answered && !t.waiting && t.Restless() {
		return still
	}
	return at
}

// SortBy sorts by a column.
func (t *Table) SortBy(id string, descending bool) {
	s := realtime.Sort{ColumnID: id, Descending: descending}
	if i := t.lay.index(id); s == t.lay.Sort || i >= 0 && t.lay.Shown[i].Unsorted {
		return
	}
	t.lay.Sort = s
	t.keep()
	was := t.cols()
	t.refit()
	is := func(c Column) bool { return c.ID == id }
	if at := slices.IndexFunc(t.cols(), is); at >= 0 && at != slices.IndexFunc(was, is) {
		t.RevealColumn(at) // it has another place now
	}
	t.ask()
}

// Filter is the text of the filter box.
func (t *Table) Filter() string { return t.filterText }

// SetFilter filters by what the user typed (package search), once no more came
// for a moment.
func (t *Table) SetFilter(text string) {
	t.version++
	t.filterText, t.filterAt = text, t.clock().Add(typing)
}

// FilterColumns are those that the filter box takes values of.
func (t *Table) FilterColumns() []search.Column {
	if t.lay.kind == nil {
		return nil
	}
	return search.Columns(t.lay.kind.Columns)
}

// Refused is why the text of the filter box cannot be asked for, "" if it can.
// The rows are still those of the last filter that could.
func (t *Table) Refused() string { return t.refused }

// Searched is the filter last asked for.
func (t *Table) Searched() realtime.Filter { return t.filter }

func (t *Table) askFilter() {
	t.filterAt = time.Time{}
	f, refused := search.Filter(search.Read(t.filterText, t.FilterColumns()))
	if refused != t.refused {
		t.refused = refused
		t.version++
	}
	if refused == "" && !reflect.DeepEqual(f, t.filter) {
		t.filter = f
		if t.picks.all {
			t.Unpick() // they were all of another query
		}
		t.ask()
	}
}

// Filtered reports whether the rows are what a filter left. Until the source
// answers a new filter that is the one before.
func (t *Table) Filtered() bool { return t.filtered }

func (t *Table) ask() {
	t.version++
	t.waiting, t.resumed, t.dirty = true, false, true
	if t.query != nil {
		t.query(t.lay.Sort, t.filter)
	}
}

// Version changes with everything a Table shows, except its size.
func (t *Table) Version() uint64 { return t.version }

// Total is the number of rows.
func (t *Table) Total() int { return t.total }

// Changed says that the source has news. Poll next.
func (t *Table) Changed() { t.dirty = true }

// Poll takes in the news and the time that passed, and reports whether there
// is anything new to draw. Rows that changed off screen are not.
func (t *Table) Poll() bool {
	before := t.version
	t.now = t.clock()
	if !t.filterAt.IsZero() && !t.now.Before(t.filterAt) {
		t.askFilter()
	}
	t.settle()
	if t.dirty && !t.now.Before(t.due()) {
		t.read()
	}
	t.comeBack()
	t.dropGone()
	t.tick()
	t.noteBody()
	if !t.tellAt.IsZero() && !t.now.Before(t.tellAt) {
		// Whoever wants to know is told once the rows are drawn, if they are.
		t.tellAt = time.Time{}
		t.version++
	}
	return t.version != before
}

// noteBody has the body drawn when it is another one, which time alone can
// make it.
func (t *Table) noteBody() {
	if b := t.Body(); b != t.body {
		t.body = b
		t.version++
	}
}

func (t *Table) settle() {
	s := t.shown
	if t.settleStatus(t.now); s != t.shown {
		t.version++
	}
}

// Wake is when to Poll again if nothing happens before; zero for never.
func (t *Table) Wake() time.Time {
	var at time.Time
	sooner := func(o time.Time) {
		if at.IsZero() || o.Before(at) {
			at = o
		}
	}
	if t.dirty {
		sooner(t.due())
	}
	if t.picks.stale {
		sooner(t.lookAt())
	}
	if !t.filterAt.IsZero() {
		sooner(t.filterAt)
	}
	if t.coming.Label != "" {
		sooner(t.comingAt)
	}
	if t.Body() == BodyBlank {
		sooner(t.openedAt.Add(quiet))
	}
	if !t.tellAt.IsZero() {
		sooner(t.tellAt)
	}
	for _, r := range t.onScreen() {
		for i := range r.Cells {
			if c := &r.Cells[i]; !c.until.IsZero() {
				sooner(c.until)
			}
		}
	}
	return at
}

// tick brings what turns on screen up to date.
func (t *Table) tick() {
	for _, r := range t.onScreen() {
		for i := range r.Cells {
			if r.Cells[i].tick(t.now) {
				t.version++
			}
		}
	}
}

// comeBack scrolls to Options.Top, once all rows that the filter finds are there:
// before that more would come above, and take the place along.
func (t *Table) comeBack() {
	if t.begin > 0 && t.total > 0 && !t.waiting && t.filterAt.IsZero() && (t.shown.state == realtime.StateLive || t.shown.state == realtime.StatePolling) {
		t.scrollTo(t.begin)
		t.read()
	}
}

// Frame prepares what a viewport of this size shows. Call it before reading
// the rows, each time they are drawn. It reports whether the list is still
// moving, so that another frame should follow.
func (t *Table) Frame(width, height float32) bool {
	t.now = t.clock()
	if width != t.viewW || height != t.viewH {
		t.version++
		t.viewW, t.viewH = width, height
		t.refit()
		t.clamp()
	}
	t.ease()
	t.settle()
	if t.src != nil && (!t.covered() || (t.dirty && !t.now.Before(t.due()))) {
		t.read()
	}
	t.comeBack()
	t.dropGone()
	t.tick()
	t.noteBody()
	if t.tell != nil {
		var keys []realtime.ObjectKey
		for _, r := range t.onScreen() {
			keys = append(keys, r.Key)
		}
		t.tellAt = t.tell(t.now, keys)
	}
	return t.easing
}

// window is the range of rows on screen, also partly.
func (t *Table) window() (first, end int) {
	first = int(t.top / t.rowH)
	end = int(math.Ceil((t.top + float64(t.viewH)) / t.rowH))
	return max(first, 0), min(end, t.total)
}

func (t *Table) covered() bool {
	first, end := t.window()
	return t.answered && (first >= end || (first >= t.off && end <= t.off+len(t.rows)))
}

func (t *Table) onScreen() []*Row {
	first, end := t.window()
	first, end = max(first-t.off, 0), min(end-t.off, len(t.rows))
	if first >= end {
		return nil
	}
	return t.rows[first:end]
}

// Rows calls fn for every row on screen with its number and where its top is
// in the viewport. row is nil for one that has not arrived.
func (t *Table) Rows(fn func(i int, y float32, row *Row)) {
	first, end := t.window()
	for i := first; i < end; i++ {
		fn(i, float32(float64(i)*t.rowH-t.top), t.at(i))
	}
}

// Row is the row of an object as it is now, nil if it was not read.
func (t *Table) Row(uid string) *Row { return t.byUID[uid] }

func (t *Table) at(i int) *Row {
	if i -= t.off; i >= 0 && i < len(t.rows) {
		return t.rows[i]
	}
	return nil
}

// RowAt is the number of the row at y in the viewport, -1 for none.
func (t *Table) RowAt(y float32) int {
	if y < 0 || y >= t.viewH {
		return -1
	}
	if i := int((t.top + float64(y)) / t.rowH); i < t.total {
		return i
	}
	return -1
}

// read takes the rows on screen from the source, holding one in place.
func (t *Table) read() {
	t.readAt, t.dirty = t.now, false
	p, tells := t.src.(interface{ Pending() bool })
	pending := t.waiting && !t.swapped
	if tells {
		pending = p.Pending()
		if t.resumed && pending {
			return
		}
		t.waiting = t.waiting || pending
	}
	t.resumed = false
	status := t.src.Status() // before the rows: it never promises more than they hold
	loading := !t.complete
	details := t.format.details.Pending > 0 && !t.format.details.OnDemand

	fresh := t.waiting && !pending
	if fresh {
		// The first window of a new query is its top; the old rows stay until
		// it has one.
		w := t.src.Window(realtime.WindowRequest{Limit: t.limit()})
		if w.Version == 0 && !t.answered {
			t.setStatusNoted(status) // no rows to wait with
			return
		}
		if w.Version == 0 && !tells {
			return
		}
		t.waiting, t.swapped, t.answered, t.complete = false, false, true, false
		t.filtered = len(t.filter.Terms) > 0
		t.top, t.easing = 0, false
		t.sel.fromTop = true
		t.setStatusNoted(status)
		t.take(w)
		t.noteLive(status.State)
		t.diag = Diag{}
		t.diag.note(t, nil, true, false, false)
		return
	}

	t.setStatusNoted(status)
	provisional, before := t.provisional, t.places()
	defer func() { t.diag.note(t, before, loading, provisional && !t.provisional, details) }()
	for range 3 {
		first, _ := t.window()
		off := max(first-overscan, 0)
		w := t.src.Window(realtime.WindowRequest{Offset: off, Limit: t.limit(), Anchors: t.hold(off)})
		if t.reloading(status, w) {
			return
		}
		if w.AnchorUID != "" {
			moved := t.indexIn(w) - t.indexOf(w.AnchorUID)
			t.top += float64(moved) * t.rowH
			t.target += float64(moved) * t.rowH
		}
		t.take(w)
		t.noteLive(status.State)
		t.clamp()
		if t.covered() {
			return
		}
	}
}

func (t *Table) limit() int { return int(math.Ceil(float64(t.viewH)/t.rowH)) + 1 + 2*overscan }

// reloading reports whether w is a list that was complete and is now filling
// up from nothing: a cluster that came back may do that. The rows on screen
// stay until it is done.
func (t *Table) reloading(st realtime.Status, w realtime.WindowResult) bool {
	if !t.complete || t.total == 0 || w.Total >= t.total {
		return false
	}
	switch st.State {
	case realtime.StateUnspecified, realtime.StateSyncing, realtime.StateDisconnected, realtime.StateError:
		_, end := t.window()
		return w.Total < end
	}
	return false
}

func (t *Table) setStatusNoted(st realtime.Status) {
	before, onDemand := t.shown, t.format.details.OnDemand
	t.setStatus(st, t.now)
	if t.shown != before {
		t.version++
	}
	if t.format.details.OnDemand != onDemand {
		t.reformat()
	}
}

// indexIn is the number of the anchor's row in w's order.
func (t *Table) indexIn(w realtime.WindowResult) int {
	for i, r := range w.Records {
		if r.UID == w.AnchorUID {
			return w.Offset + i
		}
	}
	for _, a := range t.anchors {
		if a.UID == w.AnchorUID {
			return w.Offset + a.Pos
		}
	}
	return w.Offset
}

func (t *Table) indexOf(uid string) int {
	for i, r := range t.rows {
		if r.Key.UID == uid {
			return t.off + i
		}
	}
	return -1
}

// hold lists the rows to keep in place in a window at off, the best first.
func (t *Table) hold(off int) []realtime.Anchor {
	t.anchors = t.anchors[:0]
	first, end := t.window()
	pin := -1
	if t.top <= 0 && t.Restless() {
		return nil // whoever sorts by that looks at the first ones, whichever they are
	}
	switch {
	case t.pointer >= 0 && !t.keyboard && !(t.follows && t.top <= 0):
		pin = t.RowAt(t.pointer)
	case t.sel.valid:
		pin = t.indexOf(t.sel.key.UID)
	}
	if pin >= 0 && t.pointer >= 0 && !t.keyboard && t.at(pin) == nil {
		pin = -1
	}
	if pin < first || pin >= end {
		if t.top <= 0 {
			return nil // at the top, new rows push the others down
		}
		pin = int(math.Ceil(t.top / t.rowH))
	}
	add := func(i int) {
		if r := t.at(i); r != nil {
			t.anchors = append(t.anchors, realtime.Anchor{UID: r.Key.UID, Pos: i - off})
		}
	}
	// Only from what stays on screen: after a jump there is nothing to hold.
	if pin < t.off || pin >= t.off+len(t.rows) {
		return nil
	}
	add(pin)
	for d := 1; pin+d < end || pin-d >= first; d++ {
		if pin+d < end {
			add(pin + d)
		}
		if pin-d >= first {
			add(pin - d)
		}
	}
	return t.anchors
}

// take makes w the rows of the Table.
func (t *Table) take(w realtime.WindowResult) {
	t.seen = append(t.seen[:0], t.onScreen()...)
	total, provisional := t.total, t.provisional
	wasAt, wasOff, wasRows := t.sel.index-t.off, t.off, t.rows
	inWindow := t.sel.valid && wasAt >= 0 && wasAt < len(wasRows)
	read := w.Reading != t.reading
	if read {
		t.reading = w.Reading
		if t.learn != nil {
			t.learn(w.Reading)
		}
	}

	t.old, t.byUID = t.byUID, t.old
	clear(t.byUID)
	rows := make([]*Row, len(w.Records))
	for i, rec := range w.Records {
		r := t.old[rec.UID]
		if r == nil || read || r.rec != rec || r.cols != rec.Columns.Latest() {
			n := t.format.row(rec, t.cols())
			if r != nil && r.looksLike(n) {
				r.rec, r.cols = n.rec, n.cols
			} else {
				r = n
			}
		}
		rows[i], t.byUID[rec.UID] = r, r
	}
	t.off, t.rows, t.total, t.provisional = w.Offset, rows, w.Total, w.Provisional

	if i := t.indexOf(t.sel.key.UID); t.sel.valid && i >= 0 {
		t.sel.index, t.sel.gone = i, false
	} else if inWindow {
		t.sel.gone = true
		t.sel.index = t.whereWas(wasRows, wasAt, wasOff)
	}

	if t.trouble != w.Trouble {
		t.trouble = w.Trouble
		t.version++
	}
	if t.total != total || t.provisional != provisional || !sameRows(t.seen, t.onScreen()) {
		t.version++
	}
}

// whereWas is where row at of the window rows would be now that it is gone:
// before the first of the rows after it that is still there.
func (t *Table) whereWas(rows []*Row, at, off int) int {
	for _, r := range rows[at+1:] {
		if i := t.indexOf(r.Key.UID); i >= 0 {
			return i
		}
	}
	for i := at - 1; i >= 0; i-- {
		if j := t.indexOf(rows[i].Key.UID); j >= 0 {
			return j + 1
		}
	}
	return min(off+at, t.total)
}

func sameRows(a, b []*Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Reformat formats the rows anew, when text is measured in another way.
func (t *Table) Reformat() { t.reformat() }

func (t *Table) reformat() {
	t.version++
	for i, r := range t.rows {
		n := t.format.row(r.rec, t.cols())
		t.rows[i], t.byUID[n.Key.UID] = n, n
	}
}
