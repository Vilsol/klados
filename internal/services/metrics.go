package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	metricsClientset "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/slox"
	"github.com/sasha-s/go-deadlock"
)

type MetricsService struct {
	appService *AppService
	pluginSvc  *PluginService
	ctx        context.Context
	stopWatch  func()

	mu deadlock.Mutex
	// providers holds the Prometheus client of each connection, by context
	// id, until the connection ends or its URL changes.
	providers map[string]*heldProvider
	// detections holds the running detection of each context id.
	detections map[string]*detection
}

type heldProvider struct {
	*metrics.PrometheusProvider
	conn *cluster.Connection
	url  string
	// forget stops waiting for the connection to end.
	forget func() bool
}

type detection struct{ cancel context.CancelFunc }

func NewMetricsService(appSvc *AppService) *MetricsService {
	return &MetricsService{appService: appSvc}
}

//wails:ignore
func (s *MetricsService) SetPluginService(ps *PluginService) {
	s.pluginSvc = ps
}

func (s *MetricsService) Startup(ctx context.Context) error {
	// It only reads, for a user who can ask again.
	s.ctx = cluster.FailFast(ctx)

	// The config's lock is held while the event is emitted, so the settings
	// are read elsewhere.
	changed := make(chan struct{}, 1)
	unsubscribe := s.appService.On("config:updated", func([]byte) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	watchCtx, cancel := context.WithCancel(ctx)
	s.stopWatch = func() { unsubscribe(); cancel() }
	urls := s.configuredURLs()
	go func() {
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-changed:
				urls = s.applyURLs(urls)
			}
		}
	}()
	return nil
}

func (s *MetricsService) Shutdown() error {
	if s.stopWatch != nil {
		s.stopWatch()
	}
	return nil
}

// configuredURLs is the Prometheus URL that applies to each context id that
// has one.
func (s *MetricsService) configuredURLs() map[string]string {
	ids := map[string]bool{}
	cfg := s.appService.Config()
	cfg.Read(func(c *config.Config) {
		for id := range c.Metrics {
			ids[id] = true
		}
		for id := range c.Clusters {
			ids[id] = true
		}
	})
	urls := map[string]string{}
	for id := range ids {
		if url := s.configuredURL(id); url != "" {
			urls[id] = url
		}
	}
	return urls
}

func (s *MetricsService) configuredURL(clusterCtx string) string {
	if m := s.appService.Config().ResolveForCluster(clusterCtx).Metrics; m != nil {
		return m.PrometheusURL
	}
	return ""
}

// applyURLs detects the metric sources again of every connected context whose
// configured Prometheus URL is not the one in before, however it was changed.
func (s *MetricsService) applyURLs(before map[string]string) map[string]string {
	now := s.configuredURLs()
	ids := maps.Clone(before)
	maps.Copy(ids, now)
	for id := range ids {
		if before[id] == now[id] {
			continue
		}
		if _, err := s.appService.ClusterManager().GetConnection(id); err != nil {
			continue // read when it connects
		}
		go func() {
			if _, err := s.RedetectSources(id); err != nil {
				slox.Warn(s.ctx, "applying the Prometheus URL failed", "context", id, "error", err)
			}
		}()
	}
	return now
}

func (s *MetricsService) GetCapabilities(clusterCtx string) metrics.MetricsCapability {
	return s.appService.ClusterManager().GetMetricsCapability(clusterCtx)
}

