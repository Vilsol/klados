package manifest

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const (
	takeOver = "Take over fields that others manage?"
	differ   = "They differ. "
	unnamed  = "Only another version of the kind has this field, so it can be taken over, and not left out. To leave it as it is, cancel, and remove what stands for it from the text."
)

// Page is what there is to say about the Items together, in the words of every
// frontend.
type Page struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	// Send is the button that sends them, "" while there is none, and Off why it is off.
	Send string `json:"send,omitempty"`
	Off  string `json:"off,omitempty"`
	// Why nothing can be sent, whatever is chosen.
	Why string `json:"why,omitempty"`
	// Others is about fields that others manage, and Notes are what else to know
	// before they are sent.
	Others  string `json:"others,omitempty"`
	Untried string `json:"untried,omitempty"`
	Filled  string `json:"filled,omitempty"`
}

// Objects counts them: "1 object".
func Objects(n int) string { return counted(n, "object") }

func counted(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprint(n, " ", what, "s")
}

func (d *Draft) Page() Page {
	verb, done, in := "Apply", "Applied", " to "
	if d.opt.Create {
		verb, done, in = "Create", "Created", " in "
	}
	p := Page{Summary: d.Summary()}
	cluster := d.opt.Cluster
	switch d.Stage {
	case Trying:
		p.Title = "Asking " + cluster + " what would change"
		if len(d.Items) > 0 {
			p.Title += fmt.Sprintf(" (%d of %d)", d.Tried(), len(d.Items))
		}
	case Asking:
		n, untried := len(d.Sendable()), d.Untried()
		p.Title, p.Send, p.Off = verb+" "+Objects(n)+in+cluster+"?", verb+" "+Objects(n), d.Locked()
		if n == 0 {
			p.Send = verb
		}
		if p.Off != "" {
			p.Why = "Nothing can be sent: " + p.Off + "."
		}
		if untried == n && n > 0 {
			p.Send += ", untried"
		} else if untried > 0 {
			p.Send += fmt.Sprintf(", %d untried", untried)
		}
		switch waits := d.Waits(); {
		case n == 0 && len(d.Asked()) > 0:
			p.Title, p.Off = takeOver, "say first what becomes of the fields that others manage"
		case n == 0:
			p.Title, p.Off = "None of it can be sent to "+cluster, "there is nothing that can be sent"
		case waits > 0:
			p.Off = "the cluster is still asked about " + Objects(waits)
		}
		d.notes(&p, untried)
	case Sending:
		p.Title = verb + " " + Objects(len(d.Items)) + ": on the way"
	case Done:
		if p.Title = done + " in " + cluster; !d.Complete() {
			p.Title = "Not all of it was done in " + cluster
		}
	}
	return p
}

func (d *Draft) notes(p *Page, untried int) {
	if n := d.AskedAgain(); n > 0 {
		p.Others = Objects(n) + " not sent yet, as something changed since you were asked."
	}
	if asked := d.Asked(); len(asked) > 0 {
		fields := 0
		for _, i := range asked {
			fields += i.Count()
		}
		if p.Others != "" {
			p.Others += " "
		}
		p.Others += "Applying this to " + d.opt.Cluster + " would change " + counted(fields, "field") + " of " + Objects(len(asked)) + " that others manage, such as an autoscaler or another tool."
	}
	if untried == 1 {
		p.Untried = "1 object was not tried, so nobody checked what it changes. It would be sent as it is shown."
	} else if untried > 1 {
		p.Untried = fmt.Sprint(untried, " objects were not tried, so nobody checked what they change. They would be sent as they are shown.")
	}
	switch n := len(slices.DeleteFunc(d.Sendable(), func(i *Item) bool { return !i.filled })); {
	case d.opt.Create:
	case n == 1:
		p.Filled = "1 object says no namespace, and goes to " + d.opt.Namespace + "."
	case n > 1:
		p.Filled = fmt.Sprint(n, " objects say no namespace, and go to ", d.opt.Namespace, ".")
	}
}

// Sign tells the states of an Item apart, without the tone too.
func (i *Item) Sign() (string, list.Tone) {
	switch i.State {
	case Ready:
		switch {
		case i.LeftOut():
			return "!", list.Warn
		case i.Trial.Untried != "":
			return "?", list.Info
		case !i.Trial.Exists:
			return "+", list.OK
		case i.Trial.Lines == nil:
			return "=", list.Neutral
		}
		return "~", list.Info
	case Created:
		return "+", list.OK
	case Changed:
		return "~", list.OK
	case Same:
		return "=", list.Neutral
	case Barred, Failed:
		return "×", list.Bad
	case Unsure, Unsent:
		return "!", list.Warn
	}
	return "…", list.Neutral
}

// Detail is what to show of an Item.
type Detail struct {
	// Fields are those of others that the user is asked about, nil if they are not.
	Fields []services.FieldConflict
	// Changes are what it changes, and Says what there is to say about that, or in its place.
	Changes []yamledit.Line
	Says    string
	// Values is nil if nothing of that is a value of a Secret.
	Values *Values
}

func (d *Draft) Detail(i *Item) (out Detail) {
	hides := false
	if d.Stage == Asking && i.open() && len(i.Fields()) > 0 {
		out.Fields, hides = i.Fields(), i.whole.Open != nil
		if hides && i.reveals {
			out.Fields = i.whole.Open
		}
	}
	switch {
	case i.LeftOut() && out.Fields != nil: // which says it
	case len(i.Trial.Lines) == 0, i.Err != nil, i.State == Waiting, i.LeftOut():
		err := i.Err
		if held, is := errors.AsType[*withheld](err); is {
			if hides = true; i.reveals {
				err = held.whole
			}
		}
		out.Says = i.Title() + " " + i.says(err)
	default:
		if out.Changes = i.Trial.Lines; i.Trial.Values != nil {
			if hides = true; i.reveals {
				out.Changes = i.Trial.Values
			}
		}
		if i.Trial.Untried != "" {
			out.Says = i.Title() + " " + i.Says()
		}
	}
	if hides {
		out.Values = i.values()
	}
	return out
}

// Unshown is why the values of a field are not shown, "" if they are.
func Unshown(c services.FieldConflict) string {
	switch {
	case c.Unnamed:
		return differ + unnamed
	case c.Hidden:
		return differ + "The values are not shown."
	}
	return ""
}

// Answer is a Choice that the user has for some of the Items Asked.
type Answer struct {
	Choice Choice `json:"choice"`
	Label  string `json:"label"`
	// Then is what comes of it.
	Then   string `json:"then"`
	Chosen bool   `json:"chosen,omitempty"`
	// Off is why it cannot be chosen.
	Off string `json:"off,omitempty"`
}

func Answers(items []*Item) []Answer {
	out := []Answer{
		{Choice: LeaveObject, Label: "Leave the object out", Then: "Nothing of the object is sent."},
		{Choice: LeaveFields, Label: "Leave those fields out", Then: "Left out, these fields stay as they are and the rest is applied."},
		{Choice: TakeFields, Label: "Take them over", Then: "Taken over, they are klados' own, and who managed them may still change them back."},
	}
	if len(items) > 1 {
		out[0].Label = "Leave the objects out"
	}
	for n := range out {
		out[n].Chosen = !slices.ContainsFunc(items, func(i *Item) bool { return i.Choice != out[n].Choice })
	}
	if slices.ContainsFunc(items, (*Item).Unnamed) {
		out[LeaveFields].Off = unnamed
	}
	return out
}
