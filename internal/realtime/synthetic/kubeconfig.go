package synthetic

import (
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// WriteKubeconfig writes a kubeconfig whose only context, contextName,
// points at a Handler served on url without credentials.
func WriteKubeconfig(path, contextName, url string) error {
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters[contextName] = &clientcmdapi.Cluster{Server: url}
	cfg.AuthInfos[contextName] = &clientcmdapi.AuthInfo{}
	cfg.Contexts[contextName] = &clientcmdapi.Context{Cluster: contextName, AuthInfo: contextName, Namespace: "ns-000"}
	cfg.CurrentContext = contextName
	return clientcmd.WriteToFile(*cfg, path)
}