// GetResourceMetrics is the usage of an object, from Prometheus over the last
// minutes, or as it is now from metrics-server.
func (s *MetricsService) GetResourceMetrics(ctx context.Context, clusterCtx, gvr, namespace, name string, rangeMinutes int) (*metrics.MetricsResponse, error) {
	cap := s.GetCapabilities(clusterCtx)
	if !cap.HasPrometheus && !cap.HasMetricsServer {
		return nil, s.noSource(clusterCtx)
	}
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	vars := queryVars(ctx, conn, gvr, namespace, name)

	var fromPrometheus *metrics.MetricsResponse
	var promErr error
	if cap.HasPrometheus {
		if rangeMinutes > 0 {
			fromPrometheus, promErr = s.queryPrometheusRange(ctx, clusterCtx, gvr, vars, rangeMinutes)
		} else {
			fromPrometheus, promErr = s.queryPrometheusInstant(ctx, clusterCtx, gvr, vars)
		}
		// A query that matches nothing succeeds: usually the built-in PromQL's
		// labels don't line up with how this cluster scrapes.
		if !cap.HasMetricsServer || fromPrometheus.HasData() {
			return fromPrometheus, promErr
		}
		slox.Debug(ctx, "no samples from prometheus, falling back to metrics-server", "gvr", gvr, "namespace", namespace, "name", name, "error", promErr)
	}

	resp, err := s.presentUsage(ctx, clusterCtx, gvr, namespace, name, vars)
	if err != nil {
		// Neither source knows a pod that has ended or not started yet. One of
		// them said so without failing.
		if fromPrometheus != nil {
			slox.Debug(ctx, "metrics-server has no samples either", "gvr", gvr, "namespace", namespace, "name", name, "error", err)
			return fromPrometheus, nil
		}
		return nil, err
	}
	// Add pod spec threshold fallback for metrics-server-only clusters
	if rangeMinutes <= 0 {
		rangeMinutes = 15
	}
	end := time.Now()
	start := end.Add(-time.Duration(rangeMinutes) * time.Minute)
	if thresholds, terr := s.collectThresholds(ctx, clusterCtx, cap, gvr, namespace, name, start, end); terr == nil {
		resp.Thresholds = thresholds
	}
	return resp, nil
}

// presentUsage is the usage of an object from metrics-server.
func (s *MetricsService) presentUsage(ctx context.Context, clusterCtx, gvr, namespace, name string, vars map[string]string) (*metrics.MetricsResponse, error) {
	provider, err := s.getMetricsServerProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	if vars["pods"] != "" {
		return provider.QueryWorkloadMetrics(ctx, vars)
	}
	return provider.QueryInstant(ctx, gvr, namespace, name)
}

func (s *MetricsService) noSource(clusterCtx string) error {
	return fmt.Errorf("no metrics source available for %q", s.appService.ClusterManager().DisplayName(clusterCtx))
}

// queryVars are the variables of the built-in queries for an object. What the
// cluster does not let us read is guessed from the name.
func queryVars(ctx context.Context, conn *cluster.Connection, gvr, namespace, name string) map[string]string {
	switch gvr {
	case "core.v1.nodes":
		node, err := conn.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			slox.Debug(ctx, "reading the node's addresses failed", "node", name, "error", err)
			return metrics.NodeVars(name, nil)
		}
		return metrics.NodeVars(name, nodeHosts(node))
	case "apps.v1.deployments":
		sets, err := replicaSetsOf(ctx, conn, namespace, name)
		if err != nil {
			slox.Debug(ctx, "listing the deployment's ReplicaSets failed", "namespace", namespace, "name", name, "error", err)
		}
		return metrics.WorkloadVars(gvr, namespace, name, sets)
	case "apps.v1.statefulsets", "apps.v1.daemonsets":
		return metrics.WorkloadVars(gvr, namespace, name, nil)
	}
	return metrics.PodVars(namespace, name)
}

func nodeHosts(node *corev1.Node) []string {
	hosts := make([]string, 0, len(node.Status.Addresses))
	for _, a := range node.Status.Addresses {
		hosts = append(hosts, a.Address)
	}
	return hosts
}

// replicaSetsOf names the ReplicaSets of a Deployment, the scaled-down ones
// of old revisions too: their pods are in the chart's past.
func replicaSetsOf(ctx context.Context, conn *cluster.Connection, namespace, name string) ([]string, error) {
	dep, err := conn.Clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	list, err := conn.Clientset.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(dep.Spec.Selector)})
	if err != nil {
		return nil, err
	}
	var names []string
	for i := range list.Items {
		if metav1.IsControlledBy(&list.Items[i], dep) {
			names = append(names, list.Items[i].Name)
		}
	}
	return names, nil
}

