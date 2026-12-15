//go:build wasip1

package main

import (
	"encoding/json"
	"fmt"

	sdk "github.com/Vilsol/klados-plugin-sdk"
)

func init() {
	_ = sdk.Storage.Set("annotation-prefix", "klados.io")

	sdk.OnEvent("cluster:connected", func(payload []byte) {
		var ev sdk.ClusterEvent
		if err := json.Unmarshal(payload, &ev); err != nil {
			sdk.Log.Error("cluster connected: decoding: " + err.Error())
			return
		}
		prefix, _, _ := sdk.Storage.Get("annotation-prefix")
		sdk.Log.Info("cluster " + ev.ContextName + " (" + ev.Context + ") connected, using annotation prefix: " + prefix)
	})

	// Taint report: aggregate taint keys across all nodes of the cluster the
	// command was invoked in and save a summary to storage.
	sdk.OnCommand("node-annotator-taint-report", func(req sdk.CommandRequest) {
		nodes, err := sdk.K8s.ListIn(sdk.Ref{Context: req.Context}, "core.v1.nodes", "")
		if err != nil {
			sdk.Log.Error("taint report: " + err.Error())
			return
		}
		keyNodes := map[string][]string{}
		for _, node := range nodes {
			meta, _ := node["metadata"].(map[string]any)
			nodeName, _ := meta["name"].(string)
			spec, _ := node["spec"].(map[string]any)
			taints, _ := spec["taints"].([]any)
			for _, t := range taints {
				taint, ok := t.(map[string]any)
				if !ok {
					continue
				}
				key, _ := taint["key"].(string)
				keyNodes[key] = append(keyNodes[key], nodeName)
			}
		}
		sdk.Log.Info(fmt.Sprintf("taint report: %d node(s), %d unique taint key(s)", len(nodes), len(keyNodes)))
		for key, affected := range keyNodes {
			sdk.Log.Info(fmt.Sprintf("  %s → %d node(s): %v", key, len(affected), affected))
		}
		if err := sdk.Storage.Set("last-taint-report", fmt.Sprintf("nodes:%d taint-keys:%d", len(nodes), len(keyNodes))); err != nil {
			sdk.Log.Error("taint report: saving: " + err.Error())
		}
	})

	sdk.RegisterEnricher("core.v1.nodes", enrichNode)
}

// enrichNode's result is stored as plugins.nodeAnnotator; the descriptor and
// the list column read plugins.nodeAnnotator.taintCount and friends.
func enrichNode(req sdk.EnrichRequest) (any, error) {
	prefix, found, _ := sdk.Storage.Get("annotation-prefix")
	if !found || prefix == "" {
		prefix = "klados.io"
	}

	taintCount := 0
	if spec, _ := req.Object["spec"].(map[string]any); spec != nil {
		taints, _ := spec["taints"].([]any)
		taintCount = len(taints)
	}

	readiness := "Unknown"
	status, _ := req.Object["status"].(map[string]any)
	conditions, _ := status["conditions"].([]any)
	for _, c := range conditions {
		cond, ok := c.(map[string]any)
		if !ok || cond["type"] != "Ready" {
			continue
		}
		readiness = "NotReady"
		if cond["status"] == "True" {
			readiness = "Ready"
		} else if reason, ok := cond["reason"].(string); ok && reason != "" {
			readiness = "NotReady:" + reason
		}
		break
	}

	return map[string]any{
		"taintCount":       taintCount,
		"readinessSummary": readiness,
		"annotationPrefix": prefix,
	}, nil
}

func main() {}
