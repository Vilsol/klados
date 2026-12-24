package panelview

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

func TestPictureWidth(t *testing.T) {
	for _, c := range []struct {
		size                model.PictureSize
		width, height, room float64
		want                float64
	}{
		{"m", 300, 200, 1000, 300}, {"m", 300, 200, 250, 250}, {"m", 300, 200, 100, 200}, {"m", 300, 480, 1000, 150}, {"m", 300, 480, 100, 150},
		{"l", 300, 480, 1000, 300}, {"l", 900, 960, 1000, 450}, {"full", 100, 50, 1000, 1000}, {"full", 100, 400, 1000, 500}, {"full", 900, 50, 300, 600},
	} {
		testza.AssertEqual(t, c.want, PictureWidth(&model.Picture{Size: c.size, Width: c.width, Height: c.height}, c.room), c)
	}
}