func (s *MetricsService) GetNamespaceMetrics(clusterCtx, namespace string, rangeMinutes int) (*metrics.MetricsResponse, error) {
	cap := s.GetCapabilities(clusterCtx)
	if rangeMinutes <= 0 || !cap.HasPrometheus {
		return s.namespaceFromMetricsServer(clusterCtx, namespace)
	}
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	resp, err := s.queryPrometheusRange(conn.Context(), clusterCtx, "namespace", metrics.PodVars(namespace, ""), rangeMinutes)
	if !cap.HasMetricsServer || resp.HasData() {
		return resp, err
	}
	slox.Debug(s.ctx, "no namespace samples from prometheus, falling back to metrics-server", "namespace", namespace, "error", err)
	return s.namespaceFromMetricsServer(clusterCtx, namespace)
}

func (s *MetricsService) namespaceFromMetricsServer(clusterCtx, namespace string) (*metrics.MetricsResponse, error) {
	provider, err := s.getMetricsServerProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	return provider.QueryNamespaceMetrics(s.ctx, namespace)
}

// maxListed is how many resources a list's metrics cover.
const maxListed = 200

// GetListMetrics is the recent usage of each pod of a namespace, or of all of
// them ("", metrics.PodKey has the keys), or of each node.
func (s *MetricsService) GetListMetrics(clusterCtx, gvr, namespace string) (map[string][]metrics.MetricResult, error) {
	if _, ok := metrics.BuiltinQueries["sparkline:"+gvr]; !ok {
		return map[string][]metrics.MetricResult{}, nil
	}

	cap := s.GetCapabilities(clusterCtx)
	if !cap.HasPrometheus && !cap.HasMetricsServer {
		return nil, s.noSource(clusterCtx)
	}

	if cap.HasPrometheus {
		result, err := s.listFromPrometheus(clusterCtx, gvr, namespace)
		if len(result) > 0 || errors.Is(err, metrics.ErrTooManyResources) {
			return result, err
		}
		if err != nil {
			slox.Warn(s.ctx, "prometheus sparkline query failed", "error", err)
		}
		if !cap.HasMetricsServer {
			return result, err
		}
	}

	provider, err := s.getMetricsServerProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	switch gvr {
	case "core.v1.pods":
		return provider.ListPodMetrics(s.ctx, namespace)
	case "core.v1.nodes":
		return provider.ListNodeMetrics(s.ctx)
	}
	return nil, fmt.Errorf("unsupported GVR for metrics-server sparklines: %s", gvr)
}

// GetRowMetrics is GetListMetrics for some of the rows of a list of pods or
// nodes, by "namespace/name" or the name of a node. Prometheus is asked about
// these pods alone; from metrics-server come all of their namespace, or of the
// cluster if they are of several, so there may be too many of them.
func (s *MetricsService) GetRowMetrics(ctx context.Context, clusterCtx, gvr string, rows []types.NamespacedName) (map[string][]metrics.MetricResult, error) {
	pods := gvr == "core.v1.pods"
	if len(rows) == 0 || (!pods && gvr != "core.v1.nodes") {
		return nil, nil
	}
	cap := s.GetCapabilities(clusterCtx)
	if !cap.HasPrometheus && !cap.HasMetricsServer {
		return nil, s.noSource(clusterCtx)
	}
	if cap.HasPrometheus {
		var result map[string][]metrics.MetricResult
		var err error
		if pods {
			result, err = s.lastMinutes(ctx, clusterCtx, gvr, "", "rows:"+gvr, metrics.RowVars(rows))
		} else {
			result, err = notTooMany(s.lastMinutes(ctx, clusterCtx, gvr, "", "sparkline:"+gvr, nil))
		}
		if len(result) > 0 || errors.Is(err, metrics.ErrTooManyResources) || !cap.HasMetricsServer {
			return result, err
		}
	}
	provider, err := s.getMetricsServerProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	if !pods {
		return provider.ListNodeMetrics(ctx)
	}
	namespace := rows[0].Namespace
	if slices.ContainsFunc(rows, func(r types.NamespacedName) bool { return r.Namespace != namespace }) {
		return provider.ListPodMetrics(ctx, "")
	}
	found, err := provider.ListPodMetrics(ctx, namespace)
	result := make(map[string][]metrics.MetricResult, len(found))
	for name, m := range found {
		result[metrics.PodKey("", namespace, name)] = m
	}
	return result, err
}

