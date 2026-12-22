//go:build wasip1

package main

import (
	"encoding/json"
	"runtime"
	"unsafe"

	sdk "github.com/Vilsol/klados-plugin-sdk"
)

// What a plugin can try that the SDK does not offer.

//go:wasmimport klados_host host_call
func rawCall(methodPtr, methodLen, reqPtr, reqLen uint32) uint32

//go:wasmimport klados_host host_read_response
func rawRead(ptr, length uint32)

type hostCall struct {
	Method string         `json:"method"`
	Req    map[string]any `json:"req"`
}

func (c hostCall) make() string {
	method := []byte(c.Method)
	req, _ := json.Marshal(c.Req)
	n := rawCall(uint32(uintptr(unsafe.Pointer(&method[0]))), uint32(len(method)), uint32(uintptr(unsafe.Pointer(&req[0]))), uint32(len(req)))
	if n == 0 {
		return ""
	}
	out := make([]byte, n)
	rawRead(uint32(uintptr(unsafe.Pointer(&out[0]))), n)
	return string(out)
}

func hostCalls(v any) (out []hostCall) {
	raw, _ := json.Marshal(v)
	_ = json.Unmarshal(raw, &out)
	return out
}

// left is what an action left for the next enrichment to do.
var left []hostCall

func doWhatIsLeft() {
	calls := left
	left = nil
	for _, c := range calls {
		c.make()
	}
}

func init() {
	// raw makes the host calls of args.calls as they are, and says args.say.
	sdk.OnAction("raw", func(req sdk.ActionRequest) (sdk.ActionResult, error) {
		answers := []any{}
		for _, c := range hostCalls(req.Args["calls"]) {
			answers = append(answers, c.make())
		}
		say, _ := req.Args["say"].(string)
		return sdk.ActionResult{Message: say, Data: map[string]any{"answers": answers}}, nil
	})
	// leave makes them in the next enrichment, or, with args.goroutine, in
	// whatever call comes next and lets it.
	sdk.OnAction("leave", func(req sdk.ActionRequest) (sdk.ActionResult, error) {
		calls := hostCalls(req.Args["calls"])
		if req.Args["goroutine"] == true {
			go func() {
				for _, c := range calls {
					for tries := 0; tries < 10000; tries++ {
						if answer := c.make(); len(answer) < 9 || answer[:9] != `{"error":` {
							break
						}
						runtime.Gosched()
					}
				}
			}()
			return sdk.ActionResult{}, nil
		}
		left = calls
		return sdk.ActionResult{}, nil
	})
	// quietly deletes a pod and has nothing to tell, as a command of the palette.
	sdk.OnCommand("quietly", func(sdk.CommandRequest) {
		_ = sdk.K8s.Delete("core.v1.pods", "default", "db")
	})
}

func init() {
	// restless changes the plugin's settings each time, on which its result depends.
	sdk.RegisterData("restless", func(sdk.DataRequest) (any, error) {
		calls++
		n, _ := json.Marshal(map[string]any{"n": calls})
		return []string{
			hostCall{"settings.set", map[string]any{"value": string(n)}}.make(),
			hostCall{"storage.set", map[string]any{"key": "settings", "value": string(n)}}.make(),
			hostCall{"storage.delete", map[string]any{"key": "settings"}}.make(),
		}, nil
	})
	sdk.RegisterData("get", func(sdk.DataRequest) (any, error) {
		return hostCall{"k8s.get", map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "cm"}}.make(), nil
	})
}
