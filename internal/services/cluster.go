package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/slox"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type ClusterService struct {
	appService       *AppService
	session          *session.Session
	volumeBrowserSvc *VolumeBrowserService
	helmSvc          *HelmService
	ctx              context.Context
}

func NewClusterService(appSvc *AppService, sess *session.Session) *ClusterService {
	c := &ClusterService{
		appService: appSvc,
		session:    sess,
	}
	return c
}

//wails:ignore
func (c *ClusterService) SetVolumeBrowserService(svc *VolumeBrowserService) {
	c.volumeBrowserSvc = svc
}

//wails:ignore
func (c *ClusterService) SetHelmService(svc *HelmService) {
	c.helmSvc = svc
}

func (c *ClusterService) Startup(ctx context.Context) error {
	c.ctx = ctx
	return nil
}

// For is the service with ctx as the context of its calls to clusters
// (ResourceService.For). Connect and Activate use their own.
func (c *ClusterService) For(ctx context.Context) *ClusterService {
	bound := *c
	bound.ctx = ctx
	return &bound
}

func (c *ClusterService) Shutdown() error {
	return nil
}

func (c *ClusterService) manager() *cluster.Manager {
	return c.appService.ClusterManager()
}

// ListContexts lists every context, in load order.
func (c *ClusterService) ListContexts() []cluster.KubeContext {
	contexts := c.manager().ListContexts()
	for i := range contexts {
		_, contexts[i].ForForwards = c.appService.forForwards.Load(string(contexts[i].ID))
		c.appService.links.tell(&contexts[i])
	}
	return contexts
}

// Connect connects a context because the user says so, or tries again now.
func (c *ClusterService) Connect(contextName string) error {
	defer c.appService.links.lock(contextName)()
	return c.connect(contextName)
}

// Visit connects a context because the user goes to a place in it. One that they
// disconnected stays so, and one whose connection is down or could not be made is
// not tried again for it: a credential plugin may ask the user for something each
// time.
func (c *ClusterService) Visit(contextName string) error {
	l := &c.appService.links
	defer l.lock(contextName)()
	if _, err := c.manager().GetConnection(contextName); err == nil || l.isByHand(contextName) || l.failure(contextName) != nil {
		return nil
	}
	return c.connect(contextName)
}

func (c *ClusterService) connect(contextName string) error {
	l := &c.appService.links
	l.byHand.Delete(contextName)
	if _, again := l.failed.LoadAndDelete(contextName); again {
		c.appService.emitContext(contextName, "status:", ":problem", nil)
	}
	if err := c.manager().Connect(c.ctx, contextName); err != nil {
		l.failed.Store(contextName, err.Error())
		c.appService.emitContext(contextName, "status:", ":problem", l.failure(contextName))
		return err
	}
	c.appService.forForwards.Delete(contextName)
	c.connected(contextName)
	return nil
}

// connected is what follows when a user has connected a context, or opened one
// that was connected for its port-forwards alone.
func (c *ClusterService) connected(contextName string) {
	c.session.Update(func(s *session.Session) {
		s.ConnectedClusters = appendUnique(s.ConnectedClusters, contextName)
	})

	if ps := c.appService.PluginService(); ps != nil {
		ps.EmitClusterEvent("cluster:connected", c.eventPayload(contextName, nil))
	}

	if c.volumeBrowserSvc != nil {
		c.volumeBrowserSvc.OnClusterConnected(contextName)
	}

	if c.helmSvc != nil {
		go func() {
			defer caught.Panic(c.ctx, "looking for Helm releases", nil)
			c.helmSvc.OnClusterConnected(c.ctx, contextName)
		}()
	}
}

