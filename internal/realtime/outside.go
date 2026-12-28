package realtime

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/types"
)

// Outside has columns whose values are not in the objects, but are asked for
// elsewhere, of all objects of a Scope at once: what pods and nodes use. A
// View sorts by them as by any other column (docs/REALTIME_REDESIGN.md,
// section 23); it neither filters nor counts by them, and Records do not
// have them.
type Outside interface {
	// Has says whether the column of a kind is one.
	Has(gvr, column string) bool
	// Read asks once, and again says how long to wait before the next time,
	// also after an error. It may answer with the Reading that somebody else
	// got a moment ago. An error is for the user to read.
	Read(ctx context.Context, q OutsideQuery) (r *Reading, again time.Duration, err error)
}

// OutsideQuery is about all objects of a kind in the namespaces, nil for all.
type OutsideQuery struct {
	Context, GVR string
	Namespaces   []string
	Column       string
	// Objects is how many there are: past a number it is refused unasked.
	Objects int
}

// ObjectName is an object of a kind, whichever has the name at the time.
type ObjectName = types.NamespacedName

// Reading is an answer of Outside: numbers by column and object. It has the
// column asked for, and others that came along. It never changes.
type Reading struct {
	At      time.Time
	Columns map[string]map[ObjectName]float64
}

// Value is that of an object; ok is false when nothing is known of it.
func (r *Reading) Value(column, namespace, name string) (v float64, ok bool) {
	if r == nil {
		return 0, false
	}
	v, ok = r.Columns[column][ObjectName{Namespace: namespace, Name: name}]
	return v, ok
}