func (s *MetricsService) listFromPrometheus(clusterCtx, gvr, namespace string) (map[string][]metrics.MetricResult, error) {
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	provider, err := s.getPrometheusProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	ctx := conn.Context()
	vars := metrics.PodVars(namespace, "")

	// The range of every pod of a large cluster is not asked for only to be
	// refused.
	if gvr == "core.v1.pods" {
		count, err := provider.RawQueryInstant(ctx, metrics.SubstituteVars(metrics.PodCountQuery, vars))
		if err != nil {
			return nil, err
		}
		if len(count) > 0 && count[0].Points[0].Value > maxListed {
			return nil, metrics.ErrTooManyResources
		}
	}
	return notTooMany(s.lastMinutes(ctx, clusterCtx, gvr, namespace, "sparkline:"+gvr, vars))
}

// lastMinutes is what a query about each pod or node says of the last five.
func (s *MetricsService) lastMinutes(ctx context.Context, clusterCtx, gvr, namespace, query string, vars map[string]string) (map[string][]metrics.MetricResult, error) {
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	provider, err := s.getPrometheusProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	end := time.Now()
	found, err := provider.QueryBuiltinRange(ctx, query, vars, end.Add(-5*time.Minute), end, 15*time.Second)
	if err != nil {
		return nil, err
	}

	keyOf := func(labels map[string]string) string {
		if labels["pod"] == "" {
			return ""
		}
		return metrics.PodKey(namespace, labels["namespace"], labels["pod"])
	}
	if gvr == "core.v1.nodes" {
		hosts, err := nodesByHost(ctx, conn, found)
		if err != nil {
			return nil, err
		}
		keyOf = func(labels map[string]string) string { return metrics.NodeOf(labels, hosts) }
	}

	result := make(map[string][]metrics.MetricResult)
	for _, m := range found {
		seen := map[string]bool{}
		for _, ts := range m.Series {
			key := keyOf(ts.Labels)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			result[key] = append(result[key], metrics.MetricResult{Name: m.Name, Unit: m.Unit, Series: []metrics.TimeSeries{ts}})
		}
	}
	return result, nil
}

func notTooMany(result map[string][]metrics.MetricResult, err error) (map[string][]metrics.MetricResult, error) {
	if len(result) > maxListed {
		return nil, metrics.ErrTooManyResources
	}
	return result, err
}

// nodesByHost maps the names and addresses of the cluster's nodes to their
// names, when a series needs it to tell its node.
func nodesByHost(ctx context.Context, conn *cluster.Connection, found []metrics.MetricResult) (map[string]string, error) {
	named, unnamed := map[string]bool{}, map[string]bool{}
	for _, m := range found {
		for _, ts := range m.Series {
			if node := ts.Labels["node"]; node != "" {
				named[node] = true
			} else {
				unnamed[ts.Labels["instance"]] = true
			}
		}
	}
	if len(named)+len(unnamed) > maxListed {
		return nil, metrics.ErrTooManyResources
	}
	hosts := map[string]string{}
	if len(unnamed) == 0 {
		return hosts, nil
	}
	list, err := conn.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing nodes: %w", err)
	}
	for i := range list.Items {
		node := &list.Items[i]
		hosts[node.Name] = node.Name
		for _, h := range nodeHosts(node) {
			hosts[h] = node.Name
		}
	}
	return hosts, nil
}

