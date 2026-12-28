package view

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// outside asks for the values of a column that a family sorts by and that
// Records do not have (realtime.Outside). One question at a time, and the next
// one when the source wants it, somebody holds a View of the family, and
// somebody read rows since the last answer: a list that nobody looks at asks
// nothing. All but the atomics belongs to the family goroutine.
type outside struct {
	src    realtime.Outside
	column string

	looked, waits atomic.Bool
	answer        chan answer
	cancel        context.CancelFunc // of the question under way
	due           time.Time
	timer         *time.Timer
	answered      bool
}

type answer struct {
	reading *realtime.Reading
	again   time.Duration
	err     error
}

// awaited says whether the first answer is to come, for so many rows. A sort by
// the Records' own cells, nil, needs none.
func (o *outside) awaited(rows int) bool { return o != nil && !o.answered && rows > 0 }

// rest ends the question under way and the wait for the next.
func (o *outside) rest() {
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
	if o.timer != nil {
		o.timer.Stop()
	}
}

func (f *family) lookedAt() {
	f.out.looked.Store(true)
	if f.out.waits.Swap(false) {
		f.poke()
	}
}

// takeReading has the answer there is, if any, in the order: at once if the rows
// are in that of the sort, and with the settle check of the step if not yet.
func (f *family) takeReading(members []*member) {
	o := f.out
	var a answer
	select {
	case a = <-o.answer:
	default:
		return
	}
	if o.cancel == nil {
		return // it ended with the last who held a View
	}
	o.rest()
	o.answered, o.due = true, time.Now().Add(a.again)
	o.looked.Store(false)
	if a.reading != nil {
		f.sorter.values = a.reading.Columns[o.column]
		if f.settled {
			f.rebuild(f.scoped, f.sorter, members, "reading")
		}
	}
	f.swap(func() {
		f.trouble = ""
		if a.err != nil {
			f.trouble = a.err.Error()
		} else {
			f.reading = a.reading
		}
		// Also when nothing moved: it is by their looking again that they ask on.
		for _, m := range members {
			m.changed = m.changed || m.built
		}
	})
}

// ask asks if it is time to.
func (f *family) ask() {
	o := f.out
	f.views.mu.Lock()
	held := f.refs > 0
	f.views.mu.Unlock()
	if !held {
		o.rest()
		return
	}
	if o.cancel != nil || !realtime.LoadComplete(f.covState, f.stStatus) || len(f.scoped) == 0 {
		return
	}
	if o.answered && !o.looked.Load() {
		// Read between the two: whoever sets looked then finds waits unset.
		if o.waits.Store(true); !o.looked.Load() {
			return
		}
	}
	if wait := time.Until(o.due); wait > 0 {
		if o.timer != nil {
			o.timer.Stop()
		}
		o.timer = time.AfterFunc(wait, f.poke)
		return
	}
	ctx, cancel := context.WithCancel(f.views.ctx)
	o.cancel = cancel
	q := realtime.OutsideQuery{Context: f.scope.Context, GVR: f.scope.GVR, Namespaces: f.namespaces(), Column: o.column, Objects: len(f.scoped)}
	f.views.running.Go(func() {
		give := func(a answer) {
			select {
			case o.answer <- a:
				f.poke()
			case <-ctx.Done():
			}
		}
		defer caught.Panic(ctx, "asking for the values that a list is sorted by", func(err error) { give(answer{again: time.Minute, err: err}) })
		r, again, err := o.src.Read(ctx, q)
		give(answer{r, again, err})
	})
}

// namespaces are those that the rows can be of, nil for all.
func (f *family) namespaces() []string {
	if len(f.scope.Namespaces) > 0 {
		return f.scope.Namespaces
	}
	var out []string
	for _, st := range f.stores {
		ns := st.Key().Namespace
		if ns == "" {
			return f.covState.Filter
		}
		out = append(out, ns)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