func (c *ClusterService) Disconnect(contextName string) error {
	// Its volume browser pods go first: they cannot be deleted without the
	// connection.
	if vbm := c.appService.VolumeBrowserManager(); vbm != nil {
		ctx, cancel := context.WithTimeout(c.ctx, volumeBrowserShutdownTimeout)
		defer cancel()
		if err := vbm.StopForContext(ctx, contextName); err != nil {
			slox.Warn(c.ctx, "volumebrowser: cleanup on disconnect failed", "context", contextName, "error", err)
		}
	}

	c.appService.forForwards.Delete(contextName)
	l := &c.appService.links
	defer l.lock(contextName)()
	l.byHand.Store(contextName, true)
	l.failed.Delete(contextName)
	if err := c.manager().Disconnect(contextName); err != nil {
		return err
	}

	c.session.Update(func(s *session.Session) {
		s.ConnectedClusters = removeString(s.ConnectedClusters, contextName)
	})

	if ps := c.appService.PluginService(); ps != nil {
		ps.EmitClusterEvent("cluster:disconnected", c.eventPayload(contextName, nil))
	}
	return nil
}

func (c *ClusterService) Activate(contextName string) error {
	if err := c.manager().Activate(c.ctx, contextName); err != nil {
		return err
	}
	if _, was := c.appService.forForwards.LoadAndDelete(contextName); was {
		c.connected(contextName)
	}
	if ps := c.appService.PluginService(); ps != nil {
		ps.EmitClusterEvent("cluster:activated", c.eventPayload(contextName, nil))
	}
	return nil
}

func (c *ClusterService) Deactivate(contextName string) error {
	c.manager().Deactivate(contextName)
	if ps := c.appService.PluginService(); ps != nil {
		ps.EmitClusterEvent("cluster:deactivated", c.eventPayload(contextName, nil))
	}
	return nil
}

func (c *ClusterService) ListNamespaces(contextName string) ([]string, error) {
	return c.manager().ListNamespaces(c.ctx, contextName)
}

func (c *ClusterService) SwitchNamespace(contextName, namespace string) error {
	if err := c.appService.writeState(contextName, func(key string) error {
		c.session.Update(func(s *session.Session) {
			if s.ActiveNamespaces == nil {
				s.ActiveNamespaces = make(map[string]string)
			}
			s.ActiveNamespaces[key] = namespace
		})
		return nil
	}); err != nil {
		return err
	}

	if ps := c.appService.PluginService(); ps != nil {
		ps.EmitClusterEvent("namespace:changed", c.eventPayload(contextName, map[string]string{"namespace": namespace}))
	}
	return nil
}

func (c *ClusterService) GetActiveNamespace(contextName string) string {
	var ns string
	c.session.Read(func(s *session.Session) { ns = s.ActiveNamespaces[contextName] })
	return ns
}

func (c *ClusterService) CreateNamespace(contextName, name string) error {
	return c.appService.Serve(c.ctx, cluster.Request{Context: contextName, Write: "creating a namespace"}, func(ctx context.Context, id string) error {
		return c.manager().CreateNamespace(ctx, id, name)
	})
}

func (c *ClusterService) DeleteNamespace(contextName, name string) error {
	return c.appService.Serve(c.ctx, cluster.Request{Context: contextName, Write: "deleting a namespace"}, func(ctx context.Context, id string) error {
		return c.manager().DeleteNamespace(ctx, id, name)
	})
}

// InvalidKubeconfigError is a kubeconfig the user tried to add or import that
// cannot be used; nothing was saved.
type InvalidKubeconfigError struct{ Err error }

func (e *InvalidKubeconfigError) Error() string { return e.Err.Error() }
func (e *InvalidKubeconfigError) Unwrap() error { return e.Err }

func checkKubeconfig(name string, cfg *clientcmdapi.Config) error {
	// A file of only clusters or only users is part of a split kubeconfig.
	if len(cfg.Contexts) == 0 && len(cfg.Clusters) == 0 && len(cfg.AuthInfos) == 0 {
		return &InvalidKubeconfigError{fmt.Errorf("%s defines no contexts, clusters or users", name)}
	}
	return nil
}

// listKubeconfigs changes which kubeconfigs are listed. What could not be saved is not
// changed: the user is told so, and a later save of something else would list it.
func (c *ClusterService) listKubeconfigs(change func(paths []string) []string) ([]string, error) {
	var was, now []string
	err := c.appService.Config().Update(func(cfg *config.Config) {
		was = cfg.KubeconfigPaths
		cfg.KubeconfigPaths = change(slices.Clone(was))
		now = slices.Clone(cfg.KubeconfigPaths)
	})
	if keep := c.appService.keepKubeconfigs; err == nil && keep != nil {
		if err = keep(now); err != nil {
			_ = keep(was)
		}
	}
	if err != nil {
		c.appService.Config().Read(func(cfg *config.Config) {
			if slices.Equal(cfg.KubeconfigPaths, now) {
				cfg.KubeconfigPaths = was
			}
		})
		return nil, err
	}
	return now, nil
}

