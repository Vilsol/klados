package synthetic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// template is JSON text with {{field}} holes, filled by appending, so
// rendering an object costs a few microseconds and no reflection.
type template struct {
	parts  []string
	fields []string
}

func compile(text string) template {
	var t template
	for {
		i := strings.Index(text, "{{")
		if i < 0 {
			t.parts = append(t.parts, text)
			return t
		}
		j := strings.Index(text[i:], "}}")
		t.parts = append(t.parts, text[:i])
		t.fields = append(t.fields, text[i+2:i+j])
		text = text[i+j+2:]
	}
}

// render appends the template with vals, which follow the order of fields.
func (t template) render(b []byte, vals map[string]string) []byte {
	for i, p := range t.parts {
		b = append(b, p...)
		if i < len(t.fields) {
			v, ok := vals[t.fields[i]]
			if !ok {
				panic("synthetic: no value for " + t.fields[i])
			}
			b = append(b, v...)
		}
	}
	return b
}

// form is a kind's template as a full object and as the
// PartialObjectMetadata an API server sends for a metadata request: the
// object's whole metadata, managedFields included, and nothing else
// (docs/REALTIME_REDESIGN.md, section 22.2).
type form struct {
	full, meta template
}

func newForm(text string) form {
	return form{full: compile(text), meta: compile(`{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":` + metadataOf(text) + `}`)}
}

func (f form) render(b []byte, vals map[string]string, meta bool) []byte {
	if meta {
		return f.meta.render(b, vals)
	}
	return f.full.render(b, vals)
}

// metadataOf is the value of the first "metadata" key of a template's text:
// a balanced object, read past strings and {{holes}}.
func metadataOf(text string) string {
	start := strings.Index(text, `"metadata":{`)
	if start < 0 {
		panic("synthetic: template without metadata")
	}
	start += len(`"metadata":`)
	depth, inString := 0, false
	for i := start; i < len(text); i++ {
		if strings.HasPrefix(text[i:], "{{") {
			i += strings.Index(text[i:], "}}") + 1
			continue
		}
		switch ch := text[i]; {
		case inString && ch == '\\':
			i++
		case ch == '"':
			inString = !inString
		case inString:
		case ch == '{':
			depth++
		case ch == '}':
			depth--
			if depth == 0 {
				return text[start : i+1]
			}
		}
	}
	panic("synthetic: unbalanced metadata in template")
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func timestamp(seconds int) string {
	return epoch.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339)
}

// uid is stable for (kind, index, incarnation): a recreated object gets a new
// one under the same name.
func uid(kind, index, incarnation int) string {
	return fmt.Sprintf("5e7e0000-%04x-4%03x-8%03x-%012x", kind, incarnation&0xfff, (index>>48)&0xfff, index)
}

// object is what a renderer needs to know about one entry.
type object struct {
	kind, index int
	gen, inc    uint32
	rv          uint64
}

func (c *Cluster) values(o object) map[string]string {
	k := kinds[o.kind]
	v := map[string]string{
		"uid":     uid(o.kind, o.index, int(o.inc)),
		"name":    c.name(o.kind, o.index),
		"rv":      strconv.FormatUint(o.rv, 10),
		"created": timestamp(o.index%86400 + int(o.inc)*60),
		"gen":     strconv.FormatUint(uint64(o.gen), 10),
	}
	if k.namespaced {
		v["namespace"] = c.namespace(o.kind, o.index)
	}
	return v
}

