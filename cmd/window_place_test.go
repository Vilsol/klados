//go:build !headless

package cmd

import (
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/Vilsol/klados/internal/session"
)

type fakeWindow struct {
	at                               application.Rect
	minimised, maximised, fullscreen bool
}

func (w fakeWindow) Bounds() application.Rect { return w.at }
func (w fakeWindow) IsMinimised() bool        { return w.minimised }
func (w fakeWindow) IsMaximised() bool        { return w.maximised }
func (w fakeWindow) IsFullscreen() bool       { return w.fullscreen }

func rect(x, y, width, height int) application.Rect {
	return application.Rect{X: x, Y: y, Width: width, Height: height}
}

var (
	oneScreen = []application.Rect{rect(0, 0, 1920, 1080)}
	// A second one to the left and one above, as macOS and Windows count them too.
	threeScreens = []application.Rect{rect(0, 0, 1920, 1080), rect(-2560, 0, 2560, 1440), rect(0, -1080, 1920, 1080)}
)

func TestOpenedAt(t *testing.T) {
	for name, c := range map[string]struct {
		saved   string
		screens []application.Rect
		ok      bool
	}{
		"where it was":                        {`{"x":100,"y":50,"width":800,"height":600,"placed":true}`, oneScreen, true},
		"at the left edge":                    {`{"x":0,"y":50,"width":800,"height":600,"placed":true}`, oneScreen, true},
		"over the left edge, as Windows does": {`{"x":-7,"y":0,"width":800,"height":600,"placed":true}`, oneScreen, true},
		"in the corner":                       {`{"x":0,"y":0,"width":800,"height":600,"placed":true}`, oneScreen, true},
		"older, saved on Wayland":             {`{"x":26,"y":23,"width":800,"height":600}`, oneScreen, false},
		"nothing saved":                       {`{}`, oneScreen, false},
		"on the second screen":                {`{"x":-2000,"y":200,"width":800,"height":600,"placed":true}`, threeScreens, true},
		"on the screen above":                 {`{"x":300,"y":-900,"width":800,"height":600,"placed":true}`, threeScreens, true},
		"on a screen that is gone":            {`{"x":-2000,"y":200,"width":800,"height":600,"placed":true}`, oneScreen, false},
		"minimised on Windows":                {`{"x":-32000,"y":-32000,"width":160,"height":28,"placed":true}`, threeScreens, false},
		"a corner that is too small to drag":  {`{"x":1880,"y":200,"width":800,"height":600,"placed":true}`, oneScreen, false},
		"the title bar below the screen":      {`{"x":100,"y":1070,"width":800,"height":600,"placed":true}`, oneScreen, false},
		"the title bar above the screen":      {`{"x":100,"y":-40,"width":800,"height":600,"placed":true}`, oneScreen, false},
		"half of it below the screen":         {`{"x":100,"y":800,"width":800,"height":600,"placed":true}`, oneScreen, true},
		"larger than the screen":              {`{"x":-100,"y":10,"width":5000,"height":3000,"placed":true}`, oneScreen, true},
		"no screens: the system decides":      {`{"x":100,"y":50,"width":800,"height":600,"placed":true}`, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			var saved session.WindowState
			testza.AssertNoError(t, json.Unmarshal([]byte(c.saved), &saved))
			x, y, ok := openedAt(saved, c.screens)
			testza.AssertEqual(t, c.ok, ok)
			testza.AssertEqual(t, [2]int{saved.X, saved.Y}, [2]int{x, y})
		})
	}
}

func TestOpenedSize(t *testing.T) {
	testza.AssertEqual(t, defaultSize, openedSize(session.WindowState{}))
	testza.AssertEqual(t, defaultSize, openedSize(session.WindowState{X: -32000, Y: -32000, Width: 160, Height: 28}))
	testza.AssertEqual(t, application.Size{Width: 900, Height: 650}, openedSize(session.WindowState{Width: 900, Height: 650}))
}

func TestPlaceOf(t *testing.T) {
	saved := session.WindowState{X: 100, Y: 50, Width: 900, Height: 650, Placed: true}
	was := saved
	was.Maximised = true
	for name, c := range map[string]struct {
		win     fakeWindow
		saved   session.WindowState
		screens []application.Rect
		want    session.WindowState
	}{
		"moved": {fakeWindow{at: rect(300, 200, 1000, 700)}, saved, oneScreen,
			session.WindowState{X: 300, Y: 200, Width: 1000, Height: 700, Placed: true}},
		"no longer maximised": {fakeWindow{at: rect(300, 200, 1000, 700)}, was, oneScreen,
			session.WindowState{X: 300, Y: 200, Width: 1000, Height: 700, Placed: true}},
		"closed":      {fakeWindow{}, saved, oneScreen, saved},
		"minimised":   {fakeWindow{at: rect(-32000, -32000, 160, 28), minimised: true}, saved, oneScreen, saved},
		"full-screen": {fakeWindow{at: rect(0, 0, 1920, 1080), fullscreen: true}, saved, oneScreen, saved},
		"maximised":   {fakeWindow{at: rect(0, 0, 1920, 1080), maximised: true}, saved, oneScreen, was},
		"maximised on another screen": {fakeWindow{at: rect(-2560, 0, 2560, 1440), maximised: true}, saved, threeScreens,
			session.WindowState{X: -1730, Y: 395, Width: 900, Height: 650, Placed: true, Maximised: true}},
		"maximised, never seen otherwise": {fakeWindow{at: rect(0, 0, 1920, 1080), maximised: true}, session.WindowState{}, oneScreen,
			session.WindowState{X: 320, Y: 140, Width: 1280, Height: 800, Placed: true, Maximised: true}},
		"on Wayland, which says no place": {fakeWindow{at: rect(0, 0, 1000, 700)}, saved, nil,
			session.WindowState{X: 100, Y: 50, Width: 1000, Height: 700, Placed: true}},
		"tiled on Wayland": {fakeWindow{at: rect(0, 0, 950, 1000), maximised: true}, saved, nil,
			session.WindowState{X: 100, Y: 50, Width: 950, Height: 1000, Placed: true}},
		"full-screen on Wayland": {fakeWindow{at: rect(0, 0, 1920, 1080), fullscreen: true}, saved, nil, saved},
	} {
		t.Run(name, func(t *testing.T) {
			testza.AssertEqual(t, c.want, placeOf(c.win, c.saved, c.screens))
		})
	}
}