func (c *ClusterService) AddKubeconfigPath(path string) ([]cluster.KubeContext, error) {
	parsed, err := cluster.ReadKubeconfigFile(path)
	if err != nil {
		return nil, &InvalidKubeconfigError{err}
	}
	if err := checkKubeconfig(path, parsed); err != nil {
		return nil, err
	}
	paths, err := c.listKubeconfigs(func(paths []string) []string {
		if slices.Contains(paths, path) {
			return paths
		}
		return append(paths, path)
	})
	if err != nil {
		return nil, err
	}
	// A new file can make a borrowed cluster or user ambiguous; contexts
	// using one are disconnected.
	c.manager().ReloadKubeconfigs(paths)
	return c.ListContexts(), nil
}

// KubeconfigIssues is cluster.KubeconfigIssues and the parked state.
type KubeconfigIssues struct {
	cluster.KubeconfigIssues
	Parked []ParkedContext `json:"parked,omitempty"`
	// Merged are parked entries merged with nobody choosing in this run, or merged
	// or discarded as the user chose in an earlier one.
	Merged []MergeSummary `json:"merged,omitempty"`
	// Left are klados' copies of kubeconfigs that nothing uses, until the user deletes
	// them (DeleteKubeconfigCopy).
	Left []LeftCopy `json:"left,omitempty"`
	// TLSNotice says which clusters still skip TLS verification since that is a
	// setting of each, until DismissTLSNotice.
	TLSNotice string `json:"tlsNotice,omitempty"`
}

// ListKubeconfigIssues reports kubeconfig files and contexts that cannot be
// used, and the settings kept under context names that apply to no context
// (parked state), with what each is waiting for. A listed file that did
// not load and holds a name back says so; a missing $KUBECONFIG entry,
// which kubectl ignores, is listed only then.
func (c *ClusterService) ListKubeconfigIssues() KubeconfigIssues {
	mgr := c.manager()
	out := KubeconfigIssues{KubeconfigIssues: mgr.Issues(), Parked: c.appService.parked(), Merged: c.appService.mergedByThemselves(), Left: c.appService.leftCopies(), TLSNotice: c.appService.tlsNotice()}
	held := map[string][]string{}
	sources := map[string]cluster.FailedSource{}
	for _, p := range out.Parked {
		if !p.Held && len(p.Contexts) != 1 {
			// Parked by no file: no context or several have the name.
			continue
		}
		for _, f := range mgr.Blockers(p.Name) {
			held[f.Path] = append(held[f.Path], p.Name)
			sources[f.Path] = f
		}
	}
	for _, path := range slices.Sorted(maps.Keys(sources)) {
		f := sources[path]
		i := slices.IndexFunc(out.Errors, func(e cluster.SourceError) bool { return e.Path == path && e.Context == "" })
		if i < 0 {
			text := "file not found"
			if f.Empty {
				text = "the file is empty"
			}
			out.Errors = append(out.Errors, cluster.SourceError{Path: path, Error: text})
			i = len(out.Errors) - 1
		}
		out.Errors[i].Error += ". " + holdNote(f, held[path])
	}
	return out
}

// holdNote says what a failed source holds back and what ends it.
func holdNote(f cluster.FailedSource, names []string) string {
	note := "It may define " + strings.Join(names, ", ") + ": settings kept for them from before context ids apply to no context until it loads, or until you apply or discard them (see below)"
	if f.Default && os.Getenv(clientcmd.RecommendedConfigPathEnvVar) == "" {
		return note
	}
	return note + ". Removing it from the list leaves them for you to apply or discard"
}

// ApplyParkedState merges the settings kept under name into the context
// ref, a loaded context of that name.
func (c *ClusterService) ApplyParkedState(name, ref string) error {
	return c.appService.ApplyParked(name, ref)
}

// DiscardParkedState deletes the settings kept under name.
func (c *ClusterService) DiscardParkedState(name string) error {
	return c.appService.DiscardParked(name)
}

