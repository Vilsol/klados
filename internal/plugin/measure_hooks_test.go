package plugin_test

import (
	"fmt"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
)

func init() {
	measureObjects = func(e *plugin.Enrichment) func(realtime.Objects) realtime.Objects { return e.WrapObjects }
	measureRead = func(e *plugin.Enrichment, gvr, uid string) bool {
		o := e.Output(plugin.OutputRef{ObjectID: plugin.ObjectID{Context: measureCtx, GVR: gvr, UID: uid}, Plugin: plugin.PluginKey("node-annotator")})
		return o.Value != nil
	}
	measureStats = func(e *plugin.Enrichment) string {
		per, total, _ := plugin.CacheStats(e)
		return fmt.Sprintf("cache: %+v, total %+v", per, total)
	}
}

func setWrapObjects(cfg *engine.Config, wrap func(realtime.Objects) realtime.Objects) { cfg.WrapObjects = wrap }