func (s *MetricsService) GetPluginMetrics(ctx context.Context, clusterCtx, gvr, namespace, name string, rangeMinutes int) (map[string][]metrics.MetricResult, error) {
	if s.pluginSvc == nil {
		return map[string][]metrics.MetricResult{}, nil
	}

	queries := s.pluginSvc.GetPluginMetricQueries(gvr)
	if len(queries) == 0 {
		return map[string][]metrics.MetricResult{}, nil
	}

	cap := s.GetCapabilities(clusterCtx)
	if !cap.HasPrometheus {
		return map[string][]metrics.MetricResult{}, nil
	}

	provider, err := s.getPrometheusProvider(clusterCtx)
	if err != nil {
		return map[string][]metrics.MetricResult{}, nil
	}

	vars := map[string]string{
		"namespace": namespace,
		"name":      name,
	}

	end := time.Now()
	start := end.Add(-time.Duration(rangeMinutes) * time.Minute)
	if rangeMinutes <= 0 {
		start = end.Add(-15 * time.Minute)
	}
	step := metrics.StepForRange(rangeMinutes)

	results := make(map[string][]metrics.MetricResult)
	for _, q := range queries {
		promQL := metrics.SubstituteVars(q.Query, vars)
		series, qerr := provider.QueryRange(ctx, promQL, start, end, step)
		if qerr != nil {
			slox.Warn(ctx, "plugin metric query failed", "plugin", q.PluginName, "query", q.Name, "error", qerr)
			continue
		}
		results[q.PluginName] = append(results[q.PluginName], metrics.MetricResult{
			Name:   q.Name,
			Unit:   q.Unit,
			Series: series,
		})
	}

	return results, nil
}

func (s *MetricsService) SetPrometheusEndpoint(clusterCtx, url string) error {
	cfg := s.appService.Config()
	if err := s.appService.writeState(clusterCtx, func(key string) error {
		return cfg.Update(func(c *config.Config) {
			// The settings page's entry, when there is one, wins over this.
			if cp := c.Clusters[key]; cp != nil && cp.Metrics != nil {
				cp = cp.Clone()
				cp.Metrics.PrometheusURL = url
				c.Clusters[key] = cp
			}
			if c.Metrics == nil {
				c.Metrics = make(map[string]*config.MetricsConfig)
			}
			if c.Metrics[key] == nil {
				c.Metrics[key] = &config.MetricsConfig{}
			}
			c.Metrics[key].PrometheusURL = url
		})
	}); err != nil {
		return fmt.Errorf("saving prometheus endpoint: %w", err)
	}

	_, err := s.RedetectSources(clusterCtx)
	return err
}

// RedetectSources detects the context's metric sources again, with the
// Prometheus URL configured now. A later call for the context replaces one
// that still runs, which then returns what is known so far.
func (s *MetricsService) RedetectSources(clusterCtx string) (*metrics.MetricsCapability, error) {
	mgr := s.appService.ClusterManager()
	conn, err := mgr.GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	ctx, cancel := context.WithCancel(cluster.FailFast(conn.Context()))
	defer cancel()
	this := &detection{cancel: cancel}
	s.mu.Lock()
	if running := s.detections[clusterCtx]; running != nil {
		running.cancel()
	}
	if s.detections == nil {
		s.detections = map[string]*detection{}
	}
	s.detections[clusterCtx] = this
	s.mu.Unlock()

	cap := metrics.Detect(ctx, conn.Clientset, conn.Discovery, conn.Dynamic, conn.Config, s.configuredURL(clusterCtx))

	s.mu.Lock()
	latest := s.detections[clusterCtx] == this
	if latest {
		delete(s.detections, clusterCtx)
	}
	// Detected while the cluster went away, it found nothing out.
	latest = latest && ctx.Err() == nil && conn.Usable() == nil
	if latest {
		mgr.SetMetricsCapability(clusterCtx, cap)
	}
	s.mu.Unlock()
	if !latest {
		known := mgr.GetMetricsCapability(clusterCtx)
		return &known, nil
	}
	s.appService.emitContext(clusterCtx, "metrics:", ":capabilities", cap)
	return &cap, nil
}

func (s *MetricsService) queryPrometheusInstant(ctx context.Context, clusterCtx, gvr string, vars map[string]string) (*metrics.MetricsResponse, error) {
	provider, err := s.getPrometheusProvider(clusterCtx)
	if err != nil {
		return nil, err
	}
	results, err := provider.QueryBuiltinInstant(ctx, gvr, vars)
	if err != nil {
		return nil, err
	}
	return &metrics.MetricsResponse{Source: metrics.SourcePrometheus, Metrics: results}, nil
}

