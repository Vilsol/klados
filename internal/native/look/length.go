package look

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"math"
	"slices"

	"github.com/go-gui-org/go-gui/gui"
)

// Component is a part of the window that has sizes of its own.
type Component struct {
	// ID is that before the "." in the IDs of its sizes.
	ID, Name, Help string
	// Group is one of Groups.
	Group string
	Sizes []*Length
}

// The groups of components.
const (
	Shared   = "Shared"
	Controls = "Buttons and fields"
	Lists    = "Lists and tables"
	Pages    = "Pages"
	Window   = "Window"
)

// Groups are all of them, in the order in which they are shown.
var Groups = []string{Shared, Controls, Lists, Pages, Window}

// Length is one of klados' sizes. What is set of it changes on the UI goroutine only,
// and whoever draws asks for it each time.
type Length struct {
	// ID is "button.pad-x", under which the user's own is kept.
	ID string
	Of *Component
	// Name says what it is within the component, and Help what the name does not say.
	Name, Help string
	// Default is the size, in pixels at the usual text size, Least to Most is what the
	// user can have in place of it, and Step the difference to notice.
	Default, Least, Most, Step float32

	set  float32
	also []string
}

var (
	components []*Component
	lengths    = map[string]*Length{}
	// ownSizes tells the sizes of the user in the name of a Theme from others, "" for none.
	ownSizes string
	// usual: klados' own sizes hold, whatever the user has (Scope).
	usual bool
)

// Components are all of them, in the order of sizes.go.
func Components() []*Component { return components }

// Sized is a size by its ID, nil if there is none.
func Sized(id string) *Length { return lengths[id] }

func component(id, name string) *Component {
	c := &Component{ID: id, Name: name, Group: Window}
	components = append(components, c)
	return c
}

func (c *Component) under(group string) *Component {
	c.Group = group
	return c
}

func (c *Component) about(help string) *Component {
	c.Help = help
	return c
}

func (c *Component) size(id, name string, px, least, most, step float32) *Length {
	l := &Length{ID: c.ID + "." + id, Of: c, Name: name, Default: px, Least: least, Most: most, Step: step, set: px}
	if lengths[l.ID] != nil {
		panic("two sizes " + l.ID)
	}
	lengths[l.ID] = l
	c.Sizes = append(c.Sizes, l)
	return l
}

// line is the border of a component.
func (c *Component) line() *Length {
	return c.size("border", "Line around it", 1, 0, 8, 1).about("It stays as wide whatever the size of the text.")
}

func (l *Length) about(help string) *Length {
	l.Help = help
	return l
}

// in names the other components that have the size, by their IDs.
func (l *Length) in(components ...string) *Length {
	l.also = components
	return l
}

// Also are the other components that have the size.
func (l *Length) Also() (out []*Component) {
	for _, c := range components {
		if slices.Contains(l.also, c.ID) {
			out = append(out, c)
		}
	}
	return out
}

// Px is the size with the user's text size, and nothing for no size.
func (l *Length) Px() float32 {
	if l == nil {
		return 0
	}
	return Px(l.Set())
}

// Border is the size as a line, which does not grow with the text.
func (l *Length) Border() gui.Border { return gui.BorderPx(l.Set()) }

// Set is what is set of it, at the usual text size: for text, whose functions here take
// it so.
func (l *Length) Set() float32 {
	if usual {
		return l.Default
	}
	return l.set
}

// Users is what the user has it at, also where klados' own sizes hold.
func (l *Length) Users() float32 { return l.set }

// Gap is the size between the parts of a container.
func (l *Length) Gap() gui.Spacing { return gui.SpacingPx(l.Px()) }

// Radius is the size as a corner.
func (l *Length) Radius() gui.Radius { return gui.RadiusPx(l.Px()) }

// Fits says why the user cannot have the size px, nil if they can.
func (l *Length) Fits(px float64) error {
	if !(px >= float64(l.Least) && px <= float64(l.Most)) {
		return fmt.Errorf("%s is from %v to %v", l.Name, l.Least, l.Most)
	}
	return nil
}

// Measure is what the sizes are drawn with: another one once the text or a size of the
// user is another one, for whoever keeps what it drew.
type Measure struct {
	scale float32
	own   string
}

// Measured is the Measure of now.
func Measured() Measure {
	if usual {
		return Measure{scale: Scale()}
	}
	return Measure{Scale(), ownSizes}
}

// Pad is the space around the content of something.
func Pad(y, x *Length) gui.Padding { return gui.PadVH(y.Px(), x.Px()) }

// PadAll is Pad with the same on every side.
func PadAll(l *Length) gui.Padding { return gui.PadAll(l.Px()) }

// Scale is how large text is, of its usual size. The toolkit's own copy of the theme is
// large, and this is asked for with every shape.
func Scale() float32 { return gui.DefaultTextStyle.Size / usualBody }

// usualBody is the size of the toolkit's body text at the usual text size.
const usualBody = 14

// Px is a length that is no text, with the user's text size: whole, so that borders stay
// sharp, and never nothing. Text has Size.
func Px(px float32) float32 {
	return max(float32(math.Round(float64(px*Scale()))), min(px, 1))
}

// SetSizes has the sizes of the user hold, by ID, and klados' own for all others. What is
// no size of klados, or out of its bounds, is left out. A Theme made from now on has a
// name of its own, by which whoever keeps what it drew knows that it is not right any more.
func SetSizes(own map[string]float64) {
	h, any := fnv.New64a(), false
	for _, c := range components {
		for _, l := range c.Sizes {
			l.set = l.Default
			if px, has := own[l.ID]; has && l.Fits(px) == nil && float32(px) != l.Default {
				l.set, any = float32(px), true
				fmt.Fprint(h, l.ID, "=", l.set, ";")
			}
		}
	}
	if ownSizes = ""; any {
		ownSizes = fmt.Sprintf("%x", cmp.Or(h.Sum64(), 1))
	}
}
