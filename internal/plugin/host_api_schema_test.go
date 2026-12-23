package plugin_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

// TestHostAPISchema holds schemas/host_api.v1.json to what goes over the wire
// between the host and the Go SDK: every export's request and answer, and every
// host call with its answer.
func TestHostAPISchema(t *testing.T) {
	raw, err := os.ReadFile("../../schemas/host_api.v1.json")
	testza.AssertNoError(t, err)
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
	testza.AssertNoError(t, err)
	const url = "https://klados.dev/schemas/host_api.v1.json"
	c := jsonschema.NewCompiler()
	testza.AssertNoError(t, c.AddResource(url, doc))
	valid := func(def, what string, msg []byte) {
		t.Helper()
		s, err := c.Compile(url + "#/$defs/" + def)
		testza.AssertNoError(t, err)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(string(msg)))
		testza.AssertNoError(t, err, "%s %s", what, msg)
		testza.AssertNoError(t, s.Validate(v), "%s: %s", what, msg)
	}

	requests := map[string]string{
		"k8s.list": "K8sListRequest", "k8s.get": "K8sGetRequest", "k8s.create": "K8sCreateRequest", "k8s.update": "K8sUpdateRequest",
		"k8s.patch": "K8sPatchRequest", "k8s.delete": "K8sDeleteRequest", "ui.invalidate": "UiInvalidateRequest",
	}
	answers := map[string]string{"k8s.list": "K8sListResponse", "k8s.get": "K8sGetResponse", "k8s.create": "K8sMutateResponse", "k8s.update": "K8sMutateResponse", "k8s.patch": "K8sMutateResponse"}
	var called []string
	r := newActionRig(t, everyWrite, plugin.Limits{}, func(d *plugin.HostAPIDeps) {
		d.Invalidate = func(string, json.RawMessage) error { return nil }
	})
	plugin.OnWire(r.WasmRuntime, func(name string, in, out []byte) {
		switch {
		case name == "plugin_action":
			valid("ActionRequest", name, in)
			valid("ActionResponse", name, out)
		case name == "plugin_data":
			valid("DataRequest", name, in)
			valid("DataResponse", name, out)
		case requests[name] != "":
			called = append(called, name)
			valid(requests[name], name, in)
			if strings.HasPrefix(string(out), `{"error"`) {
				valid("ErrorResponse", name, out)
			} else if answers[name] != "" {
				valid(answers[name], name, out)
			}
		}
	})
	run := func(call plugin.ActionCall) {
		_, err := r.Action(t.Context(), call)
		testza.AssertNoError(t, err)
	}
	run(do(true, cm, map[string]any{"body": map[string]any{"data": map[string]any{"a": "b"}}}, "get", "create", "update", "delete", "patch", "note"))
	run(do(true, cm, nil, "fail"))
	run(do(true, nil, nil))
	run(plugin.ActionCall{ID: "act-flood", Context: kindA, Settings: `{"unit":"GiB"}`, Input: map[string]any{"who": "me"}})
	run(plugin.ActionCall{ID: "write", Context: kindA})
	work := plugin.ActionCall{ID: "work", Invocation: "invocation-number-1", Context: kindA, Args: map[string]any{"pods": []any{"-", "-", "-"}}}
	run(work)
	work.Operation = &plugin.OperationStep{ID: "x", Step: 1}
	run(work)
	work.Operation = &plugin.OperationStep{ID: "x", Step: 2, Cancel: true}
	run(work)
	for _, name := range []string{"echo", "pods", "nothing"} {
		_, _ = r.Data(t.Context(), plugin.DataCall{Context: kindA, Fn: types.DataFunction{Name: name}, Args: json.RawMessage(`{"a":1}`), Target: cm}, "{}")
	}

	for name := range requests {
		testza.AssertTrue(t, slices.Contains(called, name), "%s was not called", name)
	}
}