// podTemplate is the appendix pod of docs/REALTIME_REDESIGN.md, section 20:
// two containers with env, probes and resources, a projected service-account
// volume, anti-affinity, tolerations, five conditions, two container
// statuses and three managedFields entries; about 7.9 KB.
var podTemplate = newForm(`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","generateName":"{{app}}-7d9c8b6f5-","labels":{"app":"{{app}}","pod-template-hash":"7d9c8b6f5","tier":"backend","team":"{{team}}"},"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-01-01T00:00:00Z","checksum/config":"9b2f6c1e0d8a7f4b3c5e6d7a8b9c0d1e2f3a4b5c6d7e8f90a1b2c3d4e5f60718","checksum/secret":"1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809","cluster-autoscaler.kubernetes.io/safe-to-evict":"true","prometheus.io/scrape":"true","prometheus.io/port":"9090"},"ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"{{app}}-7d9c8b6f5","uid":"{{owner}}","controller":true,"blockOwnerDeletion":true}],"managedFields":[{"manager":"kube-controller-manager","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:metadata":{"f:generateName":{},"f:labels":{".":{},"f:app":{},"f:pod-template-hash":{},"f:team":{},"f:tier":{}},"f:ownerReferences":{".":{},"k:{\"uid\":\"{{owner}}\"}":{}}},"f:spec":{"f:affinity":{".":{},"f:podAntiAffinity":{".":{},"f:preferredDuringSchedulingIgnoredDuringExecution":{}}},"f:containers":{"k:{\"name\":\"app\"}":{".":{},"f:env":{".":{},"k:{\"name\":\"LOG_LEVEL\"}":{".":{},"f:name":{},"f:value":{}},"k:{\"name\":\"POD_NAME\"}":{".":{},"f:name":{},"f:valueFrom":{".":{},"f:fieldRef":{}}}},"f:image":{},"f:imagePullPolicy":{},"f:livenessProbe":{".":{},"f:failureThreshold":{},"f:httpGet":{".":{},"f:path":{},"f:port":{},"f:scheme":{}}},"f:name":{},"f:ports":{".":{},"k:{\"containerPort\":8080,\"protocol\":\"TCP\"}":{".":{},"f:containerPort":{},"f:name":{},"f:protocol":{}}},"f:readinessProbe":{".":{},"f:httpGet":{".":{},"f:path":{},"f:port":{}}},"f:resources":{".":{},"f:limits":{".":{},"f:cpu":{},"f:memory":{}},"f:requests":{".":{},"f:cpu":{},"f:memory":{}}}},"k:{\"name\":\"sidecar\"}":{".":{},"f:image":{},"f:name":{},"f:resources":{".":{},"f:requests":{".":{},"f:cpu":{},"f:memory":{}}}}},"f:dnsPolicy":{},"f:enableServiceLinks":{},"f:restartPolicy":{},"f:schedulerName":{},"f:securityContext":{},"f:terminationGracePeriodSeconds":{},"f:tolerations":{}}}},{"manager":"kube-scheduler","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:status":{"f:conditions":{".":{},"k:{\"type\":\"PodScheduled\"}":{".":{},"f:lastProbeTime":{},"f:lastTransitionTime":{},"f:status":{},"f:type":{}}}}},"subresource":"status"},{"manager":"kubelet","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:status":{"f:conditions":{"k:{\"type\":\"ContainersReady\"}":{".":{},"f:lastProbeTime":{},"f:lastTransitionTime":{},"f:status":{},"f:type":{}},"k:{\"type\":\"Initialized\"}":{".":{},"f:lastProbeTime":{},"f:lastTransitionTime":{},"f:status":{},"f:type":{}},"k:{\"type\":\"Ready\"}":{".":{},"f:lastProbeTime":{},"f:lastTransitionTime":{},"f:status":{},"f:type":{}}},"f:containerStatuses":{},"f:hostIP":{},"f:phase":{},"f:podIP":{},"f:podIPs":{".":{},"k:{\"ip\":\"{{ip}}\"}":{".":{},"f:ip":{}}},"f:startTime":{}}},"subresource":"status"}]},"spec":{"volumes":[{"name":"kube-api-access","projected":{"sources":[{"serviceAccountToken":{"expirationSeconds":3607,"path":"token"}},{"configMap":{"name":"kube-root-ca.crt","items":[{"key":"ca.crt","path":"ca.crt"}]}},{"downwardAPI":{"items":[{"path":"namespace","fieldRef":{"apiVersion":"v1","fieldPath":"metadata.namespace"}}]}}],"defaultMode":420}}],"containers":[{"name":"app","image":"registry.example.com/{{app}}:1.{{gen}}.0","ports":[{"name":"http","containerPort":8080,"protocol":"TCP"}],"env":[{"name":"LOG_LEVEL","value":"info"},{"name":"DATABASE_HOST","value":"postgres.{{namespace}}.svc.cluster.local"},{"name":"DATABASE_PORT","value":"5432"},{"name":"CACHE_URL","value":"redis://redis.{{namespace}}.svc.cluster.local:6379/0"},{"name":"FEATURE_FLAGS","value":"checkout-v2,search-ranking,dark-mode"},{"name":"OTEL_EXPORTER_OTLP_ENDPOINT","value":"http://otel-collector.observability.svc:4317"},{"name":"OTEL_SERVICE_NAME","value":"{{app}}"},{"name":"GOMAXPROCS","value":"2"},{"name":"GOMEMLIMIT","value":"400MiB"},{"name":"HTTP_TIMEOUT","value":"30s"},{"name":"REGION","value":"eu-west-1"},{"name":"POD_NAME","valueFrom":{"fieldRef":{"apiVersion":"v1","fieldPath":"metadata.name"}}}],"resources":{"limits":{"cpu":"1","memory":"512Mi"},"requests":{"cpu":"100m","memory":"128Mi"}},"volumeMounts":[{"name":"kube-api-access","readOnly":true,"mountPath":"/var/run/secrets/kubernetes.io/serviceaccount"}],"livenessProbe":{"httpGet":{"path":"/healthz","port":8080,"scheme":"HTTP"},"timeoutSeconds":1,"periodSeconds":10,"successThreshold":1,"failureThreshold":3},"readinessProbe":{"httpGet":{"path":"/ready","port":8080,"scheme":"HTTP"},"timeoutSeconds":1,"periodSeconds":5,"successThreshold":1,"failureThreshold":3},"terminationMessagePath":"/dev/termination-log","terminationMessagePolicy":"File","imagePullPolicy":"IfNotPresent"},{"name":"sidecar","image":"registry.example.com/proxy:2.4.1","resources":{"requests":{"cpu":"10m","memory":"32Mi"}},"terminationMessagePath":"/dev/termination-log","terminationMessagePolicy":"File","imagePullPolicy":"IfNotPresent"}],"restartPolicy":"Always","terminationGracePeriodSeconds":30,"dnsPolicy":"ClusterFirst","serviceAccountName":"default","serviceAccount":"default","nodeName":"{{node}}","securityContext":{},"affinity":{"podAntiAffinity":{"preferredDuringSchedulingIgnoredDuringExecution":[{"weight":100,"podAffinityTerm":{"labelSelector":{"matchLabels":{"app":"{{app}}"}},"topologyKey":"kubernetes.io/hostname"}}]}},"schedulerName":"default-scheduler","tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}],"priority":0,"enableServiceLinks":true,"preemptionPolicy":"PreemptLowerPriority"},"status":{"phase":"{{phase}}","conditions":[{"type":"PodReadyToStartContainers","status":"True","lastProbeTime":null,"lastTransitionTime":"{{created}}"},{"type":"Initialized","status":"True","lastProbeTime":null,"lastTransitionTime":"{{created}}"},{"type":"Ready","status":"{{ready}}","lastProbeTime":null,"lastTransitionTime":"{{created}}"},{"type":"ContainersReady","status":"{{ready}}","lastProbeTime":null,"lastTransitionTime":"{{created}}"},{"type":"PodScheduled","status":"True","lastProbeTime":null,"lastTransitionTime":"{{created}}"}],"hostIP":"10.0.{{nodeN}}.1","hostIPs":[{"ip":"10.0.{{nodeN}}.1"}],"podIP":"{{ip}}","podIPs":[{"ip":"{{ip}}"}],"startTime":"{{created}}","containerStatuses":[{"name":"app","state":{"running":{"startedAt":"{{created}}"}},"lastState":{},"ready":{{readyBool}},"restartCount":{{gen}},"image":"registry.example.com/{{app}}:1.{{gen}}.0","imageID":"registry.example.com/{{app}}@sha256:4b7c2a1f0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b","containerID":"containerd://{{cid}}","started":true},{"name":"sidecar","state":{"running":{"startedAt":"{{created}}"}},"lastState":{},"ready":true,"restartCount":0,"image":"registry.example.com/proxy:2.4.1","imageID":"registry.example.com/proxy@sha256:0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9","containerID":"containerd://{{cid2}}","started":true}],"qosClass":"Burstable"}}`)

