package helm

import (
	"log/slog"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/kube"
	"k8s.io/cli-runtime/pkg/genericclioptions"
)

// init has klados change objects under the name that the helm command has there:
// under another one, neither could change what the other applied.
func init() { kube.ManagedFieldsManager = "helm" }

func newConfiguration(getter genericclioptions.RESTClientGetter, namespace string, logHandler slog.Handler) (*action.Configuration, error) {
	var opts []action.ConfigurationOption
	if logHandler != nil {
		opts = append(opts, action.ConfigurationSetLogger(logHandler))
	}
	cfg := action.NewConfiguration(opts...)
	if err := cfg.Init(getter, namespace, "secret"); err != nil {
		return nil, err
	}
	return cfg, nil
}