func (s *MetricsService) queryPrometheusRange(ctx context.Context, clusterCtx, gvr string, vars map[string]string, rangeMinutes int) (*metrics.MetricsResponse, error) {
	provider, err := s.getPrometheusProvider(clusterCtx)
	if err != nil {
		return nil, err
	}

	end := time.Now()
	start := end.Add(-time.Duration(rangeMinutes) * time.Minute)
	results, err := provider.QueryBuiltinRange(ctx, gvr, vars, start, end, metrics.StepForRange(rangeMinutes))
	if err != nil {
		return nil, err
	}

	cap := s.GetCapabilities(clusterCtx)
	namespace, name := vars["namespace"], vars["name"]
	thresholds, terr := s.collectThresholds(ctx, clusterCtx, cap, gvr, namespace, name, start, end)
	if terr != nil {
		slox.Warn(ctx, "collectThresholds failed", "error", terr)
	}
	annotations, aerr := s.collectAnnotations(ctx, clusterCtx, cap, namespace, name, start, end)
	if aerr != nil {
		slox.Warn(ctx, "collectAnnotations failed", "error", aerr)
	}
	return &metrics.MetricsResponse{Source: metrics.SourcePrometheus, Metrics: results, Thresholds: thresholds, Annotations: annotations}, nil
}

// collectThresholds returns request/limit overlay lines for the given resource.
// Uses Prometheus/KSM for time-varying data when available; falls back to pod spec constants.
func (s *MetricsService) collectThresholds(ctx context.Context, clusterCtx string, cap metrics.MetricsCapability, gvr, namespace, name string, start, end time.Time) ([]metrics.ThresholdLine, error) {
	thresholdKey := gvr + ":thresholds"
	queries, ok := metrics.BuiltinQueries[thresholdKey]
	if !ok {
		return nil, nil
	}

	if cap.HasKSM {
		provider, err := s.getPrometheusProvider(clusterCtx)
		if err != nil {
			return nil, err
		}

		vars := map[string]string{"namespace": namespace, "name": name}
		step := metrics.StepForRange(int(end.Sub(start).Minutes()))
		var lines []metrics.ThresholdLine

		for _, mq := range queries {
			promQL := metrics.SubstituteVars(mq.Query, vars)
			series, err := provider.QueryRange(ctx, promQL, start, end, step)
			if err != nil {
				slox.Warn(ctx, "threshold query failed", "query", mq.Name, "error", err)
				continue
			}
			for _, ts := range series {
				container := ts.Labels["container"]
				label := mq.Name
				if container != "" {
					label = mq.Name + ":" + container
				}
				lines = append(lines, metrics.ThresholdLine{Label: label, Series: ts.Points})
			}
		}
		return lines, nil
	}

	// Pod spec fallback — constant lines
	if gvr != "core.v1.pods" {
		return nil, nil
	}

	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	pod, err := conn.Clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting pod for threshold fallback: %w", err)
	}

	startTs := start.Unix()
	endTs := end.Unix()

	var lines []metrics.ThresholdLine
	for _, c := range pod.Spec.Containers {
		type resourceSpec struct {
			queryName string
			qty       *corev1.ResourceList
		}
		for _, resource := range []struct {
			queryName string
			resName   corev1.ResourceName
			list      corev1.ResourceList
		}{
			{"CPU Request", corev1.ResourceCPU, c.Resources.Requests},
			{"CPU Limit", corev1.ResourceCPU, c.Resources.Limits},
			{"Memory Request", corev1.ResourceMemory, c.Resources.Requests},
			{"Memory Limit", corev1.ResourceMemory, c.Resources.Limits},
		} {
			qty, ok := resource.list[resource.resName]
			if !ok {
				continue
			}
			val := qty.AsApproximateFloat64()
			lines = append(lines, metrics.ThresholdLine{
				Label: resource.queryName + ":" + c.Name,
				Series: []metrics.TimeSeriesPoint{
					{Timestamp: startTs, Value: val},
					{Timestamp: endTs, Value: val},
				},
			})
		}
	}
	return lines, nil
}

