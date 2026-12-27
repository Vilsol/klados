package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// An object opens over the right of its list. Nothing of the list moves, what the drawer
// covers can be scrolled from under it, and the list goes on being used.
func TestAnObjectOpensOverItsList(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	there := func(thing) bool { return true }
	u.wheel("grid", "Pods", 1)
	table := u.client.list.T
	u.until("the end of the scrolling", func() bool { return table.Top() > 0 && !table.Frame(u.client.room, 600) })
	is := func() (out []thing) {
		for _, name := range []string{"Name", "Namespace", "Ready"} {
			out = append(out, u.wait("button", name, "", there))
		}
		return append(out, u.wait("item", pod(26), "", there), u.wait("item", pod(24), "", there))
	}
	titles, top, before := u.titles(), table.Top(), is()
	stays := func(when string) {
		t.Helper()
		testza.AssertEqual(t, titles, u.titles(), when)
		testza.AssertEqual(t, top, table.Top(), when)
		for i, now := range is() {
			testza.AssertEqual(t, [3]float32{before[i].X, before[i].Y, before[i].H}, [3]float32{now.X, now.Y, now.H}, when, now.Label)
		}
	}
	u.click("item", pod(26))
	u.sees("group", "Overview of Pod "+pod(26))
	stays("an object is open")
	edge := func() float32 { return u.wait("splitter", "Width of the object", "", there).X }

	// What it covers can be scrolled from under it, and the name stays.
	age := func() thing { return u.wait("button", "Age", "", there) }
	testza.AssertTrue(t, age().hidden)
	u.isAt("grid", "Pods")
	for i := 0; age().hidden || age().X+age().W < before[0].X+200; i++ {
		testza.AssertTrue(t, i < 60, "it is never in view")
		u.press("Right")
	}
	for range 10 {
		u.press("Right")
	}
	testza.AssertTrue(t, age().X+age().W <= edge(), age(), edge())
	u.sees("button", "Name")
	for range 60 {
		u.press("Left")
	}
	stays("scrolled there and back")

	// The wheel and the mouse are the drawer's where it is.
	drawer := u.wait("group", "Pod "+pod(26), "", there)
	for _, y := range []float32{40, 300, 500} {
		u.wheelAt(drawer.X+drawer.W/2, drawer.Y+y, 3)
	}
	stays("the wheel turned over the object")

	u.drag("splitter", "Width of the object", spot{0.5, 0.5}, spot{-20, 0.5})
	stays("the drawer is wider")
	u.click("item", pod(24))
	u.sees("group", "Overview of Pod "+pod(24))
	stays("another object is open")
	u.click("button", "Close the object")
	stays("it is closed")
}