// PreviewParkedState says what ApplyParkedState(name, ref) would do, or
// with no ref DiscardParkedState(name).
func (c *ClusterService) PreviewParkedState(name, ref string) (MergeSummary, error) {
	return c.appService.PreviewParked(name, ref)
}

// contextIdentity is what makes a context in a new import the same as one in
// an earlier import: the API server it talks to and the user entry it uses.
// Credentials are not part of it, so a rotated token or certificate still
// matches.
type contextIdentity struct {
	server string
	user   string
}

func contextIdentities(cfg *clientcmdapi.Config) map[string]contextIdentity {
	out := make(map[string]contextIdentity, len(cfg.Contexts))
	for name, kctx := range cfg.Contexts {
		id := contextIdentity{user: kctx.AuthInfo}
		if cl, ok := cfg.Clusters[kctx.Cluster]; ok {
			id.server = cl.Server
		}
		out[name] = id
	}
	return out
}

// supersedes reports whether a new import replaces an earlier klados-managed
// import: every context of the earlier one is in the new one under the same
// name, server and user, i.e. a refreshed copy of the same kubeconfig. Another
// cluster that reuses the context names never qualifies; it is added beside
// the earlier import and reported as hidden by it.
func supersedes(newIDs, existing map[string]contextIdentity) bool {
	if len(existing) == 0 {
		return false
	}
	for name, id := range existing {
		if id.server == "" || newIDs[name] != id {
			return false
		}
	}
	return true
}

// ImportKubeconfigContent stores a kubeconfig under klados' imports
// directory and adds it. An import that supersedes earlier ones is written
// over the first of them, in config order, so the source path and with it the
// ids of its contexts stay; the other superseded imports are removed, and
// their contexts take over their ids in the kept file by re-homing. A new
// import gets a new file (newImportPath), but not from a second klados: the file has
// credentials, and only the list of a klados that ends would name it.
func (c *ClusterService) ImportKubeconfigContent(content string) ([]cluster.KubeContext, error) {
	parsed, err := clientcmd.Load([]byte(content))
	if err != nil {
		return nil, &InvalidKubeconfigError{errors.New("not a valid kubeconfig")}
	}
	if err := checkKubeconfig("the kubeconfig", parsed); err != nil {
		return nil, err
	}
	newIDs := contextIdentities(parsed)

	dir := c.appService.importsDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}

	// Find prior klados-managed imports this one supersedes, so an updated
	// kubeconfig replaces the stale copy instead of being hidden by it.
	cfg := c.appService.Config()
	var stalePaths []string
	cfg.Read(func(cfg *config.Config) {
		for _, p := range cfg.KubeconfigPaths {
			if filepath.Dir(p) != dir {
				continue
			}
			existing, err := cluster.ReadKubeconfigFile(p)
			if err != nil {
				continue
			}
			if supersedes(newIDs, contextIdentities(existing)) {
				stalePaths = append(stalePaths, p)
			}
		}
	})

	var path string
	if len(stalePaths) > 0 {
		path = stalePaths[0]
	} else if c.appService.Second() {
		return nil, errors.New("another klados on this computer saves the settings, so this one cannot keep a new kubeconfig. Import it in the other one, or quit that one first; a file that stays where it is can be added here by its path")
	} else if path, err = newImportPath(dir, []byte(content)); err != nil {
		return nil, err
	}

	// Connected contexts of the replaced imports (and whether they were
	// activated) are reconnected with the new credentials.
	reactivate := map[cluster.ContextID]bool{}
	for _, kc := range c.manager().ListContexts() {
		if !slices.Contains(stalePaths, kc.SourcePath) {
			continue
		}
		if _, err := c.manager().GetConnection(string(kc.ID)); err == nil {
			reactivate[kc.ID] = c.manager().IsActivated(string(kc.ID))
		}
	}

	_, missing := os.Lstat(path)
	if err := writeFileAtomic(path, []byte(content)); err != nil {
		return nil, err
	}

	if removed := stalePaths[min(1, len(stalePaths)):]; len(removed) > 0 {
		if _, err := c.listKubeconfigs(func(paths []string) []string {
			return slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(removed, p) })
		}); err != nil {
			return nil, err
		}
		for _, sp := range removed {
			if err := c.appService.deleteCopy(sp); err != nil {
				slox.Warn(c.ctx, "import: removing superseded kubeconfig failed", "path", sp, "error", err)
			}
		}
	}

	contexts, err := c.AddKubeconfigPath(path)
	if err != nil {
		if missing != nil { // nothing would name the new file, which has credentials
			err = errors.Join(err, os.Remove(path))
		}
		return nil, err
	}

	// The reload kept a connection whose entry changed in the kept file and
	// dropped one whose id moved into it; both connect again. A context now
	// defined elsewhere keeps that file's connection.
	for id, activated := range reactivate {
		if kc, ok := c.manager().LookupContext(id); !ok || kc.SourcePath != path {
			delete(reactivate, id)
			continue
		}
		ref := string(id)
		c.appService.endForwards(ref, kubeconfigChanged)
		if err := c.manager().Disconnect(ref); err != nil {
			slox.Warn(c.ctx, "import: reconnect disconnect failed", "id", id, "error", err)
			continue
		}
		if err := c.manager().Connect(c.ctx, ref); err != nil {
			slox.Warn(c.ctx, "import: reconnect connect failed", "id", id, "error", err)
			continue
		}
		if activated {
			if err := c.manager().Activate(c.ctx, ref); err != nil {
				slox.Warn(c.ctx, "import: reconnect activate failed", "id", id, "error", err)
			}
		}
	}
	if len(reactivate) > 0 {
		contexts = c.ListContexts()
	}

	return contexts, nil
}

