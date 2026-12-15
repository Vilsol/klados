package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
)

func TestClusterHandler_KubeconfigErrorsAndIssues(t *testing.T) {
	ctx := context.Background()
	srv := bootstrapServer(t)
	c := newRPCClients(connect.NewClient(connectinprocess.New(srv.connectServer())))

	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	testza.AssertNoError(t, os.WriteFile(bad, []byte("apiVersion: v1\nclusters: [::: oops\n"), 0o600))

	_, err := c.cluster.AddKubeconfigPath(ctx, &kladosv1.KubeconfigPathRequest{Path: bad})
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, connect.CodeInvalidArgument, cerr.Code())
	testza.AssertContains(t, cerr.Message(), bad+": not a valid kubeconfig")

	_, err = c.cluster.ImportKubeconfigContent(ctx, &kladosv1.ImportKubeconfigContentRequest{Content: "apiVersion: v1\nkind: Config\n"})
	cerr, ok = errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, connect.CodeInvalidArgument, cerr.Code())
	testza.AssertEqual(t, "the kubeconfig defines no contexts, clusters or users", cerr.Message())

	res, err := c.cluster.ListKubeconfigIssues(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	var issues cluster.KubeconfigIssues
	testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &issues))
	testza.AssertEqual(t, cluster.KubeconfigIssues{Errors: []cluster.SourceError{}, Shadowed: []cluster.ShadowedContext{}}, issues)
}

// A per-cluster write for a context that is not loaded is refused as
// NotFound, with nothing stored under the reference.
func TestPerClusterWritesForUnknownContextAreNotFound(t *testing.T) {
	ctx := context.Background()
	srv := bootstrapServer(t)
	c := newRPCClients(connect.NewClient(connectinprocess.New(srv.connectServer())))
	for name, call := range map[string]func() error{
		"SwitchNamespace": func() error {
			_, err := c.cluster.SwitchNamespace(ctx, &kladosv1.SwitchNamespaceRequest{Context: "not-loaded", Namespace: "ns"})
			return err
		},
		"SetLastActiveContext": func() error {
			_, err := c.app.SetLastActiveContext(ctx, &kladosv1.ContextRequest{Context: "not-loaded"})
			return err
		},
		"UpdateClusterSettings": func() error {
			_, err := c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: "not-loaded", PatchJson: []byte(`{"readOnly": true}`)})
			return err
		},
	} {
		cerr, ok := errors.AsType[*connect.Error](call())
		testza.AssertTrue(t, ok, name)
		testza.AssertEqual(t, connect.CodeNotFound, cerr.Code(), name)
		testza.AssertEqual(t, `context "not-loaded" is not loaded`, cerr.Message(), name)
	}
	_, err := c.app.SetLastActiveContext(ctx, &kladosv1.ContextRequest{Context: ""})
	testza.AssertNoError(t, err, "clearing the last active context needs no context")
}
