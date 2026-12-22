//go:build wasip1 && tinygo

package sdk

import "github.com/Vilsol/klados-plugin-sdk/internal"

//export plugin_abi_version
func pluginABIVersion() int32 { return abiVersion }

//export plugin_init
func pluginInit() int32 { return dispatchInit() }

//export plugin_destroy
func pluginDestroy() {}

//export plugin_alloc
func pluginAlloc(size uint32) uint32 { return internal.Alloc(size) }

//export plugin_free
func pluginFree(ptr, size uint32) { internal.Free(ptr, size) }

//export plugin_enrich
func pluginEnrich(ptr, length uint32) uint64 { return dispatchEnrich(ptr, length) }

//export plugin_on_event
func pluginOnEvent(ptr, length uint32) { dispatchEvent(ptr, length) }

//export plugin_command
func pluginCommand(ptr, length uint32) { dispatchCommand(ptr, length) }

//export plugin_data
func pluginData(ptr, length uint32) uint64 { return dispatchData(ptr, length) }

//export plugin_action
func pluginAction(ptr, length uint32) uint64 { return dispatchAction(ptr, length) }