// newImportPath names a new import after the first 8 hex digits of its
// content's sha256; a name another file already has gets a suffix (-2, -3,
// ...). A file with the same content is the same import.
func newImportPath(dir string, content []byte) (string, error) {
	sum := sha256.Sum256(content)
	base := fmt.Sprintf("%x", sum[:4])
	for n := 1; ; n++ {
		name := base + ".yaml"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.yaml", base, n)
		}
		p := filepath.Join(dir, name)
		existing, err := os.ReadFile(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return p, nil
		case err != nil:
			return "", err
		case bytes.Equal(existing, content):
			return p, nil
		}
	}
}

// writeFileAtomic replaces path's content in one rename, so a reader (the
// kubeconfig watcher) never sees a partial file.
func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".import-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// RemoveKubeconfigPath takes a kubeconfig out of the list, forgets what klados keeps
// about its contexts, and deletes the file if it is klados' own copy. With a
// KeptCopyError all but the last was done.
func (c *ClusterService) RemoveKubeconfigPath(path string) ([]cluster.KubeContext, error) {
	for _, p := range clientcmd.NewDefaultClientConfigLoadingRules().Precedence {
		if p == path {
			return nil, &InvalidKubeconfigError{errors.New("cannot forget default kubeconfig path")}
		}
	}

	paths, err := c.listKubeconfigs(func(paths []string) []string {
		return slices.DeleteFunc(paths, func(p string) bool { return p == path })
	})
	if err != nil {
		return nil, err
	}

	// A file still listed under another path (a symlink, $KUBECONFIG) stays
	// loaded: nothing of it is forgotten.
	listed := cluster.KubeconfigListed(path, paths)
	if !listed {
		c.forgetContexts(path, c.manager().SourceContexts(path))
		c.appService.removeDefinedBy(path)
		// A removed file's contexts are not re-homed into another file.
		c.manager().ForgetSource(path)
	}
	// Also disconnects contexts of other files that used a cluster or user
	// from this one.
	c.manager().ReloadKubeconfigs(paths)
	if !listed {
		if err := c.appService.deleteCopy(path); err != nil {
			slox.Warn(c.ctx, "deleting the copy of a removed kubeconfig failed", "path", path, "error", err)
			return c.ListContexts(), &KeptCopyError{err}
		}
	}
	return c.ListContexts(), nil
}

