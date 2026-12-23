//go:build wasip1

package main

import (
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"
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

// strs is a list of a template's arguments.
func strs(v any) (out []string) {
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

func init() {
	// work deletes the pods of args.pods, one with each step, and then says what
	// it knows. When it is cancelled it does args.undo.
	sdk.OnOperation("work", func(req sdk.ActionRequest) (sdk.StepFunc, error) {
		pods, all := strs(req.Args["pods"]), len(strs(req.Args["pods"]))
		if all == 0 {
			return nil, errors.New("there is nothing to do")
		}
		began := 0
		return func(s sdk.Step) (sdk.Outcome, error) {
			if s.Cancelled {
				for _, c := range hostCalls(req.Args["undo"]) {
					c.make()
				}
				return sdk.Done(sdk.ActionResult{Message: "stopped with " + strconv.Itoa(len(pods)) + " left"}), nil
			}
			if s.N != began {
				return sdk.Outcome{}, errors.New("step " + strconv.Itoa(s.N) + " came out of order")
			}
			began++
			pod := pods[0]
			pods = pods[1:]
			switch pod {
			case "-": // nothing
			case "trap":
				panic("guest trap")
			case "loop":
				for {
				}
			case "fail":
				return sdk.Outcome{}, errors.New("it does not work")
			default:
				_ = sdk.K8s.Delete("core.v1.pods", "default", pod)
			}
			if len(pods) > 0 {
				return sdk.GoOn(sdk.Progress{Message: "after " + pod, Done: all - len(pods), Total: all, Refresh: []string{"echo"}}), nil
			}
			return sdk.Done(sdk.ActionResult{Message: "all is done", Data: map[string]any{"pods": all}}), nil
		}, nil
	})
	// endless goes on for good, and says args.say or megabytes of it.
	sdk.OnOperation("endless", func(req sdk.ActionRequest) (sdk.StepFunc, error) {
		say, _ := req.Args["say"].(string)
		n, _ := req.Args["times"].(float64)
		return func(sdk.Step) (sdk.Outcome, error) {
			return sdk.GoOn(sdk.Progress{Message: strings.Repeat(say, int(n)), Next: -time.Hour}), nil
		}, nil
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
