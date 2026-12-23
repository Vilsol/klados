package enrichers

import (
	"k8s.io/apimachinery/pkg/api/resource"
)

// podResources is what the containers of a pod request or are limited to, as
// the scheduler counts it: cpu in cores, memory in bytes. Those that prepare the
// pod run one after another and before the others, except for the sidecars. Nil
// for a pod that has ended.
func podResources(pod map[string]any, field string) map[string]any {
	spec, _ := pod["spec"].(map[string]any)
	status, _ := pod["status"].(map[string]any)
	if phase := jsString(status["phase"], ""); phase == "Succeeded" || phase == "Failed" {
		return nil
	}
	var all, prepares [2]float64
	for _, c := range asArray(spec["initContainers"]) {
		m, _ := c.(map[string]any)
		own := containerResources(m, field)
		for i := range own {
			if m["restartPolicy"] == "Always" {
				all[i] += own[i]
				prepares[i] = max(prepares[i], all[i])
			} else {
				prepares[i] = max(prepares[i], all[i]+own[i])
			}
		}
	}
	for _, c := range asArray(spec["containers"]) {
		m, _ := c.(map[string]any)
		for i, v := range containerResources(m, field) {
			all[i] += v
		}
	}
	overhead, _ := spec["overhead"].(map[string]any)
	extra := quantities(overhead)
	return map[string]any{"cpu": max(all[0], prepares[0]) + extra[0], "memory": max(all[1], prepares[1]) + extra[1]}
}

func containerResources(c map[string]any, field string) [2]float64 {
	of, _ := c["resources"].(map[string]any)
	m, _ := of[field].(map[string]any)
	return quantities(m)
}

func quantities(m map[string]any) (out [2]float64) {
	for i, name := range []string{"cpu", "memory"} {
		if s := jsString(m[name], ""); s != "" {
			if q, err := resource.ParseQuantity(s); err == nil {
				out[i] = q.AsApproximateFloat64()
			}
		}
	}
	return out
}
