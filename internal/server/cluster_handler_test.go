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