var deploymentTemplate = newForm(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","generation":{{gen1}},"creationTimestamp":"{{created}}","labels":{"app":"{{name}}","team":"{{team}}"},"annotations":{"deployment.kubernetes.io/revision":"{{gen1}}"}},"spec":{"replicas":{{replicas}},"selector":{"matchLabels":{"app":"{{name}}"}},"template":{"metadata":{"labels":{"app":"{{name}}"}},"spec":{"containers":[{"name":"app","image":"registry.example.com/{{name}}:1.{{gen}}.0","resources":{"requests":{"cpu":"100m","memory":"128Mi"}}}]}},"strategy":{"type":"RollingUpdate","rollingUpdate":{"maxUnavailable":"25%","maxSurge":"25%"}},"revisionHistoryLimit":10,"progressDeadlineSeconds":600},"status":{"observedGeneration":{{gen1}},"replicas":{{replicas}},"updatedReplicas":{{replicas}},"readyReplicas":{{ready}},"availableReplicas":{{ready}},"conditions":[{"type":"Available","status":"True","lastUpdateTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"MinimumReplicasAvailable","message":"Deployment has minimum availability."},{"type":"Progressing","status":"True","lastUpdateTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"NewReplicaSetAvailable","message":"ReplicaSet has successfully progressed."}]}}`)

var configMapTemplate = newForm(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"team":"{{team}}"}},"data":{"config.yaml":"replicas: {{gen}}\nlogLevel: info\nfeatures:\n  a: true\n  b: false\n","version":"{{gen}}"}}`)

var eventTemplate = newForm(`{"apiVersion":"v1","kind":"Event","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}"},"involvedObject":{"kind":"Pod","namespace":"{{namespace}}","name":"{{pod}}","uid":"{{podUID}}","apiVersion":"v1","fieldPath":"spec.containers{app}"},"reason":"{{reason}}","message":"{{reason}} container app in pod {{pod}} (attempt {{gen1}})","source":{"component":"kubelet","host":"{{node}}"},"firstTimestamp":"{{created}}","lastTimestamp":"{{created}}","count":{{gen1}},"type":"{{type}}","eventTime":null,"reportingComponent":"kubelet","reportingInstance":"{{node}}"}`)

var nodeTemplate = newForm(`{"apiVersion":"v1","kind":"Node","metadata":{"name":"{{name}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"kubernetes.io/hostname":"{{name}}","kubernetes.io/os":"linux","node-role.kubernetes.io/worker":"","topology.kubernetes.io/zone":"zone-{{zone}}"}},"spec":{"podCIDR":"10.{{index}}.0.0/24"},"status":{"capacity":{"cpu":"16","memory":"65842372Ki","pods":"110"},"allocatable":{"cpu":"15800m","memory":"64000000Ki","pods":"110"},"conditions":[{"type":"MemoryPressure","status":"False","lastHeartbeatTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"KubeletHasSufficientMemory"},{"type":"DiskPressure","status":"False","lastHeartbeatTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"KubeletHasNoDiskPressure"},{"type":"PIDPressure","status":"False","lastHeartbeatTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"KubeletHasSufficientPID"},{"type":"Ready","status":"True","lastHeartbeatTime":"{{created}}","lastTransitionTime":"{{created}}","reason":"KubeletReady","message":"kubelet is posting ready status"}],"addresses":[{"type":"InternalIP","address":"10.0.{{index}}.1"},{"type":"Hostname","address":"{{name}}"}],"nodeInfo":{"kubeletVersion":"v1.35.0","containerRuntimeVersion":"containerd://2.1.0","kernelVersion":"6.12.0","osImage":"Synthetic Linux","architecture":"amd64","operatingSystem":"linux"}}}`)

var namespaceTemplate = newForm(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"{{name}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"kubernetes.io/metadata.name":"{{name}}"}},"spec":{"finalizers":["kubernetes"]},"status":{"phase":"Active"}}`)

