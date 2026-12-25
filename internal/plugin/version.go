package plugin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// HostVersion is what a manifest's minHostVersion asks for. 2.1.0 has data
// functions and actions (plugin_data, plugin_action, ui.invalidate, k8s.patch),
// 2.2.0 operations (the status running of plugin_action), 2.3.0 the permission
// backgroundWrites, 2.4.0 descriptors for several kinds.
const HostVersion = "2.4.0"

// descriptorKinds is the first host that knows kinds in a descriptor. An older one
// passes over what it does not know there, so the manifest has to ask for this one.
const descriptorKinds = "2.4.0"

// ABIVersion is the Wasm ABI this host speaks: the exports, their payloads
// and the klados_host imports (docs/PLUGIN_ARCHITECTURE.md, Calling
// Convention). A guest declares the version it was built for by exporting
// plugin_abi_version() -> i32; the SDK does. Bump it with every incompatible
// change, so plugins built for another ABI fail at load with ErrABI instead
// of trapping on their first call.
//
//   - 1: plugin_enrich(gvr_ptr, gvr_len, obj_ptr, obj_len) returning the
//     enriched object, a four-parameter plugin_on_event, host_alloc and
//     host_free imports. Never exported plugin_abi_version.
//   - 2: one JSON request per export, output stored as plugins.<key>. Since
//     host 2.1.0 also plugin_data and plugin_action, which a module may leave
//     out.
const ABIVersion = 2

const abiExport = "plugin_abi_version"

// ErrABI marks a plugin built for another Wasm ABI; it has to be rebuilt.
var ErrABI = errors.New("plugin ABI mismatch")

// checkABIExport rejects a module that predates ABI versioning before any of
// its code runs or its imports are resolved.
func checkABIExport(compiled wazero.CompiledModule) error {
	if _, ok := compiled.ExportedFunctions()[abiExport]; ok {
		return nil
	}
	return olderABI(1)
}

func olderABI(got int32) error {
	return fmt.Errorf("%w: built for an older plugin ABI (version %d), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI %d) and reinstall it, or install a release of it built for ABI %d; then reload it here", ErrABI, got, ABIVersion, ABIVersion)
}

// checkABIVersion asks an initialised module which ABI it was built for.
func checkABIVersion(ctx context.Context, mod api.Module, timeout time.Duration) error {
	res, err := mod.ExportedFunction(abiExport).Call(ctx)
	if err != nil || len(res) == 0 {
		return fmt.Errorf("%s: %w", abiExport, describe(ctx, err, timeout))
	}
	got := int32(res[0])
	switch {
	case got == ABIVersion:
		return nil
	case got < ABIVersion:
		return olderABI(got)
	default:
		return fmt.Errorf("%w: built for plugin ABI %d, newer than this klados supports (%d), so the plugin is switched off. Update klados, or install a release of the plugin built for ABI %d; then reload it here", ErrABI, got, ABIVersion, ABIVersion)
	}
}
