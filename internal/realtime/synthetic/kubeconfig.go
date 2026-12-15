package synthetic

import (
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TwinContext is the second context of the twin kubeconfig
// (Config.TwinKubeconfig), a name no other kubeconfig has.
const TwinContext = "FAKE-second-cluster"

// WriteKubeconfig writes a kubeconfig whose only context, contextName,
// points at a Handler served on url without credentials.
func WriteKubeconfig(path, contextName, url string) error {
	return writeKubeconfig(path, url, contextName)
}

// WriteTwinKubeconfig writes the twin kubeconfig: contextName again, then
// TwinContext, both pointing at url.
func WriteTwinKubeconfig(path, contextName, url string) error {
	return writeKubeconfig(path, url, contextName, TwinContext)
}

// writeKubeconfig writes the contexts, each with a cluster and user of its
// name, pointing at url; the first is current.
func writeKubeconfig(path, url string, contexts ...string) error {
	cfg := clientcmdapi.NewConfig()
	for _, name := range contexts {
		cfg.Clusters[name] = &clientcmdapi.Cluster{Server: url}
		cfg.AuthInfos[name] = &clientcmdapi.AuthInfo{}
		cfg.Contexts[name] = &clientcmdapi.Context{Cluster: name, AuthInfo: name, Namespace: "ns-000"}
	}
	cfg.CurrentContext = contexts[0]
	return clientcmd.WriteToFile(*cfg, path)
}
