package helm

import (
	"sync"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
)

// RESTClientGetter hands Helm a context's already resolved client
// configuration, so Helm reaches the same server with the same credentials as
// the klados connection instead of resolving kubeconfig files again.
type RESTClientGetter struct {
	config *rest.Config
	loader clientcmd.ClientConfig

	once    sync.Once
	disc    discovery.CachedDiscoveryInterface
	discErr error
}

// NewRESTClientGetter wraps config; loader answers Helm's namespace lookups.
func NewRESTClientGetter(config *rest.Config, loader clientcmd.ClientConfig) *RESTClientGetter {
	return &RESTClientGetter{config: config, loader: loader}
}

func (g *RESTClientGetter) ToRESTConfig() (*rest.Config, error) {
	return rest.CopyConfig(g.config), nil
}

// ToDiscoveryClient caches discovery in memory, never on disk.
func (g *RESTClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	g.once.Do(func() {
		dc, err := discovery.NewDiscoveryClientForConfig(rest.CopyConfig(g.config))
		if err != nil {
			g.discErr = err
			return
		}
		g.disc = memory.NewMemCacheClient(dc)
	})
	return g.disc, g.discErr
}

func (g *RESTClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	dc, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	return restmapper.NewShortcutExpander(restmapper.NewDeferredDiscoveryRESTMapper(dc), dc, nil), nil
}

func (g *RESTClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return g.loader
}
