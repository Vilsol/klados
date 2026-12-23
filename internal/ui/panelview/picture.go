package panelview

import (
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// highest is how high a picture is drawn at most
// (frontend/src/lib/plugins/ui/picture/picture.ts has the same).
var highest = map[model.PictureSize]float64{model.PictureSizeM: 240, model.PictureSizeL: 480, model.PictureSizeFull: 2000}

// PictureWidth is how wide a picture is drawn where there is so much room: in its
// own size, unless it fills the room. It is wider than the room only where it
// would be under two thirds of its size, where its words cannot be read: then it
// scrolls.
func PictureWidth(p *model.Picture, room float64) float64 {
	widest := highest[p.Size] / p.Height * p.Width
	if p.Size != model.PictureSizeFull {
		widest = min(widest, p.Width)
	}
	return max(min(room, widest), min(p.Width*2/3, widest))
}

// Stop is the part of several, like the nodes of a graph, that Tab goes to, by its
// name and its place among them.
type Stop struct {
	Name  string
	Index int
}

// At is the place of the stop among parts that may be others now.
func (s *Stop) At(names []string) int { return max(slices.Index(names, s.Name), 0) }
