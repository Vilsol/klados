package enrichers

import (
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// DrainStateProvider is a minimal interface so NodeEnricher doesn't import the services package.
type DrainStateProvider interface {
	IsActive(contextName, nodeName string) bool
}

type NodeEnricher struct {
	DrainService DrainStateProvider
}

func (e *NodeEnricher) Enrich(contextName string, obj *unstructured.Unstructured) error {
	conditions, _, _ := nestedSlice(obj.Object, "status", "conditions")

	readyStatus := "Unknown"
	good, total := 0, len(conditions)
	for _, c := range conditions {
		cMap, ok := c.(map[string]any)
		if !ok {
			continue
		}
		// Ready is the one condition of a node that is good when true.
		t, _ := cMap["type"].(string)
		if s, _ := cMap["status"].(string); s == "True" && t == "Ready" || s == "False" && t != "Ready" {
			good++
		}
		if t == "Ready" {
			if s, _ := cMap["status"].(string); s == "True" {
				readyStatus = "Ready"
			} else {
				readyStatus = "NotReady"
			}
		}
	}
	_ = unstructured.SetNestedField(obj.Object, readyStatus, "status", "readyStatus")
	_ = unstructured.SetNestedField(obj.Object, fmt.Sprintf("%d/%d", good, total), "status", "conditionsSummary")

	labels := obj.GetLabels()
	var roles []string
	for k := range labels {
		if strings.HasPrefix(k, "node-role.kubernetes.io/") {
			roles = append(roles, strings.TrimPrefix(k, "node-role.kubernetes.io/"))
		}
	}
	slices.Sort(roles)
	rolesStr := strings.Join(roles, ",")
	if rolesStr == "" {
		rolesStr = "<none>"
	}
	_ = unstructured.SetNestedField(obj.Object, rolesStr, "status", "roles")

	taints, _, _ := nestedSlice(obj.Object, "spec", "taints")
	taintSummary := "<none>"
	if len(taints) > 0 {
		var effects []string
		for _, t := range taints {
			if m, ok := t.(map[string]any); ok {
				if e, _ := m["effect"].(string); e != "" {
					effects = append(effects, e)
				}
			}
		}
		taintSummary = fmt.Sprintf("%d (%s)", len(taints), strings.Join(effects, ", "))
	}
	_ = unstructured.SetNestedField(obj.Object, taintSummary, "status", "taintsSummary")

	allocatable, _, _ := unstructured.NestedStringMap(obj.Object, "status", "allocatable")
	if es, ok := allocatable["ephemeral-storage"]; ok {
		_ = unstructured.SetNestedField(obj.Object, es, "status", "ephemeralStorage")
	}

	if e.DrainService != nil && e.DrainService.IsActive(contextName, obj.GetName()) {
		_ = unstructured.SetNestedField(obj.Object, "Draining", "status", "drainPhase")
	} else if off, _, _ := unstructured.NestedBool(obj.Object, "spec", "unschedulable"); off {
		// It stays so after a drain, and Status says Ready.
		_ = unstructured.SetNestedField(obj.Object, "Cordoned", "status", "drainPhase")
	}

	addresses, _, _ := nestedSlice(obj.Object, "status", "addresses")
	for _, a := range addresses {
		aMap, ok := a.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := aMap["type"].(string); t == "InternalIP" {
			if ip, _ := aMap["address"].(string); ip != "" {
				_ = unstructured.SetNestedField(obj.Object, ip, "status", "internalIPDisplay")
				break
			}
		}
	}

	os, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "operatingSystem")
	arch, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "architecture")
	if os != "" || arch != "" {
		_ = unstructured.SetNestedField(obj.Object, os+"/"+arch, "status", "osArchDisplay")
	}

	return nil
}
