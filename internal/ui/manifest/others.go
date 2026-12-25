package manifest

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Choice is what becomes of an Item that would change fields that others manage.
type Choice int

const (
	// LeaveObject sends nothing of it.
	LeaveObject Choice = iota
	// LeaveFields sends it without them.
	LeaveFields
	// TakeFields sends it with them, and they are klados' own then.
	TakeFields
)

// Fields are those of others that the Item would change, nil for none. The user
// is asked about them.
func (i *Item) Fields() []services.FieldConflict { return i.whole.Conflicts }

// Unnamed reports whether one of the Fields cannot be left out, as only another
// version of the kind has it.
func (i *Item) Unnamed() bool {
	return slices.ContainsFunc(i.Fields(), func(c services.FieldConflict) bool { return c.Unnamed })
}

// Count is how many Fields there are: one may have several managers.
func (i *Item) Count() int { return len(fieldNames(i.Fields())) }

// fieldNames has each field once.
func fieldNames(all []services.FieldConflict) (out []string) {
	for _, c := range all {
		if !slices.Contains(out, c.Field) {
			out = append(out, c.Field)
		}
	}
	return out
}

// without are the fields that are left out of the object.
func (i *Item) without() []string {
	if i.Choice == LeaveFields {
		return slices.Concat(i.Left, fieldNames(i.Fields()))
	}
	return i.Left
}

// LeftOut reports whether it is not sent, as its Fields are those of others.
func (i *Item) LeftOut() bool { return len(i.Fields()) > 0 && i.Choice == LeaveObject }

func (i *Item) manifest(create bool) backend.Manifest {
	return backend.Manifest{GVR: i.GVR, Object: i.sends, Create: create, Left: i.without()}
}

// ask asks the cluster what would become of the Item as the user has it now.
func (d *Draft) ask(i *Item) {
	i.sends = i.object
	if left := i.without(); len(left) > 0 {
		var err error
		if i.sends, err = services.Without(i.GVR, runtime.DeepCopyJSON(i.object), left); err != nil {
			i.State, i.Err = Barred, err
			return
		}
	}
	ctx, end := context.WithCancel(d.trial)
	i.end = end
	d.opt.Backend.Try(ctx, d.opt.Context, i.manifest(d.opt.Create), func(t backend.Trial, err error) {
		i.halt()
		if down(err) && d.Stage == Trying && !i.Again {
			d.Back()
			d.Trouble = "The cluster could not be asked: " + cluster.Cause(err)
			d.opt.Changed()
			return
		}
		i.tried(t, err)
		d.try()
		d.opt.Changed()
	})
}

// halt ends the trial that is on its way.
func (i *Item) halt() {
	if i.end != nil {
		i.end()
		i.end = nil
	}
}

func (i *Item) tried(t backend.Trial, err error) {
	refused := i.refused
	i.refused = nil
	if err != nil {
		i.State, i.Err = Barred, i.doc.Locate(err)
		return
	}
	if t.Untried != "" && refused != nil {
		t.Conflicts, t.Ticket = refused.Conflicts, refused.Ticket
	}
	i.State, i.Trial = Ready, t
	if len(t.Conflicts) > 0 {
		i.Again = i.Again || len(i.Fields()) > 0
		i.Left, i.Choice, i.whole, i.all = i.without(), LeaveObject, t, i.sends
	}
}

// open: it is not sent yet.
func (i *Item) open() bool { return i.State <= Barred }

// Sent reports whether it was sent, and may have taken effect.
func (i *Item) Sent() bool { return !i.open() && i.State != Unsent && i.State != Failed }

// Asked are the Items still to be sent that would change fields that others
// manage.
func (d *Draft) Asked() (out []*Item) {
	for _, item := range d.Items {
		if item.open() && len(item.Fields()) > 0 {
			out = append(out, item)
		}
	}
	return out
}

// Choose answers for some of those Asked. The Trial of an Item is then the one of
// what is sent; until that is there, the Item is Waiting.
func (d *Draft) Choose(c Choice, items ...*Item) {
	if d.Stage != Asking {
		return
	}
	for _, i := range items {
		if i.Choice == c && i.Err == nil {
			continue
		}
		i.halt()
		i.Choice, i.Err, i.State, i.Trial, i.sends = c, nil, Ready, i.whole, i.all
		if c == LeaveFields {
			i.State = Waiting
		}
	}
	d.try()
	d.opt.Changed()
}

// askAgain asks about the Items that the cluster refused, as they would change
// fields that others took, or changed, since the user was asked.
func (d *Draft) askAgain() {
	for _, i := range d.Items {
		if i.refused != nil {
			i.Left, i.whole, i.Choice = i.without(), backend.Trial{}, LeaveObject
			i.State, i.Err, i.Again = Waiting, nil, true
			d.Stage = Trying
		}
	}
	d.try()
}

// Waits is how many Items the cluster is still asked about.
func (d *Draft) Waits() int {
	return d.count(func(i *Item) bool { return i.State == Waiting })
}

// AskedAgain is how many Items are not sent yet as something changed since the user
// was asked.
func (d *Draft) AskedAgain() int {
	return d.count(func(i *Item) bool { return i.Again && i.open() })
}

func (d *Draft) count(is func(*Item) bool) (n int) {
	for _, item := range d.Items {
		if is(item) {
			n++
		}
	}
	return n
}

// how says what became of the fields of others: ", without 1 field of others".
func (i *Item) how() (out string) {
	counted := func(n int) string {
		if n == 1 {
			return "1 field"
		}
		return fmt.Sprint(n, " fields")
	}
	if i.Choice == TakeFields {
		out = ", with " + counted(i.Count()) + " taken over"
	}
	if n := len(i.without()); n > 0 {
		out += ", without " + counted(n) + " of others"
	}
	return out
}
