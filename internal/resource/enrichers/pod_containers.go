package enrichers

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// EnrichProjection writes status.containerSquares, the cell of the pod
// Containers column: {terminating, containers: [{name, group, state,
// restarts, message}]}. message is the square's tooltip without its name line
// and restart suffix (the renderer adds both), computed once per pod change
// on the server instead of per render. status.requests and status.limits are what
// all containers have of cpu (cores) and memory (bytes).
func (e *PodEnricher) EnrichProjection(_ string, obj *unstructured.Unstructured) error {
	status, ok := obj.Object["status"].(map[string]any)
	if !ok {
		if obj.Object["status"] != nil {
			return nil
		}
		status = map[string]any{}
		obj.Object["status"] = status
	}
	status["containerSquares"] = ContainerSquares(obj.Object).Native()
	for _, field := range []string{"requests", "limits"} {
		if r := podResources(obj.Object, field); r != nil {
			status[field] = r
		}
	}
	return nil
}

// SquaresResult is the containers cell.
type SquaresResult struct {
	Terminating bool     `json:"terminating"`
	Containers  []Square `json:"containers"`
}

type Square struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	State string `json:"state"`
	// An int64, or nil when restartCount is not a number.
	Restarts any    `json:"restarts"`
	Message  string `json:"message"`
}

// Native is r as plain JSON values, so the object stays a valid
// unstructured value.
func (r SquaresResult) Native() map[string]any {
	containers := make([]any, len(r.Containers))
	for i, c := range r.Containers {
		containers[i] = map[string]any{"name": c.Name, "group": c.Group, "state": c.State, "restarts": c.Restarts, "message": c.Message}
	}
	return map[string]any{"terminating": r.Terminating, "containers": containers}
}

var benignWaiting = map[string]bool{"ContainerCreating": true, "PodInitializing": true, "": true}

type squareCtx struct {
	restartPolicy   string
	terminal        bool
	shuttingDown    bool
	restartableInit bool
	runOnce         bool
}

// ContainerSquares is the Containers cell of a pod object.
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
			state := "unscheduled"
			if !unscheduled {
				ctx := base
				always := c["restartPolicy"] == "Always"
				ctx.restartableInit = g.group == "init" && always
				ctx.runOnce = g.group == "ephemeral" || (g.group == "init" && !always)
				state = squareState(cs, ctx)
			}
			squares = append(squares, Square{
				Name: name, Group: g.group, State: state,
				Restarts: jsonNumber(jsNumber(cs["restartCount"])),
				Message:  squareMessage(cs, state, nodeLost),
			})
		}
	}
	return SquaresResult{Terminating: deleting && !terminal, Containers: squares}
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

// squareMessage is a square's tooltip from its second line on, without the
// " · restarted ×N" suffix.
func squareMessage(cs map[string]any, state string, nodeLost bool) string {
	if nodeLost {
		return "node unreachable"
	}
	if cs == nil {
		if state == "unscheduled" {
			return "no node assigned"
		}
		return "waiting · ContainerCreating"
	}
	st, _ := cs["state"].(map[string]any)
	var lines []string
	switch {
	case truthy(st["running"]):
		ready := "not ready"
		if cs["ready"] == true && cs["started"] != false {
			ready = "ready"
		}
		lines = append(lines, "running · "+ready)
		running, _ := st["running"].(map[string]any)
		if since := running["startedAt"]; truthy(since) {
			lines = append(lines, "Started at: "+jsString(since, ""))
		}
	case truthy(st["waiting"]):
		w, _ := st["waiting"].(map[string]any)
		lines = append(lines, "waiting · "+orDefault(w["reason"], "Waiting"))
	case truthy(st["terminated"]):
		term, _ := st["terminated"].(map[string]any)
		code := orZero(term["exitCode"])
		if state == "completed" && jsNumber(code) != 0 {
			lines = append(lines, "terminated · stopped with the pod ("+jsString(code, "")+")")
		} else {
			lines = append(lines, "terminated · "+exitSummary(code, orDefault(term["reason"], "Terminated")))
		}
		if at := term["finishedAt"]; truthy(at) {
			lines = append(lines, "Finished at: "+jsString(at, ""))
		}
	default:
		lines = append(lines, "unknown")
	}
	if state == "crashloop" {
		last, _ := cs["lastState"].(map[string]any)
		if t := last["terminated"]; truthy(t) {
			tm, _ := t.(map[string]any)
			lines = append(lines, "Last exit: "+exitSummary(orZero(tm["exitCode"]), orDefault(tm["reason"], "Terminated")))
		}
	}
	return strings.Join(lines, "\n")
}

// orDefault is JavaScript's String(v || def).
func orDefault(v any, def string) string {
	if !truthy(v) {
		return def
	}
	return jsString(v, def)
}

// orZero is JavaScript's v ?? 0.
func orZero(v any) any {
	if v == nil {
		return int64(0)
	}
	return v
}

func exitSummary(code any, reason string) string {
	c := jsString(code, "0")
	decoded := decodeExitCode(jsNumber(code), reason)
	head := "exit " + c
	if reason != "" {
		head = reason + " (" + c + ")"
	}
	if decoded == "exit "+c {
		return head
	}
	return head + " — " + decoded
}

func decodeExitCode(code float64, reason string) string {
	switch code {
	case 0:
		return "success"
	case 1:
		return "application error"
	case 126:
		return "command not executable"
	case 127:
		return "command not found"
	case 137:
		if reason == "OOMKilled" {
			return "SIGKILL (out of memory)"
		}
		return "SIGKILL — OOM or forced kill"
	case 139:
		return "SIGSEGV — segmentation fault"
	case 143:
		return "SIGTERM — graceful shutdown"
	}
	if code > 128 && code < 165 {
		return "signal " + strconv.FormatFloat(code-128, 'f', -1, 64)
	}
	return "exit " + strconv.FormatFloat(code, 'f', -1, 64)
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
