package view

import (
	"cmp"
	"context"
	"math/bits"
	"runtime"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// entry is one row of an order: the Record and its precomputed sort key.
type entry struct {
	key realtime.Cell
	rec *realtime.Record
}

// sorter is realtime.CompareRecords over entries, or, with seq, arrival
// order (realtime.View's provisional order): seq numbers each UID by
// arrival and entry.key carries the number as an int cell. With outside the
// keys are the values of a column that Records do not have.
type sorter struct {
	id      string
	desc    bool
	seq     map[string]uint64
	outside bool
	values  map[realtime.ObjectName]float64
}

func arrivalSorter(seq map[string]uint64) sorter { return sorter{seq: seq} }

func newSorter(s realtime.Sort) sorter {
	if s.ColumnID == "" {
		return sorter{}
	}
	return sorter{id: realtime.SortCellID(s.ColumnID), desc: s.Descending}
}

func (s sorter) entry(r *realtime.Record) entry {
	if s.seq != nil {
		return entry{key: realtime.IntCell(int64(s.seq[r.UID])), rec: r}
	}
	if s.id == "" {
		return entry{rec: r}
	}
	if s.outside {
		if v, ok := s.values[realtime.ObjectName{Namespace: r.Namespace, Name: r.Name}]; ok {
			return entry{key: realtime.DoubleCell(v), rec: r}
		}
		return entry{rec: r}
	}
	c, _ := r.OwnCell(s.id)
	return entry{key: c, rec: r}
}

func (s sorter) cmp(a, b *entry) int {
	if s.seq != nil {
		if c := cmp.Compare(uint64(a.key.Int()), uint64(b.key.Int())); c != 0 {
			return c
		}
		return strings.Compare(a.rec.UID, b.rec.UID)
	}
	if s.id == "" {
		return byName(a, b)
	}
	aEmpty := a.key.IsNull() || a.key.IsState()
	bEmpty := b.key.IsNull() || b.key.IsState()
	switch {
	case aEmpty && !bEmpty:
		return 1
	case !aEmpty && bEmpty:
		return -1
	case !aEmpty:
		c := compareCells(a.key, b.key)
		if s.desc {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	if s.outside {
		return byName(a, b)
	}
	return strings.Compare(a.rec.UID, b.rec.UID)
}

func byName(a, b *entry) int {
	if c := compareNatural(a.rec.Namespace, b.rec.Namespace); c != 0 {
		return c
	}
	if c := compareNatural(a.rec.Name, b.rec.Name); c != 0 {
		return c
	}
	return strings.Compare(a.rec.UID, b.rec.UID)
}

// sameKey reports whether a and b (the same object) sort to the same place.
func (s sorter) sameKey(a, b *entry) bool {
	if s.id == "" && s.seq == nil {
		return a.rec.Namespace == b.rec.Namespace && a.rec.Name == b.rec.Name
	}
	return a.key == b.key
}

const (
	blockMax  = 512
	blockMin  = blockMax / 4
	blockFill = blockMax * 3 / 4
)

// order is the ordered index of a View: sorted blocks of at most blockMax
// entries with a Fenwick tree over their sizes, so insert, remove, rank and
// locate cost O(log n) plus a move of at most blockMax entries, never O(n).
type order struct {
	s      sorter
	blocks [][]entry
	fen    []int
	n      int
}

func newOrder(s sorter) *order { return &order{s: s} }

func (o *order) Len() int {
	if o == nil {
		return 0
	}
	return o.n
}

// build replaces the contents with sorted, which must be in order.
func (o *order) build(sorted []entry) {
	o.blocks = o.blocks[:0]
	for i := 0; i < len(sorted); i += blockFill {
		b := make([]entry, min(blockFill, len(sorted)-i), blockMax+1)
		copy(b, sorted[i:])
		o.blocks = append(o.blocks, b)
	}
	o.n = len(sorted)
	o.rebuildFen()
}

func (o *order) rebuildFen() {
	o.fen = slices.Grow(o.fen[:0], len(o.blocks)+1)[:len(o.blocks)+1]
	clear(o.fen)
	for i, b := range o.blocks {
		for j := i + 1; j < len(o.fen); j += j & -j {
			o.fen[j] += len(b)
		}
	}
}

func (o *order) fenAdd(bi, d int) {
	for j := bi + 1; j < len(o.fen); j += j & -j {
		o.fen[j] += d
	}
}

// prefix is the number of entries in blocks [0, bi).
func (o *order) prefix(bi int) int {
	sum := 0
	for j := bi; j > 0; j -= j & -j {
		sum += o.fen[j]
	}
	return sum
}

// locate returns the block and position of the idx-th entry.
func (o *order) locate(idx int) (int, int) {
	pos, rem := 0, idx
	for step := 1 << (bits.Len(uint(len(o.blocks))) - 1); step > 0; step >>= 1 {
		if next := pos + step; next <= len(o.blocks) && o.fen[next] <= rem {
			pos = next
			rem -= o.fen[next]
		}
	}
	return pos, rem
}

// search finds where e is or would go.
func (o *order) search(e *entry) (bi, pos int, found bool) {
	if len(o.blocks) == 0 {
		return 0, 0, false
	}
	bi, _ = slices.BinarySearchFunc(o.blocks, e, func(b []entry, t *entry) int {
		return o.s.cmp(&b[len(b)-1], t)
	})
	if bi == len(o.blocks) {
		bi--
	}
	b := o.blocks[bi]
	pos, found = slices.BinarySearchFunc(b, e, func(x entry, t *entry) int { return o.s.cmp(&x, t) })
	return bi, pos, found
}

func (o *order) insert(e entry) {
	if len(o.blocks) == 0 {
		b := make([]entry, 1, blockMax+1)
		b[0] = e
		o.blocks = append(o.blocks, b)
		o.n = 1
		o.rebuildFen()
		return
	}
	bi, pos, _ := o.search(&e)
	o.blocks[bi] = slices.Insert(o.blocks[bi], pos, e)
	o.n++
	o.fenAdd(bi, 1)
	if len(o.blocks[bi]) > blockMax {
		b := o.blocks[bi]
		half := len(b) / 2
		right := make([]entry, len(b)-half, blockMax+1)
		copy(right, b[half:])
		clear(b[half:])
		o.blocks[bi] = b[:half]
		o.blocks = slices.Insert(o.blocks, bi+1, right)
		o.rebuildFen()
	}
}

func (o *order) remove(e *entry) bool {
	bi, pos, found := o.search(e)
	if !found {
		return false
	}
	b := o.blocks[bi]
	o.blocks[bi] = slices.Delete(b, pos, pos+1)
	o.n--
	o.fenAdd(bi, -1)
	switch b = o.blocks[bi]; {
	case len(b) == 0:
		o.blocks = slices.Delete(o.blocks, bi, bi+1)
		o.rebuildFen()
	case len(b) < blockMin && len(o.blocks) > 1:
		nb := bi + 1
		if nb == len(o.blocks) {
			nb = bi - 1
		}
		lo, hi := min(bi, nb), max(bi, nb)
		if len(o.blocks[lo])+len(o.blocks[hi]) <= blockFill {
			o.blocks[lo] = append(o.blocks[lo], o.blocks[hi]...)
			o.blocks = slices.Delete(o.blocks, hi, hi+1)
			o.rebuildFen()
		}
	}
	return true
}

// replace swaps the Record of the entry equal to e for r, which sorts to the
// same place.
func (o *order) replace(e *entry, r *realtime.Record) bool {
	bi, pos, found := o.search(e)
	if found {
		o.blocks[bi][pos].rec = r
	}
	return found
}

// last returns the last entry, or nil.
func (o *order) last() *entry {
	if o == nil || o.n == 0 {
		return nil
	}
	b := o.blocks[len(o.blocks)-1]
	return &b[len(b)-1]
}

func (o *order) rank(e *entry) (int, bool) {
	if o == nil {
		return 0, false
	}
	bi, pos, found := o.search(e)
	if !found {
		return 0, false
	}
	return o.prefix(bi) + pos, true
}

// appendRange appends the Records of [off, off+limit) to out.
func (o *order) appendRange(out []*realtime.Record, off, limit int) []*realtime.Record {
	if o == nil || off >= o.n || limit <= 0 {
		return out
	}
	bi, pos := o.locate(max(0, off))
	for ; bi < len(o.blocks) && limit > 0; bi++ {
		for _, e := range o.blocks[bi][pos:] {
			if limit == 0 {
				break
			}
			out = append(out, e.rec)
			limit--
		}
		pos = 0
	}
	return out
}

func (o *order) each(fn func(*entry)) {
	if o == nil {
		return
	}
	for _, b := range o.blocks {
		for i := range b {
			fn(&b[i])
		}
	}
}

// sameRecords reports whether a and b list the same Records in the same
// order.
func sameRecords(a, b *order) bool {
	if a.Len() != b.Len() {
		return false
	}
	if a.Len() == 0 {
		return true
	}
	bi, pos := 0, 0
	same := true
	a.each(func(e *entry) {
		if !same {
			return
		}
		if b.blocks[bi][pos].rec != e.rec {
			same = false
			return
		}
		if pos++; pos == len(b.blocks[bi]) {
			bi, pos = bi+1, 0
		}
	})
	return same
}

// filterChunks returns the entries of chunks (in order) that keep accepts,
// and the sum of the counts it reported; large inputs are split over every core.
// keep must be safe for concurrent use.
func filterChunks(chunks [][]entry, n int, keep func(*entry) (bool, counts)) ([]entry, counts) {
	procs := min(runtime.GOMAXPROCS(0), 16)
	if n < parallelSortMin || procs < 2 || len(chunks) < 2 {
		return filterSeq(chunks, keep)
	}
	type part struct {
		sel     []entry
		pending counts
	}
	parts := make([]part, procs)
	per := (len(chunks) + procs - 1) / procs
	var wg caught.Group
	for p := range parts {
		lo, hi := min(p*per, len(chunks)), min((p+1)*per, len(chunks))
		wg.Go(context.Background(), "sorting and filtering a list", func() { parts[p].sel, parts[p].pending = filterSeq(chunks[lo:hi], keep) })
	}
	wg.Wait()
	total := 0
	var pending counts
	for _, p := range parts {
		total += len(p.sel)
		pending = pending.add(p.pending)
	}
	out := make([]entry, 0, total)
	for _, p := range parts {
		out = append(out, p.sel...)
	}
	return out, pending
}

func filterSeq(chunks [][]entry, keep func(*entry) (bool, counts)) ([]entry, counts) {
	var out []entry
	var pending counts
	for _, c := range chunks {
		for i := range c {
			ok, p := keep(&c[i])
			pending = pending.add(p)
			if ok {
				out = append(out, c[i])
			}
		}
	}
	return out, pending
}

// chunked splits sorted into pieces for filterChunks.
func chunked(sorted []entry) [][]entry {
	var out [][]entry
	for i := 0; i < len(sorted); i += blockMax {
		out = append(out, sorted[i:min(i+blockMax, len(sorted))])
	}
	return out
}

const parallelSortMin = 1 << 15

// sortEntries sorts es by s, on every core for large inputs: chunks sorted in
// parallel, then merged pairwise in parallel rounds.
func sortEntries(es []entry, s sorter) {
	cmp := func(a, b entry) int { return s.cmp(&a, &b) }
	procs := min(runtime.GOMAXPROCS(0), 16)
	if len(es) < parallelSortMin || procs < 2 {
		slices.SortFunc(es, cmp)
		return
	}
	chunk := (len(es) + procs - 1) / procs
	var wg caught.Group
	for lo := 0; lo < len(es); lo += chunk {
		part := es[lo:min(lo+chunk, len(es))]
		wg.Go(context.Background(), "sorting and filtering a list", func() { slices.SortFunc(part, cmp) })
	}
	wg.Wait()
	src, dst := es, make([]entry, len(es))
	for width := chunk; width < len(es); width *= 2 {
		for lo := 0; lo < len(es); lo += 2 * width {
			mid, hi := min(lo+width, len(es)), min(lo+2*width, len(es))
			wg.Go(context.Background(), "sorting and filtering a list", func() { merge(dst[lo:hi], src[lo:mid], src[mid:hi], s) })
		}
		wg.Wait()
		src, dst = dst, src
	}
	if &src[0] != &es[0] {
		copy(es, src)
	}
}

func merge(dst, a, b []entry, s sorter) {
	i, j, k := 0, 0, 0
	for i < len(a) && j < len(b) {
		if s.cmp(&b[j], &a[i]) < 0 {
			dst[k] = b[j]
			j++
		} else {
			dst[k] = a[i]
			i++
		}
		k++
	}
	k += copy(dst[k:], a[i:])
	copy(dst[k:], b[j:])
}