// forgetContexts drops what klados keeps about the contexts of a removed
// kubeconfig, by id: their connection, settings (cluster preferences,
// metrics, saved port-forwards, startup cluster) and session state. Open
// tabs are the frontend's and stay; a tab of a gone context shows an error.
func (c *ClusterService) forgetContexts(path string, ids []cluster.ContextID) {
	if len(ids) == 0 {
		return
	}
	slox.Info(c.ctx, "forgetting contexts of removed kubeconfig", "path", path, "contexts", ids)
	for _, id := range ids {
		if _, err := c.manager().GetConnection(string(id)); err != nil {
			continue
		}
		if err := c.Disconnect(string(id)); err != nil {
			slox.Warn(c.ctx, "disconnecting context of removed kubeconfig failed", "id", id, "error", err)
		}
	}
	for _, id := range ids {
		c.appService.links.byHand.Delete(string(id))
	}
	if err := c.appService.Config().Update(func(cfg *config.Config) {
		for _, id := range ids {
			delete(cfg.Clusters, string(id))
			delete(cfg.Metrics, string(id))
			delete(cfg.PortForwards, string(id))
			if cfg.StartupCluster == string(id) {
				cfg.StartupCluster = ""
			}
		}
	}); err != nil {
		slox.Warn(c.ctx, "forgetting settings of removed kubeconfig failed", "path", path, "error", err)
	}
	c.appService.FollowTLSVerify()
	c.session.Update(func(s *session.Session) {
		for _, id := range ids {
			s.ConnectedClusters = removeString(s.ConnectedClusters, string(id))
			delete(s.ActiveNamespaces, string(id))
			delete(s.SelectedNamespaces, string(id))
			if s.LastActiveContext == string(id) {
				s.LastActiveContext = ""
			}
		}
	})
}

type CapabilityState string

const (
	CapabilityAvailable   CapabilityState = "available"
	CapabilityUnavailable CapabilityState = "unavailable"
	CapabilityUnknown     CapabilityState = "unknown"
)

type ClusterInfo struct {
	Context          cluster.KubeContext `json:"context"`
	ServerURL        string              `json:"serverUrl"`
	MetricsServer    CapabilityState     `json:"metricsServer"`
	PrometheusURL    string              `json:"prometheusUrl"`
	PrometheusSource string              `json:"prometheusSource"`
}

func (c *ClusterService) GetClusterInfo(ctxName string) (ClusterInfo, error) {
	info := ClusterInfo{MetricsServer: CapabilityUnknown}

	found, ok := c.manager().LookupContext(cluster.ContextID(ctxName))
	if !ok {
		return info, fmt.Errorf("context not found: %s", ctxName)
	}
	info.Context = found

	info.ServerURL = c.manager().ServerURL(ctxName)

	resolved := c.appService.Config().ResolveForCluster(ctxName)
	if resolved.Metrics != nil && resolved.Metrics.PrometheusURL != "" {
		info.PrometheusURL = resolved.Metrics.PrometheusURL
		info.PrometheusSource = "configured"
	}

	if status, _ := c.manager().ConnectionState(ctxName); status != cluster.StatusConnected || !c.manager().MetricsKnown(ctxName) {
		return info, nil
	}
	used := c.manager().GetMetricsCapability(ctxName)
	info.MetricsServer = CapabilityUnavailable
	if used.HasMetricsServer {
		info.MetricsServer = CapabilityAvailable
	}
	// A configured one that does not answer is not used.
	if used.PrometheusURL != info.PrometheusURL {
		info.PrometheusURL, info.PrometheusSource = used.PrometheusURL, "detected"
	}
	if !used.HasPrometheus {
		info.PrometheusURL, info.PrometheusSource = "", ""
	}
	return info, nil
}

// eventPayload is a plugin cluster event's payload: the context's id, its
// kubeconfig name, and extra.
func (c *ClusterService) eventPayload(id string, extra map[string]string) []byte {
	m := map[string]string{"context": id, "contextName": c.manager().NameOf(id)}
	maps.Copy(m, extra)
	b, _ := json.Marshal(m)
	return b
}

func appendUnique(slice []string, item string) []string {
	for _, s := range slice {
		if s == item {
			return slice
		}
	}
	return append(slice, item)
}

func removeString(slice []string, item string) []string {
	result := make([]string, 0, len(slice))
	for _, s := range slice {
		if s != item {
			result = append(result, s)
		}
	}
	return result
}
