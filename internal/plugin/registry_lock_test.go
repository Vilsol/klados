package plugin

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
)

// The panel gate and the panel manager ask the registry for a plugin on the
// goroutine of a window, in process the UI goroutine. A plugin that is being
// registered, whose descriptors take seconds to parse, must not hold them up.
func TestRegisteringHoldsUpNoReader(t *testing.T) {
	d := &resource.Descriptor{}
	for i := range 40 { // 500 KiB; a descriptor file may have twice that
		d.Columns = append(d.Columns, resource.Column{Name: fmt.Sprint(i), Expr: "[" + strings.TrimSuffix(strings.Repeat("[1],", 3_300), ",") + "].size()"})
	}
	reg, descReg := NewRegistry(context.Background()), newDescReg(t)
	testza.AssertNoError(t, reg.Register(&LoadedPlugin{Manifest: &types.ManifestV1Json{Name: "good"}}, descReg))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = reg.Register(&LoadedPlugin{Manifest: &types.ManifestV1Json{Name: "hostile"}, Descriptors: []*resource.Descriptor{d}}, descReg)
	}()
	longest := time.Duration(0)
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(time.Millisecond):
		}
		start := time.Now()
		_, _, ok := reg.Active("good")
		longest = max(longest, time.Since(start))
		testza.AssertTrue(t, ok)
	}
	testza.AssertTrue(t, longest < 300*time.Millisecond, "a reader waited "+longest.String())
}
