//go:build realapi && linux

package realapi_test

import (
	"testing"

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

// Releases as the helm command makes them, of version 4 and, applied by the
// client, of version 3, are listed, rolled back and uninstalled.
func TestHelm(t *testing.T) {
	a := connected(t, realapi.Admin)
	for name, serverSide := range map[string]bool{"four": true, "three": false} {
		t.Run(name, func(t *testing.T) {
			ns := a.namespace()
			flags := genericclioptions.NewConfigFlags(false)
			kubeconfig, context := shared.Kubeconfig(), realapi.Admin
			flags.KubeConfig, flags.Context, flags.Namespace = &kubeconfig, &context, &ns
			cfg := action.NewConfiguration()
			must(t, cfg.Init(flags, ns, "secret"))
			made := &chart.Chart{Metadata: &chart.Metadata{APIVersion: "v2", Name: "shop", Version: "0.1.0"},
				Templates: []*common.File{{Name: "templates/c.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: {{ .Release.Name }}}\ndata: {colour: {{ .Values.colour }}}\n")}}}
			install := action.NewInstall(cfg)
			install.ReleaseName, install.Namespace, install.ServerSideApply, install.WaitStrategy = name, ns, serverSide, kube.HookOnlyStrategy
			_, err := install.Run(made, map[string]any{"colour": "red"})
			must(t, err)
			upgrade := action.NewUpgrade(cfg)
			upgrade.Namespace, upgrade.WaitStrategy = ns, kube.HookOnlyStrategy
			_, err = upgrade.Run(name, made, map[string]any{"colour": "blue"})
			must(t, err)

			v := a.view(realtime.Query{Scope: realtime.Scope{GVR: helm.VirtualGVR, Namespaces: []string{ns}}})
			a.eventually("the release", func() bool { return rows(v)[name] != nil })
			colour := func() any {
				data, _, _ := nested(a.get("core.v1.configmaps", ns, name).Object, "data", "colour")
				return data
			}
			testza.AssertEqual(t, "blue", colour())
			must(t, a.Helm.Rollback(a.ctx, a.id, ns, name, 1, services.HelmRollbackOpts{Timeout: 30}))
			testza.AssertEqual(t, "red", colour())
			history, err := a.Helm.GetHistory(a.ctx, a.id, ns, name)
			must(t, err)
			testza.AssertLen(t, history, 3)
			must(t, a.Helm.Uninstall(a.ctx, a.id, ns, name, services.HelmUninstallOpts{Timeout: 30}))
			_, err = a.kube.CoreV1().ConfigMaps(ns).Get(a.ctx, name, getOptions)
			testza.AssertTrue(t, apierrors.IsNotFound(err))
			a.eventually("no release", func() bool { return len(rows(v)) == 0 })
		})
	}
}