var teams = []string{"payments", "search", "platform", "data", "web", "mobile"}
var reasons = []string{"Pulled", "Created", "Started", "BackOff", "Unhealthy", "Killing"}

func (c *Cluster) renderPod(b []byte, o object, meta bool) []byte {
	v := c.values(o)
	deploy := o.index / max(1, c.podsPerApp)
	node := o.index % max(1, c.cfg.Count[GVRNodes])
	v["app"] = kinds[kindDeployments].name(deploy)
	v["team"] = teams[deploy%len(teams)]
	v["owner"] = uid(len(kinds), deploy, 0)
	v["node"] = kinds[kindNodes].name(node)
	v["nodeN"] = strconv.Itoa(node % 250)
	v["ip"] = fmt.Sprintf("10.%d.%d.%d", 1+(o.index>>16)&0xff, (o.index>>8)&0xff, o.index&0xff)
	id := sha256.Sum256([]byte(v["uid"]))
	id2 := sha256.Sum256(id[:])
	v["cid"], v["cid2"] = hex.EncodeToString(id[:]), hex.EncodeToString(id2[:])
	v["phase"], v["ready"], v["readyBool"] = "Running", "True", "true"
	if o.gen%11 == 5 {
		v["phase"], v["ready"], v["readyBool"] = "Pending", "False", "false"
	}
	return podTemplate.render(b, v, meta)
}

