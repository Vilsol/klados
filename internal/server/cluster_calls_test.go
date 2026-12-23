package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	release "helm.sh/helm/v4/pkg/release/common"
	releasev1 "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
)

// agreeableAPI has every object it is asked for, one of each kind, and
// accepts every change.
type agreeableAPI struct {
	secrets []any
	// cordoned: its nodes are, after the first change to one.
	cordoned atomic.Bool
	// onWrite, when set, sees each write as it arrives.
	onWrite func(*http.Request)

	mu    sync.Mutex
	wrote []string
}

// writes are the writes that arrived, access reviews and dry runs aside; forget starts anew.
func (a *agreeableAPI) writes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.wrote)
}

func (a *agreeableAPI) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.wrote = nil
}

var agreeableKinds = map[string]string{
	"configmaps": "ConfigMap", "cronjobs": "CronJob", "deployments": "Deployment", "jobs": "Job", "namespaces": "Namespace",
	"nodes": "Node", "persistentvolumeclaims": "PersistentVolumeClaim", "pods": "Pod", "replicasets": "ReplicaSet", "secrets": "Secret",
}

func (a *agreeableAPI) object(apiVersion, resource, namespace, name string) map[string]any {
	template := map[string]any{
		"metadata": map[string]any{"labels": map[string]any{"app": "x"}},
		"spec":     map[string]any{"containers": []any{map[string]any{"name": "c", "image": "i"}}},
	}
	obj := map[string]any{
		"apiVersion": apiVersion, "kind": agreeableKinds[resource],
		"metadata": map[string]any{"name": name, "uid": resource + "-uid", "resourceVersion": "1", "labels": map[string]any{"app": "x"}},
	}
	if resource != "nodes" && resource != "namespaces" {
		obj["metadata"].(map[string]any)["namespace"] = namespace
	}
	owned := []any{map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "x", "uid": "deployments-uid", "controller": true}}
	switch resource {
	case "nodes":
		obj["spec"] = map[string]any{"unschedulable": a.cordoned.Load()}
	case "deployments":
		obj["spec"] = map[string]any{"replicas": 1, "selector": map[string]any{"matchLabels": map[string]any{"app": "x"}}, "template": template}
	case "replicasets":
		m := obj["metadata"].(map[string]any)
		m["annotations"], m["ownerReferences"] = map[string]any{"deployment.kubernetes.io/revision": "1"}, owned
		obj["spec"] = map[string]any{"replicas": 1, "selector": map[string]any{"matchLabels": map[string]any{"app": "x"}}, "template": template}
	case "cronjobs":
		obj["spec"] = map[string]any{"schedule": "* * * * *", "jobTemplate": map[string]any{"spec": map[string]any{"template": template}}}
	case "jobs":
		obj["spec"] = map[string]any{"template": template}
	case "persistentvolumeclaims":
		obj["spec"] = map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}
		obj["status"] = map[string]any{"phase": "Bound"}
	case "pods":
		obj["metadata"].(map[string]any)["annotations"] = map[string]any{"helm.sh/hook": "test"}
		obj["spec"] = template["spec"]
		obj["status"] = map[string]any{"phase": "Running", "conditions": []any{map[string]any{"type": "Ready", "status": "True"}},
			"containerStatuses": []any{map[string]any{"name": "c", "ready": true, "state": map[string]any{"running": map[string]any{}}}}}
	}
	return obj
}

