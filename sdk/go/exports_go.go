//go:build wasip1 && !tinygo

package sdk

import (
	"runtime"

	"github.com/Vilsol/klados-plugin-sdk/internal"
)

//go:wasmexport plugin_abi_version
func pluginABIVersion() int32 { return abiVersion }

//go:wasmexport plugin_init
func pluginInit() int32 { return dispatchInit() }

//go:wasmexport plugin_destroy
func pluginDestroy() {}

//go:wasmexport plugin_alloc
func pluginAlloc(size uint32) uint32 { return internal.Alloc(size) }

//go:wasmexport plugin_free
func pluginFree(ptr, size uint32) { internal.Free(ptr, size) }

//go:wasmexport plugin_enrich
func pluginEnrich(ptr, length uint32) uint64 {
	defer yield()
	return dispatchEnrich(ptr, length)
}

//go:wasmexport plugin_on_event
func pluginOnEvent(ptr, length uint32) {
	defer yield()
	dispatchEvent(ptr, length)
}

//go:wasmexport plugin_command
func pluginCommand(ptr, length uint32) {
	defer yield()
	dispatchCommand(ptr, length)
}

//go:wasmexport plugin_data
func pluginData(ptr, length uint32) uint64 {
	defer yield()
	return dispatchData(ptr, length)
}

//go:wasmexport plugin_action
func pluginAction(ptr, length uint32) uint64 {
	defer yield()
	return dispatchAction(ptr, length)
}

// yield lets the runtime's background goroutines, the garbage collector's
// mark workers among them, run before an export returns. A reactor's
// goroutines only run while an export executes, so without it a collection
// that has started may never finish and the heap grows to the memory limit.
func yield() { runtime.Gosched() }
