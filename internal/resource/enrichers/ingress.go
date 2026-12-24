package enrichers

import (
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type IngressEnricher struct{}

func (e *IngressEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
	var hosts []string
	for _, r := range rules {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if h, _ := rm["host"].(string); h != "" {
			hosts = append(hosts, h)
		}
	}
	_ = unstructured.SetNestedField(obj.Object, strings.Join(hosts, ", "), "status", "hostsDisplay")

	svcName, _, _ := unstructured.NestedString(obj.Object, "spec", "defaultBackend", "service", "name")
	defaultBackendDisplay := ""
	if svcName != "" {
		port, _, _ := unstructured.NestedString(obj.Object, "spec", "defaultBackend", "service", "port", "name")
		rawPort, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "spec", "defaultBackend", "service", "port", "number")
		switch v := rawPort.(type) {
		case int64:
			port = strconv.FormatInt(v, 10)
		case float64:
			port = strconv.FormatInt(int64(v), 10)
		}
		defaultBackendDisplay = svcName + ":" + port
	}
	_ = unstructured.SetNestedField(obj.Object, defaultBackendDisplay, "status", "defaultBackendDisplay")

	return nil
}
