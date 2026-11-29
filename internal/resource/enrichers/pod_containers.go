package enrichers

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// EnrichProjection writes status.containerSquares, the renderer input of the
// pod Containers column, as pre-encoded JSON (json.RawMessage, which the
// projection turns into a JSON cell as it is). It is containerSquares() of
// frontend/src/lib/kubernetes/containers.ts, computed once per pod change on
// the server instead of per render in the webview.
func (e *PodEnricher) EnrichProjection(_ string, obj *unstructured.Unstructured) error {
	status, ok := obj.Object["status"].(map[string]any)
	if !ok {
		if obj.Object["status"] != nil {
			return nil
		}
		status = map[string]any{}
		obj.Object["status"] = status
	}
	raw, err := json.Marshal(ContainerSquares(obj.Object))
	if err != nil {
		return err
	}
	status["containerSquares"] = json.RawMessage(raw)
	return nil
}

// SquaresResult is the frontend's ContainerSquaresResult.
type SquaresResult struct {
	Squares     []Square `json:"squares"`
	Terminating bool     `json:"terminating"`
}

// Square is the frontend's ContainerSquare; Status keeps only what
// squareTooltip reads.
type Square struct {
	Name      string        `json:"name"`
	Group     string        `json:"group"`
	State     string        `json:"state"`
	Restarts  any           `json:"restarts"`
	Restarted bool          `json:"restarted"`
	NodeLost  bool          `json:"nodeLost"`
	Status    *SquareStatus `json:"status,omitempty"`
}

type SquareStatus struct {
	Ready        any            `json:"ready,omitempty"`
	Started      any            `json:"started,omitempty"`
	RestartCount any            `json:"restartCount,omitempty"`
	State        map[string]any `json:"state,omitempty"`
	LastState    map[string]any `json:"lastState,omitempty"`
}

var benignWaiting = map[string]bool{"ContainerCreating": true, "PodInitializing": true, "": true}

type squareCtx struct {
	restartPolicy   string
	terminal        bool
	shuttingDown    bool
	restartableInit bool
	runOnce         bool
}

// ContainerSquares is containerSquares() of the frontend for a pod object.
func ContainerSquares(pod map[string]any) SquaresResult {
	meta, _ := pod["metadata"].(map[string]any)
	spec, _ := pod["spec"].(map[string]any)
	status, _ := pod["status"].(map[string]any)
	phase := jsString(status["phase"], "")
	terminal := phase == "Succeeded" || phase == "Failed"
	deleting := truthy(meta["deletionTimestamp"])
	nodeLost := jsString(status["reason"], "") == "NodeLost"
	unscheduled := !truthy(spec["nodeName"]) || nodeLost
	base := squareCtx{
		restartPolicy: jsString(spec["restartPolicy"], "Always"),
		terminal:      terminal,
		shuttingDown:  terminal || deleting,
	}

	groups := []struct {
		group    string
		specs    []any
		statuses map[string]map[string]any
	}{
		{"init", asArray(spec["initContainers"]), statusesByName(status["initContainerStatuses"])},
		{"main", asArray(spec["containers"]), statusesByName(status["containerStatuses"])},
		{"ephemeral", asArray(spec["ephemeralContainers"]), statusesByName(status["ephemeralContainerStatuses"])},
	}
	squares := []Square{}
	for _, g := range groups {
		for _, raw := range g.specs {
			c, _ := raw.(map[string]any)
			name := jsString(c["name"], "")
			cs := g.statuses[name]
			restarts := jsNumber(cs["restartCount"])
			state := "unscheduled"
			if !unscheduled {
				ctx := base
				always := c["restartPolicy"] == "Always"
				ctx.restartableInit = g.group == "init" && always
				ctx.runOnce = g.group == "ephemeral" || (g.group == "init" && !always)
				state = squareState(cs, ctx)
			}
			sq := Square{Name: name, Group: g.group, State: state, Restarts: jsonNumber(restarts), Restarted: restarts > 0, NodeLost: nodeLost}
			if cs != nil {
				sq.Status = tooltipStatus(cs)
			}
			squares = append(squares, sq)
		}
	}
	return SquaresResult{Squares: squares, Terminating: deleting && !terminal}
}

func squareState(cs map[string]any, ctx squareCtx) string {
	if cs == nil {
		return "creating"
	}
	state, _ := cs["state"].(map[string]any)
	if term := state["terminated"]; truthy(term) {
		if ctx.restartableInit && ctx.shuttingDown {
			return "completed"
		}
		tm, _ := term.(map[string]any)
		exit := jsNumber(tm["exitCode"])
		settled := ctx.terminal || ctx.runOnce || ctx.restartPolicy == "Never" || (ctx.restartPolicy == "OnFailure" && exit == 0)
		if !settled {
			return "creating"
		}
		if exit == 0 {
			return "completed"
		}
		return "failed"
	}
	if truthy(state["running"]) {
		if cs["ready"] == true && cs["started"] != false {
			return "healthy"
		}
		return "starting"
	}
	if wait := state["waiting"]; truthy(wait) {
		wm, _ := wait.(map[string]any)
		reason := jsString(wm["reason"], "")
		if reason == "CrashLoopBackOff" {
			return "crashloop"
		}
		if benignWaiting[reason] {
			return "creating"
		}
		return "blocked"
	}
	return "unscheduled"
}

var tooltipStateFields = map[string][]string{
	"running":    {"startedAt"},
	"waiting":    {"reason"},
	"terminated": {"exitCode", "reason", "finishedAt"},
}

func tooltipStatus(cs map[string]any) *SquareStatus {
	return &SquareStatus{
		Ready:        cs["ready"],
		Started:      cs["started"],
		RestartCount: cs["restartCount"],
		State:        reducedState(cs["state"]),
		LastState:    reducedState(cs["lastState"]),
	}
}

func reducedState(v any) map[string]any {
	state, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	reduced := map[string]any{}
	for kind, fields := range tooltipStateFields {
		src, ok := state[kind].(map[string]any)
		if !ok {
			if v, present := state[kind]; present {
				reduced[kind] = v
			}
			continue
		}
		dst := map[string]any{}
		for _, f := range fields {
			if v, ok := src[f]; ok {
				dst[f] = v
			}
		}
		reduced[kind] = dst
	}
	return reduced
}

func asArray(v any) []any {
	a, _ := v.([]any)
	return a
}

func statusesByName(v any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, s := range asArray(v) {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		if name, ok := m["name"].(string); ok {
			out[name] = m
		}
	}
	return out
}

// truthy is JavaScript's Boolean(v) for JSON values.
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case int64:
		return v != 0
	case float64:
		return v != 0 && !math.IsNaN(v)
	default:
		return true
	}
}

// jsString is JavaScript's String(v ?? def) for JSON scalars.
func jsString(v any, def string) string {
	switch v := v.(type) {
	case nil:
		return def
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// jsNumber is JavaScript's Number(v ?? 0) for JSON values.
func jsNumber(v any) float64 {
	switch v := v.(type) {
	case nil:
		return 0
	case bool:
		if v {
			return 1
		}
		return 0
	case int64:
		return float64(v)
	case float64:
		return v
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	default:
		return math.NaN()
	}
}

// jsonNumber is f as JSON.stringify writes it: NaN and infinities as null.
func jsonNumber(f float64) any {
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0):
		return nil
	case f == math.Trunc(f) && math.Abs(f) < 1<<53:
		return int64(f)
	default:
		return f
	}
}