// collectAnnotations gathers OOMKill, CPU throttle, and warning event markers.
func (s *MetricsService) collectAnnotations(ctx context.Context, clusterCtx string, cap metrics.MetricsCapability, namespace, name string, start, end time.Time) ([]metrics.Annotation, error) {
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	var annotations []metrics.Annotation

	// OOMKill — from pod status
	pod, err := conn.Clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		for _, cs := range pod.Status.ContainerStatuses {
			term := cs.LastTerminationState.Terminated
			if term == nil || term.Reason != "OOMKilled" {
				continue
			}
			ts := term.FinishedAt.Time
			if !ts.IsZero() && ts.After(start) && ts.Before(end) {
				annotations = append(annotations, metrics.Annotation{
					Timestamp: ts.Unix(),
					Label:     "OOMKilled",
					Severity:  "error",
				})
			}
		}
	}

	// CPU throttling — Prometheus only, silently skip if unavailable
	if cap.HasPrometheus {
		provider, perr := s.getPrometheusProvider(clusterCtx)
		if perr == nil {
			throttleQuery := metrics.SubstituteVars(metrics.ThrottledQuery, metrics.PodVars(namespace, name))
			step := metrics.StepForRange(int(end.Sub(start).Minutes()))
			series, qerr := provider.QueryRange(ctx, throttleQuery, start, end, step)
			if qerr == nil {
				for _, ts := range series {
					for _, pt := range ts.Points {
						annotations = append(annotations, metrics.Annotation{
							Timestamp: pt.Timestamp,
							Label:     "CPU Throttled",
							Severity:  "warning",
						})
					}
				}
			}
		}
	}

	// All events (Warning → warning severity, Normal → info severity)
	fieldSelector := fmt.Sprintf("involvedObject.name=%s", name)
	events, eerr := conn.Clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: fieldSelector,
	})
	if eerr == nil {
		for _, ev := range events.Items {
			var ts time.Time
			if !ev.EventTime.IsZero() {
				ts = ev.EventTime.Time
			} else if !ev.LastTimestamp.IsZero() {
				ts = ev.LastTimestamp.Time
			} else {
				ts = ev.FirstTimestamp.Time
			}
			if ts.IsZero() || !ts.After(start) || !ts.Before(end) {
				continue
			}
			severity := "info"
			if ev.Type == "Warning" {
				severity = "warning"
			}
			annotations = append(annotations, metrics.Annotation{
				Timestamp: ts.Unix(),
				Label:     ev.Reason,
				Severity:  severity,
			})
		}
	}

	sort.Slice(annotations, func(i, j int) bool {
		return annotations[i].Timestamp < annotations[j].Timestamp
	})

	return annotations, nil
}

func (s *MetricsService) getPrometheusProvider(clusterCtx string) (*metrics.PrometheusProvider, error) {
	cap := s.GetCapabilities(clusterCtx)
	if !cap.HasPrometheus || cap.PrometheusURL == "" {
		return nil, fmt.Errorf("prometheus not available on %q", s.appService.ClusterManager().DisplayName(clusterCtx))
	}

	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.providers[clusterCtx]
	if held != nil && held.conn == conn && held.url == cap.PrometheusURL {
		return held.PrometheusProvider, nil
	}
	provider, err := metrics.NewPrometheusProvider(cap.PrometheusURL, conn.Config)
	if err != nil {
		return nil, err
	}
	if held != nil && held.forget() {
		held.Close()
	}
	next := &heldProvider{PrometheusProvider: provider, conn: conn, url: cap.PrometheusURL}
	next.forget = context.AfterFunc(conn.Context(), func() {
		s.mu.Lock()
		if s.providers[clusterCtx] == next {
			delete(s.providers, clusterCtx)
		}
		s.mu.Unlock()
		next.Close()
	})
	if s.providers == nil {
		s.providers = map[string]*heldProvider{}
	}
	s.providers[clusterCtx] = next
	return provider, nil
}

func (s *MetricsService) getMetricsServerProvider(clusterCtx string) (*metrics.MetricsServerProvider, error) {
	conn, err := s.appService.ClusterManager().GetConnection(clusterCtx)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	if !s.GetCapabilities(clusterCtx).HasMetricsServer {
		return nil, fmt.Errorf("metrics-server not available on %q", s.appService.ClusterManager().DisplayName(clusterCtx))
	}
	mc, err := metricsClientset.NewForConfig(conn.Config)
	if err != nil {
		return nil, fmt.Errorf("creating metrics client: %w", err)
	}
	return metrics.NewMetricsServerProvider(mc.MetricsV1beta1(), conn.Discovery), nil
}