func (a *agreeableAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	groupVersion := func() (gv string, rest []string) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if parts[0] == "api" && len(parts) >= 2 {
			return parts[1], parts[2:]
		}
		if parts[0] == "apis" && len(parts) >= 3 {
			return parts[1] + "/" + parts[2], parts[3:]
		}
		return "", nil
	}
	gv, rest := groupVersion()
	if r.Method != http.MethodGet && r.URL.Query().Get("dryRun") != "All" && !strings.HasPrefix(gv, "authorization.k8s.io/") {
		a.mu.Lock()
		a.wrote = append(a.wrote, r.Method+" "+r.URL.Path)
		a.mu.Unlock()
		if a.onWrite != nil {
			a.onWrite(r)
		}
	}
	switch {
	case r.URL.Path == "/version":
		reply(map[string]any{"gitVersion": "v1.35.0", "major": "1", "minor": "35"})
		return
	case r.URL.Path == "/api":
		reply(map[string]any{"kind": "APIVersions", "versions": []any{"v1"}})
		return
	case r.URL.Path == "/apis":
		var groups []any
		for _, g := range []string{"apps", "batch"} {
			v := map[string]any{"groupVersion": g + "/v1", "version": "v1"}
			groups = append(groups, map[string]any{"name": g, "versions": []any{v}, "preferredVersion": v})
		}
		reply(map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": groups})
		return
	case gv != "" && len(rest) == 0:
		var resources []any
		for plural, kind := range agreeableKinds {
			resources = append(resources, map[string]any{"name": plural, "kind": kind, "namespaced": plural != "nodes" && plural != "namespaces",
				"verbs": []any{"get", "list", "create", "update", "patch", "delete"}})
		}
		reply(map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": gv, "resources": resources})
		return
	case strings.HasPrefix(gv, "authorization.k8s.io/"):
		reply(map[string]any{"apiVersion": gv, "kind": "SelfSubjectAccessReview", "status": map[string]any{"allowed": true}})
		return
	}
	namespace := ""
	if rest[0] == "namespaces" && len(rest) > 2 {
		namespace, rest = rest[1], rest[2:]
	}
	if r.Method == http.MethodPost && len(rest) == 1 || r.Method == http.MethodPut {
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["kind"] == nil {
			body["apiVersion"], body["kind"] = gv, agreeableKinds[rest[0]]
		}
		if rest[0] == "pods" {
			body["status"] = a.object(gv, "pods", namespace, "")["status"]
		}
		reply(body)
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	if r.Method == http.MethodPatch && rest[0] == "nodes" {
		a.cordoned.Store(true)
	}
	if len(rest) > 1 {
		for _, s := range a.secrets {
			if s.(metav1.Object).GetName() == rest[1] {
				reply(s)
				return
			}
		}
		if len(rest) == 3 && rest[2] == "scale" {
			reply(map[string]any{"apiVersion": "autoscaling/v1", "kind": "Scale", "metadata": map[string]any{"name": rest[1], "namespace": namespace}, "spec": map[string]any{"replicas": 1}})
			return
		}
		reply(a.object(gv, rest[0], namespace, rest[1]))
		return
	}
	items := []any{a.object(gv, rest[0], namespace, "x")}
	switch {
	case rest[0] == "secrets":
		items = a.secrets
	case rest[0] == "pods" && r.URL.Query().Has("labelSelector"):
		items = append(items, a.object(gv, rest[0], namespace, "y"))
	}
	reply(map[string]any{"apiVersion": gv, "kind": agreeableKinds[rest[0]] + "List", "metadata": map[string]any{}, "items": items})
}

// releaseSecrets are two revisions of a Helm release called x, with a test
// pod.
func releaseSecrets(t *testing.T) []any {
	t.Helper()
	client := fake.NewClientset().CoreV1().Secrets("default")
	store := driver.NewSecrets(client)
	for rev, status := range map[int]release.Status{1: release.StatusSuperseded, 2: release.StatusDeployed} {
		rel := &releasev1.Release{Name: "x", Namespace: "default", Version: rev, Info: &releasev1.Info{Status: status},
			Chart: &chart.Chart{Metadata: &chart.Metadata{APIVersion: "v2", Name: "x", Version: "1.0.0"}, Values: map[string]any{}, Templates: []*common.File{}},
			Hooks: []*releasev1.Hook{{Name: "check", Kind: "Pod", Path: "check.yaml", Events: []releasev1.HookEvent{releasev1.HookTest},
				Manifest: "apiVersion: v1\nkind: Pod\nmetadata: {name: check, namespace: default}\nspec: {containers: [{name: c, image: i}]}\n"}}}
		testza.AssertNoError(t, store.Create(fmt.Sprintf("sh.helm.release.v1.x.v%d", rev), rel))
	}
	list, err := client.List(context.Background(), metav1.ListOptions{})
	testza.AssertNoError(t, err)
	var out []any
	for i := range list.Items {
		list.Items[i].Kind, list.Items[i].APIVersion = "Secret", "v1"
		out = append(out, &list.Items[i])
	}
	return out
}

// clusterCall is one call of klados to an API server.
type clusterCall struct {
	what string
	// discovery and what the API server serves are shared by whoever asks.
	discovery, write bool
	// served: it carries the context that the RPC was given.
	served bool
}

// agreeable is klados connected to an agreeableAPI.
type agreeable struct {
	id     string
	srv    *Server
	api    *agreeableAPI
	specs  map[string]connect.Spec
	client *connect.Client
	fields map[protoreflect.Name]func() any

	mu    sync.Mutex
	calls []clusterCall
}

func newAgreeable(t *testing.T) *agreeable {
	t.Helper()
	api := &agreeableAPI{secrets: releaseSecrets(t)}
	c, srv, _, id := oneCluster(t, api, nil)
	ctx := context.Background()
	mgr := srv.deps.App.ClusterManager()
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	testza.AssertNoError(t, mgr.Serve(ctx, cluster.Request{Context: id}, func(context.Context) error { return nil }))
	cs := srv.connectServer()
	a := &agreeable{id: id, srv: srv, api: api, specs: map[string]connect.Spec{}, client: connect.NewClient(connectinprocess.New(cs))}
	for spec := range cs.Specs() {
		a.specs[spec.Procedure] = spec
	}
	testza.AssertNoError(t, mgr.ObserveCallsForTest(id, func(r *http.Request, served bool) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		discovery := r.URL.Path == "/version" || parts[0] == "openapi" || parts[0] == "api" && len(parts) < 3 || parts[0] == "apis" && len(parts) < 4 ||
			len(parts) > 1 && parts[1] == "apiextensions.k8s.io"
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls = append(a.calls, clusterCall{what: r.Method + " " + r.URL.Path, discovery: discovery, served: served,
			write: r.Method != http.MethodGet && !discovery && parts[1] != "authorization.k8s.io"})
	}))

	claims := 0
	spawn := func() []byte {
		claims++
		b, _ := json.Marshal(map[string]string{"contextName": id, "namespace": "default", "pvcName": fmt.Sprint("claim-", claims)})
		return b
	}
	deployment, _ := json.Marshal((&agreeableAPI{}).object("apps/v1", "deployments", "default", "x"))
	a.fields = map[protoreflect.Name]func() any{
		"context": func() any { return id }, "namespace": func() any { return "default" }, "name": func() any { return "x" },
		"gvr": func() any { return "apps.v1.deployments" }, "node_name": func() any { return "x" }, "release_name": func() any { return "x" },
		"revision": func() any { return 1 }, "from": func() any { return 1 }, "to": func() any { return 2 },
		"replicas": func() any { return 2 }, "new_size": func() any { return "2Gi" }, "timeout": func() any { return 5 },
		"object_json":  func() any { return deployment },
		"yaml_content": func() any { return string(deployment) },
		"request_json": func() any { return spawn() },
		"asked":        func() any { return []string{"/x", "/y"} },
		"id": func() any {
			res, err := c.volumeBrowser.Spawn(ctx, &kladosv1.VolumeBrowserSpawnRequest{RequestJson: spawn()})
			testza.AssertNoError(t, err)
			var pod struct{ ID string }
			testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &pod))
			return pod.ID
		},
	}
	return a
}

