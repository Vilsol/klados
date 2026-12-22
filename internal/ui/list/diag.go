package list

import "math"

// Diag counts what the updates of a query did to the rows on screen, from the
// time it was asked for. The names are those the web client logs
// (frontend/src/lib/realtime/diag.ts) and its browser checks read.
type Diag struct {
	Updates, LoadingUpdates int
	// Disturbed updates moved rows that stayed, put new ones above them, or
	// left none of them. How many rows: Moved, InsertedAbove; how often none
	// was left: Replaced.
	Disturbed, LoadingDisturbed    int
	Moved, InsertedAbove, Replaced int
	// Resorts is how often the order asked for replaced the one the rows
	// arrived in. That moved ResortMoved rows, and is no disturbance.
	Resorts, ResortMoved int
	// DetailsUpdates came while the details of a metadata-first load did.
	DetailsUpdates, DetailsDisturbed int
}

// Diag is about the query that the rows on screen answer.
func (t *Table) Diag() Diag { return t.diag }

// note counts an update of the rows on screen that were at the places before.
func (d *Diag) note(t *Table, before map[string]int, loading, resorted, details bool) {
	moved, inserted, above, kept, now := 0, 0, 0, 0, 0
	t.Rows(func(_ int, y float32, r *Row) {
		if r == nil {
			return
		}
		now++
		was, stayed := before[r.Key.UID]
		if !stayed {
			above++
			return
		}
		kept++
		inserted, above = inserted+above, 0
		if was != place(y) {
			moved++
		}
	})
	replaced := len(before) > 0 && now > 0 && kept == 0
	disturbed := moved > 0 || inserted > 0 || replaced

	d.Updates++
	if resorted {
		d.Resorts++
		d.ResortMoved += moved
		return
	}
	count := func(updates, disturbances *int) {
		*updates++
		if disturbed {
			*disturbances++
		}
	}
	if loading {
		count(&d.LoadingUpdates, &d.LoadingDisturbed)
	}
	if details {
		count(&d.DetailsUpdates, &d.DetailsDisturbed)
	}
	if disturbed {
		d.Disturbed++
		d.Moved += moved
		d.InsertedAbove += inserted
		if replaced {
			d.Replaced++
		}
	}
}

func place(y float32) int { return int(math.Round(float64(y))) }

// places are where the rows on screen are.
func (t *Table) places() map[string]int {
	clear(t.placed)
	t.Rows(func(_ int, y float32, r *Row) {
		if r != nil {
			t.placed[r.Key.UID] = place(y)
		}
	})
	return t.placed
}
