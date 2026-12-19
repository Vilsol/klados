package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// Every RPC the server serves is classified: it changes a cluster (refused
// on a read-only one) or it is safe there. A new RPC fails this test until
// it is put in one of the two tables; until then the interceptor treats it
// as a write.
func TestReadOnly_EveryProcedureIsClassified(t *testing.T) {
	freshState(t)
	srv := startServer(t)
	served := map[string]bool{}
	for spec := range srv.connectServer().Specs() {
		served[spec.Procedure] = true
		_, write := clusterWrites[spec.Procedure]
		safe := readOnlySafe[spec.Procedure]
		testza.AssertTrue(t, write != safe, "%s must be in exactly one of clusterWrites and readOnlySafe", spec.Procedure)
		if write && contextField(spec) == nil {
			testza.AssertTrue(t, writesCheckedByService[spec.Procedure], "%s writes but has no context field: its service must check, and it must be listed in writesCheckedByService", spec.Procedure)
		}
	}
	testza.AssertTrue(t, len(served) > 150, "every procedure: %d", len(served))
	for proc := range clusterWrites {
		testza.AssertTrue(t, served[proc], "%s is classified but not served", proc)
	}
	for proc := range readOnlySafe {
		testza.AssertTrue(t, served[proc], "%s is classified but not served", proc)
	}
	testza.AssertEqual(t, "/klados.v1.NewService/Mutate", writeAction("/klados.v1.NewService/Mutate"), "an unclassified RPC is a write")
	testza.AssertEqual(t, "", writeAction(kladosv1connect.ResourceServiceGetResourceProcedure))
	testza.AssertEqual(t, "deleting a resource", writeAction(kladosv1connect.ResourceServiceDeleteResourceProcedure))
}

func assertReadOnlyRefusal(t *testing.T, err error, action, cluster string) {
	t.Helper()
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok, "a connect error: %v", err)
	if ok {
		testza.AssertEqual(t, connect.CodePermissionDenied, cerr.Code(), cerr.Message())
		testza.AssertEqual(t, action+` refused: cluster "`+cluster+`" is read-only`, cerr.Message())
	}
}

func isPermissionDenied(err error) bool {
	cerr, ok := errors.AsType[*connect.Error](err)
	return ok && cerr.Code() == connect.CodePermissionDenied
}

// Every RPC that changes a cluster is refused on the server for a read-only
// cluster, before its handler runs: the context's own setting, never another
// context's of the same name, and the global one.
func TestReadOnly_EveryClusterWriteIsRefused(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	for _, id := range []string{p.first, p.second} {
		_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	_, err := p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":true}`)})
	testza.AssertNoError(t, err)

	cs := p.srv.connectServer()
	client := connect.NewClient(connectinprocess.New(cs))
	call := func(spec connect.Spec, id string) error {
		md := spec.Schema.(protoreflect.MethodDescriptor)
		in, err := protoregistry.GlobalTypes.FindMessageByName(md.Input().FullName())
		testza.AssertNoError(t, err)
		out, err := protoregistry.GlobalTypes.FindMessageByName(md.Output().FullName())
		testza.AssertNoError(t, err)
		req := in.New()
		req.Set(req.Descriptor().Fields().ByName("context"), protoreflect.ValueOfString(id))
		return client.CallUnary(ctx, spec, req.Interface(), out.New().Interface())
	}
	n := 0
	for spec := range cs.Specs() {
		action := clusterWrites[spec.Procedure]
		if action == "" || contextField(spec) == nil {
			continue
		}
		n++
		t.Run(spec.Procedure, func(t *testing.T) { assertReadOnlyRefusal(t, call(spec, p.second), action, "prod · b.yaml") })
	}
	testza.AssertEqual(t, len(clusterWrites)-len(writesCheckedByService), n, "every cluster write with a context field")

	ns, name := p.apiB.Namespace(synthetic.GVRPods, 0), p.apiB.Name(synthetic.GVRPods, 0)
	del := func(id string) error {
		_, err := p.c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
		return err
	}
	testza.AssertNoError(t, del(p.first), "the other prod is writable")
	_, err = p.c.resource.ListResourcesWithVersion(ctx, &kladosv1.ListResourcesWithVersionRequest{Context: p.second, Gvr: synthetic.GVRPods})
	testza.AssertNoError(t, err, "reads pass")
	_, err = p.c.portForward.StartForward(ctx, &kladosv1.PortForwardStartRequest{Context: p.second, Namespace: ns, TargetKind: "Pod", TargetName: name, RemotePort: 80})
	testza.AssertFalse(t, isPermissionDenied(err), "a port-forward is no cluster write: %v", err)

	testza.AssertNoError(t, p.srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	assertReadOnlyRefusal(t, del(p.first), "deleting a resource", "prod · a.yaml")
}

// The volume browser's spawn requests carry their context in JSON; the
// service refuses them with the same error.
func TestReadOnly_VolumeBrowserSpawnIsRefused(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	_, err = p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":true}`)})
	testza.AssertNoError(t, err)
	body := []byte(`{"contextName":"` + p.second + `","namespace":"ns","pvcName":"data"}`)
	_, err = p.c.volumeBrowser.Spawn(ctx, &kladosv1.VolumeBrowserSpawnRequest{RequestJson: body})
	assertReadOnlyRefusal(t, err, "starting a volume browser", "prod · b.yaml")
	_, err = p.c.volumeBrowser.Replace(ctx, &kladosv1.VolumeBrowserReplaceRequest{Id: "none", RequestJson: body})
	assertReadOnlyRefusal(t, err, "starting a volume browser", "prod · b.yaml")
}

// A held name's read-only setting refuses writes to the context it resolves
// to, addressed by id.
func TestReadOnly_HeldNameRefusesWritesByID(t *testing.T) {
	freshState(t)
	files := writeKubeconfigs(t, []string{"prod"}, "https://b.invalid:6443")
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing.yaml")+string(os.PathListSeparator)+files[0])
	cfgPath := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o700))
	testza.AssertNoError(t, os.WriteFile(cfgPath, []byte(`{"clusters":{"prod":{"readOnly":true}}}`), 0o600))
	srv := startServer(t)
	id := firstID(t, srv.deps.App.ClusterManager(), "prod")
	testza.AssertEqual(t, "prod", srv.deps.App.ClusterManager().StateKey(id), "held")
	_, err := inProcess(srv).resource.UpdateResourceRaw(context.Background(), &kladosv1.MutateResourceRequest{Context: id, Gvr: "core.v1.configmaps", Namespace: "ns", ObjectJson: []byte(`{}`)})
	assertReadOnlyRefusal(t, err, "saving YAML", "prod")
}
