package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
)

// A context whose user is defined in two other kubeconfigs cannot connect;
// Helm RPCs for it fail with that reason as FailedPrecondition.
func TestHelmHandler_UnusableContextIsFailedPrecondition(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
		return p
	}
	user := func(ctx, server string) string {
		return "apiVersion: v1\nkind: Config\nclusters:\n- name: " + ctx + "\n  cluster: {server: \"" + server + "\"}\n" +
			"users:\n- name: admin\n  user: {token: placeholder}\ncontexts:\n- name: " + ctx + "\n  context: {cluster: " + ctx + ", user: admin}\n"
	}
	a := write("a.yaml", user("ctx-a", "https://a.invalid:6443"))
	c := write("c.yaml", user("ctx-c", "https://c.invalid:6443"))
	split := write("split.yaml", "apiVersion: v1\nkind: Config\nclusters:\n- name: s\n  cluster: {server: \"https://split.invalid:6443\"}\n"+
		"contexts:\n- name: split\n  context: {cluster: s, user: admin}\n")
	t.Setenv("KUBECONFIG", strings.Join([]string{a, c, split}, string(os.PathListSeparator)))

	srv := bootstrapServer(t)
	client := newRPCClients(connect.NewClient(connectinprocess.New(srv.connectServer())))
	ctx := context.Background()
	id := firstID(t, srv.deps.App.ClusterManager(), "split")

	calls := map[string]func() error{
		"rollback": func() error {
			_, err := client.helm.Rollback(ctx, &kladosv1.HelmRollbackRequest{Context: id, Namespace: "ns", ReleaseName: "rel", Revision: 1})
			return err
		},
		"values": func() error {
			_, err := client.helm.GetValues(ctx, &kladosv1.HelmGetValuesRequest{Context: id, Namespace: "ns", ReleaseName: "rel"})
			return err
		},
		"history": func() error {
			_, err := client.helm.GetHistory(ctx, &kladosv1.HelmReleaseRequest{Context: id, Namespace: "ns", ReleaseName: "rel"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			cerr, ok := errors.AsType[*connect.Error](call())
			testza.AssertTrue(t, ok)
			testza.AssertEqual(t, connect.CodeFailedPrecondition, cerr.Code())
			testza.AssertContains(t, cerr.Message(), `context "split" in `+split+`: user "admin" is not defined in this file and is defined in several others`)
		})
	}
}