func (c *Cluster) renderDeployment(b []byte, o object, meta bool) []byte {
	v := c.values(o)
	v["team"] = teams[o.index%len(teams)]
	v["gen1"] = strconv.FormatUint(uint64(o.gen)+1, 10)
	replicas := c.podsPerApp
	v["replicas"] = strconv.Itoa(replicas)
	ready := replicas
	if o.gen%5 == 2 && ready > 0 {
		ready--
	}
	v["ready"] = strconv.Itoa(ready)
	return deploymentTemplate.render(b, v, meta)
}

func (c *Cluster) renderConfigMap(b []byte, o object, meta bool) []byte {
	v := c.values(o)
	v["team"] = teams[o.index%len(teams)]
	return configMapTemplate.render(b, v, meta)
}

func (c *Cluster) renderEvent(b []byte, o object, meta bool) []byte {
	v := c.values(o)
	pods := max(1, c.cfg.Count[GVRPods])
	pod := o.index % pods
	v["pod"] = kinds[kindPods].name(pod)
	v["podUID"] = uid(kindPods, pod, 0)
	v["node"] = kinds[kindNodes].name(pod % max(1, c.cfg.Count[GVRNodes]))
	v["reason"] = reasons[(o.index+int(o.gen))%len(reasons)]
	v["type"] = "Normal"
	if v["reason"] == "BackOff" || v["reason"] == "Unhealthy" {
		v["type"] = "Warning"
	}
	v["gen1"] = strconv.FormatUint(uint64(o.gen)+1, 10)
	return eventTemplate.render(b, v, meta)
}

func (c *Cluster) renderNode(b []byte, o object, meta bool) []byte {
	v := c.values(o)
	v["zone"] = strconv.Itoa(o.index % 3)
	v["index"] = strconv.Itoa(o.index % 250)
	return nodeTemplate.render(b, v, meta)
}

func (c *Cluster) renderNamespace(b []byte, o object, meta bool) []byte {
	return namespaceTemplate.render(b, c.values(o), meta)
}

var (
	bareTemplate  = newForm(`{"apiVersion":"{{apiVersion}}","kind":"{{kind}}","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}"}}`)
	claimTemplate = newForm(`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}"},` +
		`"spec":{"accessModes":["ReadWriteOnce"],"volumeName":"pv-{{name}}","resources":{"requests":{"storage":"1Gi"}}},"status":{"phase":"Bound","accessModes":["ReadWriteOnce"],"capacity":{"storage":"1Gi"}}}`)
	bareClusterTemplate = newForm(`{"apiVersion":"{{apiVersion}}","kind":"{{kind}}","metadata":{"name":"{{name}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}"}}`)
)

func (c *Cluster) renderBare(b []byte, o object, meta bool) []byte {
	k, v := kinds[o.kind], c.values(o)
	v["apiVersion"], v["kind"] = k.apiVersion(), k.kind
	if k.kind == "PersistentVolumeClaim" && !meta {
		return claimTemplate.render(b, v, meta)
	}
	if k.namespaced {
		return bareTemplate.render(b, v, meta)
	}
	return bareClusterTemplate.render(b, v, meta)
}
