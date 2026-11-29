package store_test

import (
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The synthetic pod of the design's appendix (section 20): a Deployment pod
// with 2 containers (env, probes, resources), a projected service-account
// volume, anti-affinity, 2 tolerations, 5 conditions, 2 container statuses
// and 3 managedFields entries; about 7.9 KB of JSON.
const podTemplate = `{
 "apiVersion": "v1", "kind": "Pod",
 "metadata": {
  "name": "@NAME@", "namespace": "@NS@", "uid": "@UID@", "resourceVersion": "@RV@",
  "generateName": "web-6d4cf56db6-", "creationTimestamp": "2026-11-20T10:00:00Z",
  "labels": {"app": "@APP@", "pod-template-hash": "@HASH@", "tier": "frontend", "version": "v3"},
  "annotations": {"kubectl.kubernetes.io/restartedAt": "2026-11-20T09:59:00Z", "prometheus.io/scrape": "true", "prometheus.io/port": "9090"},
  "ownerReferences": [{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "@APP@-@HASH@", "uid": "@OWNER@", "controller": true, "blockOwnerDeletion": true}],
  "managedFields": [
   {"manager": "kube-controller-manager", "operation": "Update", "apiVersion": "v1", "time": "2026-11-20T10:00:00Z", "fieldsType": "FieldsV1",
    "fieldsV1": {"f:metadata": {"f:generateName": {}, "f:labels": {".": {}, "f:app": {}, "f:pod-template-hash": {}, "f:tier": {}, "f:version": {}}, "f:ownerReferences": {".": {}, "k:{\"uid\":\"@OWNER@\"}": {}}},
     "f:spec": {"f:affinity": {".": {}, "f:podAntiAffinity": {".": {}, "f:preferredDuringSchedulingIgnoredDuringExecution": {}}}, "f:containers": {"k:{\"name\":\"app\"}": {".": {}, "f:env": {".": {}, "k:{\"name\":\"LOG_LEVEL\"}": {".": {}, "f:name": {}, "f:value": {}}, "k:{\"name\":\"PORT\"}": {".": {}, "f:name": {}, "f:value": {}}}, "f:image": {}, "f:imagePullPolicy": {}, "f:livenessProbe": {".": {}, "f:failureThreshold": {}, "f:httpGet": {".": {}, "f:path": {}, "f:port": {}, "f:scheme": {}}}, "f:name": {}, "f:ports": {".": {}, "k:{\"containerPort\":8080,\"protocol\":\"TCP\"}": {".": {}, "f:containerPort": {}, "f:name": {}, "f:protocol": {}}}, "f:readinessProbe": {".": {}, "f:httpGet": {".": {}, "f:path": {}, "f:port": {}}}, "f:resources": {".": {}, "f:limits": {".": {}, "f:cpu": {}, "f:memory": {}}, "f:requests": {".": {}, "f:cpu": {}, "f:memory": {}}}}, "k:{\"name\":\"sidecar\"}": {".": {}, "f:image": {}, "f:name": {}, "f:resources": {}}}, "f:dnsPolicy": {}, "f:enableServiceLinks": {}, "f:restartPolicy": {}, "f:schedulerName": {}, "f:securityContext": {}, "f:terminationGracePeriodSeconds": {}, "f:tolerations": {}}}},
   {"manager": "kube-scheduler", "operation": "Update", "apiVersion": "v1", "time": "2026-11-20T10:00:01Z", "fieldsType": "FieldsV1", "subresource": "status",
    "fieldsV1": {"f:status": {"f:conditions": {".": {}, "k:{\"type\":\"PodScheduled\"}": {".": {}, "f:lastProbeTime": {}, "f:lastTransitionTime": {}, "f:status": {}, "f:type": {}}}}}},
   {"manager": "kubelet", "operation": "Update", "apiVersion": "v1", "time": "2026-11-20T10:00:09Z", "fieldsType": "FieldsV1", "subresource": "status",
    "fieldsV1": {"f:status": {"f:conditions": {"k:{\"type\":\"ContainersReady\"}": {".": {}, "f:lastProbeTime": {}, "f:lastTransitionTime": {}, "f:status": {}, "f:type": {}}, "k:{\"type\":\"Initialized\"}": {".": {}, "f:lastProbeTime": {}, "f:lastTransitionTime": {}, "f:status": {}, "f:type": {}}, "k:{\"type\":\"PodReadyToStartContainers\"}": {".": {}, "f:lastProbeTime": {}, "f:lastTransitionTime": {}, "f:status": {}, "f:type": {}}, "k:{\"type\":\"Ready\"}": {".": {}, "f:lastProbeTime": {}, "f:lastTransitionTime": {}, "f:status": {}, "f:type": {}}}, "f:containerStatuses": {}, "f:hostIP": {}, "f:hostIPs": {}, "f:phase": {}, "f:podIP": {}, "f:podIPs": {".": {}, "k:{\"ip\":\"@IP@\"}": {".": {}, "f:ip": {}}}, "f:startTime": {}}}}
  ]
 },
 "spec": {
  "volumes": [{"name": "kube-api-access-x7k2p", "projected": {"sources": [{"serviceAccountToken": {"expirationSeconds": 3607, "path": "token"}}, {"configMap": {"name": "kube-root-ca.crt", "items": [{"key": "ca.crt", "path": "ca.crt"}]}}, {"downwardAPI": {"items": [{"path": "namespace", "fieldRef": {"apiVersion": "v1", "fieldPath": "metadata.namespace"}}]}}], "defaultMode": 420}}],
  "containers": [
   {"name": "app", "image": "registry.example.com/team/web:3.14.2", "ports": [{"name": "http", "containerPort": 8080, "protocol": "TCP"}],
    "env": [{"name": "LOG_LEVEL", "value": "info"}, {"name": "PORT", "value": "8080"}, {"name": "POD_@NAME@", "valueFrom": {"fieldRef": {"apiVersion": "v1", "fieldPath": "metadata.name"}}}, {"name": "DATABASE_URL", "valueFrom": {"secretKeyRef": {"name": "web-db", "key": "url"}}}],
    "resources": {"limits": {"cpu": "1", "memory": "512Mi"}, "requests": {"cpu": "250m", "memory": "256Mi"}},
    "volumeMounts": [{"name": "kube-api-access-x7k2p", "readOnly": true, "mountPath": "/var/run/secrets/kubernetes.io/serviceaccount"}],
    "livenessProbe": {"httpGet": {"path": "/healthz", "port": 8080, "scheme": "HTTP"}, "timeoutSeconds": 1, "periodSeconds": 10, "successThreshold": 1, "failureThreshold": 3},
    "readinessProbe": {"httpGet": {"path": "/ready", "port": 8080, "scheme": "HTTP"}, "timeoutSeconds": 1, "periodSeconds": 5, "successThreshold": 1, "failureThreshold": 3},
    "terminationMessagePath": "/dev/termination-log", "terminationMessagePolicy": "File", "imagePullPolicy": "IfNotPresent"},
   {"name": "sidecar", "image": "registry.example.com/infra/envoy:1.31.0", "resources": {"limits": {"cpu": "200m", "memory": "128Mi"}, "requests": {"cpu": "50m", "memory": "64Mi"}},
    "volumeMounts": [{"name": "kube-api-access-x7k2p", "readOnly": true, "mountPath": "/var/run/secrets/kubernetes.io/serviceaccount"}],
    "terminationMessagePath": "/dev/termination-log", "terminationMessagePolicy": "File", "imagePullPolicy": "IfNotPresent"}
  ],
  "restartPolicy": "Always", "terminationGracePeriodSeconds": 30, "dnsPolicy": "ClusterFirst",
  "serviceAccountName": "web", "serviceAccount": "web", "nodeName": "@NODE@", "securityContext": {}, "schedulerName": "default-scheduler",
  "affinity": {"podAntiAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": [{"weight": 100, "podAffinityTerm": {"labelSelector": {"matchLabels": {"app": "@APP@"}}, "topologyKey": "kubernetes.io/hostname"}}]}},
  "tolerations": [{"key": "node.kubernetes.io/not-ready", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": 300}, {"key": "node.kubernetes.io/unreachable", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": 300}],
  "priority": 0, "enableServiceLinks": true, "preemptionPolicy": "PreemptLowerPriority"
 },
 "status": {
  "phase": "Running",
  "conditions": [
   {"type": "PodReadyToStartContainers", "status": "True", "lastProbeTime": null, "lastTransitionTime": "2026-11-20T10:00:05Z"},
   {"type": "Initialized", "status": "True", "lastProbeTime": null, "lastTransitionTime": "2026-11-20T10:00:01Z"},
   {"type": "Ready", "status": "True", "lastProbeTime": null, "lastTransitionTime": "2026-11-20T10:00:09Z"},
   {"type": "ContainersReady", "status": "True", "lastProbeTime": null, "lastTransitionTime": "2026-11-20T10:00:09Z"},
   {"type": "PodScheduled", "status": "True", "lastProbeTime": null, "lastTransitionTime": "2026-11-20T10:00:00Z"}
  ],
  "hostIP": "10.0.1.17", "hostIPs": [{"ip": "10.0.1.17"}], "podIP": "@IP@", "podIPs": [{"ip": "@IP@"}], "startTime": "2026-11-20T10:00:01Z",
  "containerStatuses": [
   {"name": "app", "state": {"running": {"startedAt": "2026-11-20T10:00:04Z"}}, "lastState": {}, "ready": true, "restartCount": 0, "image": "registry.example.com/team/web:3.14.2", "imageID": "registry.example.com/team/web@sha256:4b8a1f0c9d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a", "containerID": "containerd://8f7e6d5c4b3a29180f1e2d3c4b5a69788f7e6d5c4b3a29180f1e2d3c4b5a6978", "started": true},
   {"name": "sidecar", "state": {"running": {"startedAt": "2026-11-20T10:00:05Z"}}, "lastState": {}, "ready": true, "restartCount": 0, "image": "registry.example.com/infra/envoy:1.31.0", "imageID": "registry.example.com/infra/envoy@sha256:1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b", "containerID": "containerd://1f2e3d4c5b6a79880f1e2d3c4b5a69788f7e6d5c4b3a29180f1e2d3c4b5a6978", "started": true}
  ],
  "qosClass": "Burstable"
 }
}`

var podColumns = []string{"metadata.name", "metadata.namespace", "status.phase", "spec.nodeName", "status.podIP",
	"metadata.creationTimestamp", "spec.serviceAccountName", "status.qosClass", "spec.priority", "spec.schedulerName"}

// nodeTemplate stands for kinds with a large status: a node reporting 60
// cached images, its conditions, addresses, capacity and system info.
func nodeTemplate() string {
	var images []string
	for i := range 60 {
		images = append(images, fmt.Sprintf(`{"names": ["registry.example.com/team/service-%02d@sha256:%064x", "registry.example.com/team/service-%02d:1.%d.0"], "sizeBytes": %d}`, i, i*7919, i, i, 50000000+i*1000))
	}
	return `{
 "apiVersion": "v1", "kind": "Node",
 "metadata": {"name": "@NAME@", "uid": "@UID@", "resourceVersion": "@RV@", "creationTimestamp": "2026-11-01T00:00:00Z",
  "labels": {"kubernetes.io/arch": "amd64", "kubernetes.io/os": "linux", "kubernetes.io/hostname": "@NAME@", "node.kubernetes.io/instance-type": "m6i.2xlarge", "topology.kubernetes.io/zone": "eu-west-1a", "topology.kubernetes.io/region": "eu-west-1"},
  "annotations": {"node.alpha.kubernetes.io/ttl": "0", "volumes.kubernetes.io/controller-managed-attach-detach": "true"}},
 "spec": {"podCIDR": "10.244.1.0/24", "podCIDRs": ["10.244.1.0/24"], "providerID": "aws:///eu-west-1a/i-0123456789abcdef0"},
 "status": {
  "capacity": {"cpu": "8", "ephemeral-storage": "104845292Ki", "hugepages-1Gi": "0", "hugepages-2Mi": "0", "memory": "32386044Ki", "pods": "110"},
  "allocatable": {"cpu": "7910m", "ephemeral-storage": "95551679124", "hugepages-1Gi": "0", "hugepages-2Mi": "0", "memory": "31371260Ki", "pods": "110"},
  "conditions": [
   {"type": "MemoryPressure", "status": "False", "lastHeartbeatTime": "2026-11-29T05:00:00Z", "lastTransitionTime": "2026-11-01T00:00:10Z", "reason": "KubeletHasSufficientMemory", "message": "kubelet has sufficient memory available"},
   {"type": "DiskPressure", "status": "False", "lastHeartbeatTime": "2026-11-29T05:00:00Z", "lastTransitionTime": "2026-11-01T00:00:10Z", "reason": "KubeletHasNoDiskPressure", "message": "kubelet has no disk pressure"},
   {"type": "PIDPressure", "status": "False", "lastHeartbeatTime": "2026-11-29T05:00:00Z", "lastTransitionTime": "2026-11-01T00:00:10Z", "reason": "KubeletHasSufficientPID", "message": "kubelet has sufficient PID available"},
   {"type": "Ready", "status": "True", "lastHeartbeatTime": "2026-11-29T05:00:00Z", "lastTransitionTime": "2026-11-01T00:00:20Z", "reason": "KubeletReady", "message": "kubelet is posting ready status"}
  ],
  "addresses": [{"type": "InternalIP", "address": "@IP@"}, {"type": "Hostname", "address": "@NAME@"}, {"type": "InternalDNS", "address": "@NAME@.eu-west-1.compute.internal"}],
  "daemonEndpoints": {"kubeletEndpoint": {"Port": 10250}},
  "nodeInfo": {"machineID": "ec2a1b2c3d4e5f60718293a4b5c6d7e8", "systemUUID": "ec2a1b2c-3d4e-5f60-7182-93a4b5c6d7e8", "bootID": "0f1e2d3c-4b5a-6978-8f7e-6d5c4b3a2918", "kernelVersion": "6.1.112-122.189.amzn2023.x86_64", "osImage": "Amazon Linux 2023", "containerRuntimeVersion": "containerd://1.7.22", "kubeletVersion": "v1.34.2", "kubeProxyVersion": "v1.34.2", "operatingSystem": "linux", "architecture": "amd64"},
  "images": [` + strings.Join(images, ",") + `]
 }
}`
}

var nodeColumns = []string{"metadata.name", "status.nodeInfo.kubeletVersion", "status.nodeInfo.osImage", "status.nodeInfo.kernelVersion",
	"status.nodeInfo.containerRuntimeVersion", "metadata.creationTimestamp", "status.capacity.cpu", "status.capacity.memory",
	"status.allocatable.pods", "spec.podCIDR"}

// generator makes distinct copies of a template: unique name, UID, IP and
// resourceVersion, with namespaces, nodes and owners repeating the way a
// real cluster's do (40 namespaces, 500 nodes, 50 pods per ReplicaSet).
type generator struct {
	template map[string]any
	size     int
}

func newGenerator(tmpl string) *generator {
	var m map[string]any
	if err := json.Unmarshal([]byte(tmpl), &m); err != nil {
		panic(err)
	}
	u := &unstructured.Unstructured{Object: m}
	if err := u.UnmarshalJSON([]byte(tmpl)); err != nil {
		panic(err)
	}
	return &generator{template: u.Object, size: len(compact(tmpl))}
}

func compact(s string) []byte {
	var v any
	_ = json.Unmarshal([]byte(s), &v)
	b, _ := json.Marshal(v)
	return b
}

func (g *generator) make(i int) *unstructured.Unstructured {
	obj := (&unstructured.Unstructured{Object: g.template}).DeepCopy()
	rs := i / 50
	app := fmt.Sprintf("svc-%d", rs/4)
	hash := fmt.Sprintf("%08x", rs*2654435761)
	ip := fmt.Sprintf("10.%d.%d.%d", (i>>16)&255, (i>>8)&255, i&255)
	replace(obj.Object, map[string]string{
		"@NAME@":  fmt.Sprintf("%s-%s-%05d", app, hash[:5], i),
		"@NS@":    fmt.Sprintf("team-%02d", rs%40),
		"@UID@":   fmt.Sprintf("%08x-0000-4000-8000-%012x", i, i),
		"@RV@":    fmt.Sprint(1000000 + i),
		"@APP@":   app,
		"@HASH@":  hash,
		"@OWNER@": fmt.Sprintf("%08x-1111-4000-8000-%012x", rs, rs),
		"@NODE@":  fmt.Sprintf("ip-10-0-%d-%d.eu-west-1.compute.internal", (i%500)/250, i%500),
		"@IP@":    ip,
	})
	return obj
}

// replace substitutes placeholder strings throughout v, including map keys.
func replace(v any, with map[string]string) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			nk := sub(k, with)
			nv := replace(val, with)
			if nk != k {
				delete(t, k)
			}
			t[nk] = nv
		}
		return t
	case []any:
		for i := range t {
			t[i] = replace(t[i], with)
		}
		return t
	case string:
		return sub(t, with)
	}
	return v
}

func sub(s string, with map[string]string) string {
	if r, ok := with[s]; ok {
		return r
	}
	if !strings.Contains(s, "@") {
		return s
	}
	for k, r := range with {
		s = strings.ReplaceAll(s, k, r)
	}
	return s
}