// run sends an RPC about an object that exists, and returns the calls it
// made to the cluster.
func (a *agreeable) run(t *testing.T, procedure string) ([]clusterCall, error) {
	t.Helper()
	spec := a.specs[procedure]
	md := spec.Schema.(protoreflect.MethodDescriptor)
	in, err := protoregistry.GlobalTypes.FindMessageByName(md.Input().FullName())
	testza.AssertNoError(t, err)
	out, err := protoregistry.GlobalTypes.FindMessageByName(md.Output().FullName())
	testza.AssertNoError(t, err)
	req := in.New()
	for i := range req.Descriptor().Fields().Len() {
		f := req.Descriptor().Fields().Get(i)
		value, ok := a.fields[f.Name()]
		if !ok || f.IsMap() {
			continue
		}
		if f.IsList() {
			if all, ok := value().([]string); ok {
				for _, one := range all {
					req.Mutable(f).List().Append(protoreflect.ValueOf(one))
				}
			}
			continue
		}
		switch v := value().(type) {
		case int:
			if f.Kind() == protoreflect.Int64Kind {
				req.Set(f, protoreflect.ValueOfInt64(int64(v)))
			} else {
				req.Set(f, protoreflect.ValueOfInt32(int32(v)))
			}
		default:
			req.Set(f, protoreflect.ValueOf(v))
		}
	}
	a.mu.Lock()
	a.calls = nil
	a.mu.Unlock()
	err = a.client.CallUnary(context.Background(), spec, req.Interface(), out.New().Interface())
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls), err
}

