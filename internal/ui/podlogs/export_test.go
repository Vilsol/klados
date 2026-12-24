package podlogs

import (
	"fmt"

	"github.com/Vilsol/klados/internal/ui/pods"
)

const (
	Patience    = patience
	MostStreams = mostStreams
)

var Letters = letters

func (v *View) Pod() *pods.Pod { return &v.pods[0].pod }

func (v *View) State() (out []string) {
	for _, s := range v.sources {
		out = append(out, fmt.Sprintf("%+v", *s))
	}
	return out
}
