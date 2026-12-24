//go:build realapi && linux

package realapi_test

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/cli-runtime/pkg/genericclioptions"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

// release installs one of a few objects of its name, as the helm command does.
func release(t *testing.T, ns, name string, change ...func(*action.Install)) (*action.Configuration, *chart.Chart) {
	t.Helper()
	flags := genericclioptions.NewConfigFlags(false)
	kubeconfig, context := shared.Kubeconfig(), realapi.Admin
	flags.KubeConfig, flags.Context, flags.Namespace = &kubeconfig, &context, &ns
	cfg := action.NewConfiguration()
	must(t, cfg.Init(flags, ns, "secret"))
	made := &chart.Chart{Metadata: &chart.Metadata{APIVersion: "v2", Name: "shop", Version: "0.1.0"},
		Templates: []*common.File{{Name: "templates/c.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: {{ .Release.Name }}}\ndata: {colour: {{ .Values.colour }}}\n---\napiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: {{ .Release.Name }}}\n---\napiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata: {name: {{ .Release.Name }}}\nspec: {podSelector: {}}\n")}}}
	install := action.NewInstall(cfg)
	install.ReleaseName, install.Namespace, install.WaitStrategy = name, ns, kube.HookOnlyStrategy
	for _, fn := range change {
		fn(install)
	}
	_, err := install.Run(made, map[string]any{"colour": "red"})
	must(t, err)
	return cfg, made
}

// Releases as the helm command makes them, of version 4 and, applied by the
// client, of version 3, are listed, rolled back and uninstalled.
func TestHelm(t *testing.T) {
	a := connected(t, realapi.Admin)
	for name, serverSide := range map[string]bool{"four": true, "three": false} {
		t.Run(name, func(t *testing.T) {
			ns := a.namespace()
			cfg, made := release(t, ns, name, func(i *action.Install) { i.ServerSideApply = serverSide })
			upgrade := action.NewUpgrade(cfg)
			upgrade.Namespace, upgrade.WaitStrategy = ns, kube.HookOnlyStrategy
			_, err := upgrade.Run(name, made, map[string]any{"colour": "blue"})
			must(t, err)

			v := a.view(realtime.Query{Scope: realtime.Scope{GVR: helm.VirtualGVR, Namespaces: []string{ns}}})
			a.eventually("the release", func() bool { return rows(v)[name] != nil })
			colour := func() any {
				data, _, _ := nested(a.get("core.v1.configmaps", ns, name).Object, "data", "colour")
				return data
			}
			testza.AssertEqual(t, "blue", colour())
			must(t, a.Helm.Rollback(a.ctx, a.id, ns, name, 1, helm.RollbackOpts{Timeout: time.Minute}))
			testza.AssertEqual(t, "red", colour())
			a.tab(ns, name, "helm-history", nil).says("Rollback to 1")
			a.tab(ns, name, "helm-resources", nil).says("Objects of the release (3)", "ClusterRole", "ConfigMap", "NetworkPolicy")
			must(t, a.Helm.Uninstall(a.ctx, a.id, ns, name, helm.UninstallOpts{Timeout: time.Minute}))
			_, err = a.kube.CoreV1().ConfigMaps(ns).Get(a.ctx, name, getOptions)
			testza.AssertTrue(t, apierrors.IsNotFound(err))
			a.eventually("no release", func() bool { return len(rows(v)) == 0 })
		})
	}
}

// What a user may do to a release goes by what he may do to its Secrets and to
// what it owns.
func TestHelmPermissions(t *testing.T) {
	a := connected(t, realapi.Limited)
	ns := a.namespace()
	release(t, ns, "r")
	may := func() services.HelmPermissions {
		return a.Helm.GetReleasePermissions(a.ctx, a.id, ns)
	}
	a.allow(ns, []string{"secrets", "configmaps"}, "get", "list")
	a.eventually("the release to be readable", func() bool {
		_, err := a.Resource.Engine().Get(a.ctx, a.id, helm.VirtualGVR, ns, "r")
		return err == nil
	})
	testza.AssertEqual(t, services.HelmPermissions{}, may())
	a.allow(ns, []string{"secrets"}, "create", "update")
	a.eventually("the right to roll back", func() bool { return may().CanRollback })
	testza.AssertFalse(t, may().CanUninstall)
}