// What an RPC answers about a write whose cluster went down, and whether the
// write may still go out, is known from its calls: they must carry the
// context that the RPC was given (cluster.Manager.Serve). Every cluster write
// is run against an API that agrees to everything, and each call it makes is
// looked at.
func TestWrites_EveryCallCarriesTheRequestsContext(t *testing.T) {
	notHere := map[string]string{
		kladosv1connect.PluginServiceRunActionProcedure:     "it needs a panel; TestActionEffects_KeepTheirPromises checks its writes",
		kladosv1connect.DrainServiceStartDrainProcedure:     "the drain is an operation of its own (cluster.ThroughOutages)",
		kladosv1connect.ExecServiceOpenExecSessionProcedure: "the shell opens with its WebSocket",
	}
	a := newAgreeable(t)
	for _, procedure := range slices.Sorted(maps.Keys(clusterWrites)) {
		if notHere[procedure] != "" {
			continue
		}
		t.Run(procedure, func(t *testing.T) {
			calls, err := a.run(t, procedure)
			testza.AssertTrue(t, slices.ContainsFunc(calls, func(c clusterCall) bool { return c.write }), "it wrote nothing (%v): %v", err, calls)
			for _, c := range calls {
				testza.AssertTrue(t, c.served || c.discovery, "%s does not carry the request's context", c.what)
			}
		})
	}
}

// An RPC that klados answers without a call to the cluster works while the
// cluster is down, if localProcedures has it.
func TestAvailability_RPCsThatNeedNoClusterAreLocal(t *testing.T) {
	const noSource = "it asks a metrics source, and this cluster has none"
	needIt := map[string]string{
		kladosv1connect.DrainServiceStartDrainProcedure:            "the drain it starts asks",
		kladosv1connect.ExecServiceOpenExecSessionProcedure:        "the shell opens with its WebSocket",
		kladosv1connect.MetricsServiceGetListMetricsProcedure:      noSource,
		kladosv1connect.MetricsServiceGetNamespaceMetricsProcedure: noSource,
		kladosv1connect.MetricsServiceGetPluginMetricsProcedure:    noSource,
		kladosv1connect.MetricsServiceGetResourceMetricsProcedure:  noSource,
	}
	a := newAgreeable(t)
	for _, procedure := range slices.Sorted(maps.Keys(a.specs)) {
		if contextField(a.specs[procedure]) == nil || stateProcedures[procedure] || connectionProcedures[procedure] ||
			localProcedures[procedure] || needIt[procedure] != "" {
			continue
		}
		t.Run(procedure, func(t *testing.T) {
			a.api.forget()
			calls, err := a.run(t, procedure)
			testza.AssertTrue(t, len(calls) > 0, "it asked the cluster nothing (%v)", err)
			testza.AssertTrue(t, clusterWrites[procedure] || len(a.api.writes()) == 0, "a write that is no cluster write: %v", a.api.writes())
		})
	}
}
