package server

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/services"
)

// serviceWrite is a service method that changes a cluster.
type serviceWrite struct {
	// action is what it is called in a refusal.
	action string
	// call runs it as a frontend in the same process does.
	call func(ctx context.Context, d Deps, id string) error
	// later: it writes after it returned, or when a terminal attaches.
	later bool
}

const deploymentGVR = "apps.v1.deployments"

func aDeployment() map[string]any {
	return (&agreeableAPI{}).object("apps/v1", "deployments", "default", "x")
}

func onResource(action string, call func(s *services.ResourceService, id string) error) serviceWrite {
	return serviceWrite{action: action, call: func(ctx context.Context, d Deps, id string) error { return call(d.Resource.For(ctx), id) }}
}

func onHelm(action string, call func(ctx context.Context, s *services.HelmService, id string) error) serviceWrite {
	return serviceWrite{action: action, call: func(ctx context.Context, d Deps, id string) error { return call(ctx, d.Helm, id) }}
}

// serviceWrites are the service methods that change a cluster. Each is refused
// on a read-only cluster by itself (services/readonly.go).
var serviceWrites = map[string]serviceWrite{
	"ResourceService.DeleteResource": onResource("deleting a resource", func(s *services.ResourceService, id string) error {
		return s.DeleteResource(id, deploymentGVR, "default", "x")
	}),
	"ResourceService.ForceDeleteResource": onResource("force-deleting a resource", func(s *services.ResourceService, id string) error {
		return s.ForceDeleteResource(id, deploymentGVR, "default", "x")
	}),
	"ResourceService.CreateResource": onResource("creating a resource", func(s *services.ResourceService, id string) error {
		_, err := s.CreateResource(id, deploymentGVR, "default", aDeployment())
		return err
	}),
	"ResourceService.UpdateResource": onResource("updating a resource", func(s *services.ResourceService, id string) error {
		_, err := s.UpdateResource(id, deploymentGVR, "default", aDeployment())
		return err
	}),
	"ResourceService.UpdateResourceRaw": onResource("saving YAML", func(s *services.ResourceService, id string) error {
		_, err := s.UpdateResourceRaw(id, deploymentGVR, "default", aDeployment())
		return err
	}),
	"ResourceService.ScaleResource": onResource("scaling", func(s *services.ResourceService, id string) error {
		return s.ScaleResource(id, deploymentGVR, "default", "x", 2)
	}),
	"ResourceService.ExpandPVC": onResource("expanding a volume claim", func(s *services.ResourceService, id string) error {
		return s.ExpandPVC(id, "default", "x", "2Gi")
	}),
	"ResourceService.RestartResource": onResource("restarting", func(s *services.ResourceService, id string) error {
		return s.RestartResource(id, deploymentGVR, "default", "x")
	}),
	"ResourceService.PauseRollout": onResource("pausing a rollout", func(s *services.ResourceService, id string) error {
		return s.PauseRollout(id, "default", "x")
	}),
	"ResourceService.ResumeRollout": onResource("resuming a rollout", func(s *services.ResourceService, id string) error {
		return s.ResumeRollout(id, "default", "x")
	}),
	"ResourceService.RollbackToRevision": onResource("rolling back", func(s *services.ResourceService, id string) error {
		return s.RollbackToRevision(id, deploymentGVR, "default", "x", 1)
	}),
	"ResourceService.DeleteJobCascade": onResource("deleting a job", func(s *services.ResourceService, id string) error {
		return s.DeleteJobCascade(id, "default", "x")
	}),
	"ResourceService.DeleteJobOrphan": onResource("deleting a job", func(s *services.ResourceService, id string) error {
		return s.DeleteJobOrphan(id, "default", "x")
	}),
	"ResourceService.TriggerCronJob": onResource("triggering a cron job", func(s *services.ResourceService, id string) error {
		return s.TriggerCronJob(id, "default", "x")
	}),
	"ResourceService.SuspendCronJob": onResource("suspending a cron job", func(s *services.ResourceService, id string) error {
		return s.SuspendCronJob(id, "default", "x")
	}),
	"ResourceService.ResumeCronJob": onResource("resuming a cron job", func(s *services.ResourceService, id string) error {
		return s.ResumeCronJob(id, "default", "x")
	}),
	"ResourceService.ApplyObject": onResource("applying a manifest", func(s *services.ResourceService, id string) error {
		_, err := s.ApplyObject(id, deploymentGVR, aDeployment(), "")
		return err
	}),
	"ResourceService.ApplyManifest": onResource("applying a manifest", func(s *services.ResourceService, id string) error {
		_, err := s.ApplyManifest(id, "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: x, namespace: default}\n")
		return err
	}),
	"ClusterService.CreateNamespace": {action: "creating a namespace", call: func(ctx context.Context, d Deps, id string) error {
		return d.Cluster.For(ctx).CreateNamespace(id, "x")
	}},
	"ClusterService.DeleteNamespace": {action: "deleting a namespace", call: func(ctx context.Context, d Deps, id string) error {
		return d.Cluster.For(ctx).DeleteNamespace(id, "x")
	}},
	"DrainService.StartDrain": {action: "draining a node", later: true, call: func(_ context.Context, d Deps, id string) error {
		return d.Drain.StartDrain(id, "x")
	}},
	"DrainService.CordonNode": {action: "cordoning a node", call: func(ctx context.Context, d Deps, id string) error {
		return d.Drain.CordonNode(ctx, id, "x")
	}},
	"DrainService.UncordonNode": {action: "uncordoning a node", call: func(ctx context.Context, d Deps, id string) error {
		return d.Drain.UncordonNode(ctx, id, "x")
	}},
	"ExecService.OpenShell": {action: "opening a shell", later: true, call: func(ctx context.Context, d Deps, id string) error {
		sh, err := d.Exec.OpenShell(ctx, id, "default", "x", "c", "sh")
		if err == nil {
			sh.Close()
		}
		return err
	}},
	"ExecService.OpenExecSession": {action: "opening a shell", later: true, call: func(_ context.Context, d Deps, id string) error {
		_, err := d.Exec.OpenExecSession(id, "default", "x", "c", "sh")
		return err
	}},
	"HelmService.Rollback": onHelm("rolling back a Helm release", func(ctx context.Context, s *services.HelmService, id string) error {
		return s.Rollback(ctx, id, "default", "x", 1, services.HelmRollbackOpts{Timeout: 5})
	}),
	"HelmService.Uninstall": onHelm("uninstalling a Helm release", func(ctx context.Context, s *services.HelmService, id string) error {
		return s.Uninstall(ctx, id, "default", "x", services.HelmUninstallOpts{Timeout: 5})
	}),
	"HelmService.Test": onHelm("running Helm tests", func(ctx context.Context, s *services.HelmService, id string) error {
		_, err := s.Test(ctx, id, "default", "x", services.HelmTestOpts{Timeout: 5})
		return err
	}),
	"HelmService.ForceDeleteReleaseSecret": onHelm("deleting a Helm release secret", func(ctx context.Context, s *services.HelmService, id string) error {
		return s.ForceDeleteReleaseSecret(ctx, id, "default", "x", 1)
	}),
	"HelmService.CleanupTestPods": onHelm("deleting Helm test pods", func(ctx context.Context, s *services.HelmService, id string) error {
		return s.CleanupTestPods(ctx, id, "default", "x")
	}),
	"VolumeBrowserService.Spawn": {action: "starting a volume browser", call: func(ctx context.Context, d Deps, id string) error {
		_, err := d.VolumeBrowser.For(ctx).Spawn(services.SpawnRequestDTO{ContextName: id, Namespace: "default", PVCName: "in-process"})
		return err
	}},
	"VolumeBrowserService.Replace": {action: "starting a volume browser", call: func(ctx context.Context, d Deps, id string) error {
		_, err := d.VolumeBrowser.For(ctx).Replace(d.VolumeBrowser.ListManaged(id)[0].ID, services.SpawnRequestDTO{ContextName: id, Namespace: "default", PVCName: "replaced"})
		return err
	}},
	"VolumeBrowserService.CleanupOrphans": {action: "deleting orphaned volume browser pods", call: func(ctx context.Context, d Deps, id string) error {
		return d.VolumeBrowser.For(ctx).CleanupOrphans(id, []string{"/x"})
	}},
	"Bulk.Run": {action: "deleting", call: func(ctx context.Context, d Deps, id string) error {
		_, err := services.NewBulkForApp(d.App).Run(ctx, services.BulkDelete, services.BulkRequest{
			Context: id, GVR: deploymentGVR, Targets: []services.BulkTarget{{UID: "deployments-uid", Namespace: "default", Name: "x"}}})
		return err
	}},
}

// The other service methods, by service. exempt ones write, or start what does,
// and are not refused as a whole on a read-only cluster (services/readonly.go
// says why). reads ask the cluster and change nothing. local ones ask it
// nothing for the caller, or are the plumbing of a service: klados's settings
// and state, connections, wiring.
var (
	exemptMethods = map[string]string{
		"PluginService":        "InvokeCommand RunAction PreviewAction",
		"PortForwardService":   "StartForward ConnectSavedForward SavePortForward SetPortForwardEnabled",
		"VolumeBrowserService": "Stop Shutdown",
	}
	readMethods = map[string]string{
		"Bulk":           "Dependents",
		"AppService":     "GetClusterHealth",
		"DrainService":   "Plan",
		"ClusterService": "ListNamespaces GetClusterInfo",
		"HelmService": "GetValues GetManifest GetHistory GetNotes GetHooks GetOwnedResources DiffRevisions GetReleasePermissions " +
			"OnClusterConnected",
		"LogService":     "StartLogStream",
		"MetricsService": "GetResourceMetrics GetNamespaceMetrics GetListMetrics GetRowMetrics GetPluginMetrics AskMetrics RedetectSources",
		"PluginService":  "OpenObjectStream RevealSecret",
		"ResourceService": "ListResources ListResourcesWithVersion GetResource GetResourceRaw ListAPIResources GetRolloutHistory " +
			"GetTemplates GetAllTemplateGVRs TryApply TryManifest TryCreate",
		"SchemaService": "GetSchema",
		// Both delete orphans when the settings say so, through CleanupOrphans.
		"VolumeBrowserService": "ScanOrphans TriggerOrphanScan OnClusterConnected",
	}
	localMethods = map[string]string{
		"AppService": "Startup Shutdown Second Serve Admit ContextID StateContextID ReadOnly CheckWritable ForceReadOnly DisablePortForwarding ForwardOnlyWhenAsked ImportInto Imported Emit On Ctx " +
			"Config ClusterManager LogStreamer ExecManager PortForwardManager VolumeBrowserManager PluginService SetPluginService " +
			"SetVolumeBrowserService GetSession SaveUIState LogFrontend SetReadOnly SetLastActiveContext " +
			"ApplyParked DiscardParked PreviewParked",
		"ClusterService": "Startup Shutdown For SetVolumeBrowserService SetHelmService ListContexts Connect Disconnect Activate Deactivate " +
			"SwitchNamespace GetActiveNamespace GetStatus AddKubeconfigPath ImportKubeconfigContent RemoveKubeconfigPath ListKubeconfigIssues " +
			"ApplyParkedState DiscardParkedState PreviewParkedState",
		"ConfigService": "Startup Shutdown SetAppService GetTheme SetTheme GetTerminalWebGL SetTerminalWebGL GetInsecureSkipTLSVerify " +
			"SetInsecureSkipTLSVerify GetColumnPrefs SetColumnPrefs DeleteColumnPrefs GetCompactRows SetCompactRows SetRealtimeLoading GetConfig " +
			"GetResolvedPrefs SetAccentColor SetContainerStateColors SetFontSize SetStartupBehavior SetKeybinding ResetKeybindings GetClusterPrefs " +
			"SetClusterPrefs UpdateClusterSettings DeleteClusterPrefs GetSavedFilters SetSavedFilters SetVolumeBrowser SetClusterSavedFilters",
		"DrainService":   "Startup Shutdown OnChange OnReport Report CancelDrain IsActive ListActive",
		"ExecService":    "Startup Shutdown CloseExecSession",
		"HelmService":    "Startup Shutdown Backend HasReleases",
		"LogService":     "Startup Shutdown StopLogStream",
		"MetricsService": "Startup Shutdown SetPluginService GetCapabilities SetPrometheusEndpoint",
		"PluginService": "Startup Shutdown ActivePlugin WarnPlugin Disable Enrichment Functions SetRealtime MergeDescriptor ReloadPlugin ReloadPluginManual EnablePlugin DisablePlugin " +
			"UninstallPlugin InstallPlugin InstallPluginWith ReviewPlugin AgreeToPlugin DeclinePlugin TrustPluginComponents DevelopPlugin UseKladosColumns ComponentsDir EmitClusterEvent SaveRegistryCredentials AddInsecureRegistry GetPluginStorageKey " +
			"SetPluginStorageKey DeletePluginStorageKey ListPluginStorageKeys ListPlugins DescribePlugins GetPluginDescriptors GetPluginSidebarEntries " +
			"GetPluginDetailTabs GetPluginCommands SetActionPanels SetDrain SetHelm RecentActions Operations CancelOperation PanelText GetPluginOverviewFields GetPluginListColumns GetPluginContextMenuItems GetPluginHeaderWidgets " +
			"GetPluginStatusBarWidgets GetPluginMetricQueries GetPluginSettings SetPluginSettings GetPluginSettingsSchema ShownSettings PluginSettingsForUser",
		"PortForwardService":   "Startup Shutdown StopForward ListForwards RemoveSavedPortForward ListSavedPortForwards",
		"ResourceService":      "Startup Shutdown For GetDescriptors Registry EnricherRegistry Engine TemplateRegistry",
		"SchemaService":        "Startup Shutdown For",
		"VolumeBrowserService": "Startup For AttachTab ListManaged",
	}
)

// serviceMethods are the exported methods of the exported types of
// internal/services, as Type.Method, without the errors'.
func serviceMethods(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("../services/*.go")
	testza.AssertNoError(t, err)
	methods := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		testza.AssertNoError(t, err)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !fn.Name.IsExported() {
				continue
			}
			recv := fn.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if typ, ok := recv.(*ast.Ident); ok && typ.IsExported() && fn.Name.Name != "Error" && !strings.HasSuffix(typ.Name, "Error") {
				methods[typ.Name+"."+fn.Name.Name] = true
			}
		}
	}
	return methods
}

// Every exported service method is a write, which refuses by itself on a
// read-only cluster, exempt from that, a read, or local. A new one fails this
// test until it is put in one of the tables above.
func TestServiceMethods_EveryOneIsClassified(t *testing.T) {
	classified := map[string][]string{}
	for method := range serviceWrites {
		classified[method] = append(classified[method], "write")
	}
	for class, table := range map[string]map[string]string{"exempt": exemptMethods, "read": readMethods, "local": localMethods} {
		for service, names := range table {
			for _, name := range strings.Fields(names) {
				classified[service+"."+name] = append(classified[service+"."+name], class)
			}
		}
	}
	methods := serviceMethods(t)
	testza.AssertTrue(t, len(methods) > 170, "every method: %d", len(methods))
	for method := range methods {
		testza.AssertLen(t, classified[method], 1, method+" must be classified, once")
	}
	for method := range classified {
		testza.AssertTrue(t, methods[method], "%s is classified but not there", method)
	}

	// The RPC of a write has the name of its service method.
	served := map[string]bool{}
	for method := range serviceWrites {
		if !slices.Contains([]string{"Bulk.Run", "ExecService.OpenShell", "ResourceService.ApplyObject"}, method) { // no RPCs // POST /bulk/{op}
			served[procedureOf(method)] = true
		}
	}
	testza.AssertEqual(t, clusterWrites, served)
}

func procedureOf(method string) string {
	return "/klados.v1." + strings.Replace(method, ".", "/", 1)
}

// Every write reaches the cluster while it is writable, and none does once it
// is read-only, whether the cluster's own settings say so or the global one:
// it is refused with one error, asked for in process or by RPC.
func TestReadOnly_EveryServiceWriteIsRefusedOnBothPaths(t *testing.T) {
	a := newAgreeable(t)
	ctx := context.Background()
	_, err := a.srv.deps.VolumeBrowser.Spawn(services.SpawnRequestDTO{ContextName: a.id, Namespace: "default", PVCName: "to-replace"})
	testza.AssertNoError(t, err)
	for _, method := range slices.Sorted(maps.Keys(serviceWrites)) {
		w := serviceWrites[method]
		a.api.forget()
		err := w.call(ctx, a.srv.deps, a.id)
		testza.AssertTrue(t, w.later || len(a.api.writes()) > 0, "%s wrote nothing: %v", method, err)
	}
	drainEnds(t, a)
	a.fields["id"] = func() any { return a.srv.deps.VolumeBrowser.ListManaged(a.id)[0].ID }

	for setting, set := range map[string]func(on bool) error{
		"the cluster's own": func(on bool) error {
			patch := config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true}}
			if on {
				patch.ReadOnly.Value = &on
			}
			return a.srv.deps.Config.UpdateClusterSettings(a.id, patch)
		},
		"the global one": func(on bool) error {
			return a.srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = on })
		},
	} {
		testza.AssertNoError(t, set(true))
		for _, method := range slices.Sorted(maps.Keys(serviceWrites)) {
			t.Run(setting+"/"+method, func(t *testing.T) {
				a.api.forget()
				w := serviceWrites[method]
				err := w.call(ctx, a.srv.deps, a.id)
				refused, ok := err.(*services.ReadOnlyError)
				testza.AssertTrue(t, ok, "want a plain ReadOnlyError, got %v", err)
				if ok {
					testza.AssertEqual(t, w.action+` refused: cluster "prod" is read-only`, refused.Error())
				}
				if !slices.Contains([]string{"Bulk.Run", "ExecService.OpenShell", "ResourceService.ApplyObject"}, method) { // no RPCs
					_, err = a.run(t, procedureOf(method))
					assertReadOnlyRefusal(t, err, w.action, "prod")
				}
				testza.AssertLen(t, a.api.writes(), 0, "the API server got a write")
			})
		}
		testza.AssertNoError(t, set(false))
	}
}

// drainEnds waits for the drain that a call left behind.
func drainEnds(t *testing.T, a *agreeable) {
	t.Helper()
	testza.AssertNoError(t, waitFor(10*time.Second, func() bool {
		r, known := a.srv.deps.Drain.Report(a.id, "x")
		return known && !r.Active
	}), "the drain ends")
}

// Read-only turned on while an operation of several writes runs stops it
// before its next one, and the user reads the refusal.
func TestReadOnly_TurnedOnMidwayStopsTheOperation(t *testing.T) {
	const refusal = ` refused: cluster "prod" is read-only`
	turnOnAfterTheFirstWrite := func(t *testing.T) *agreeable {
		a := newAgreeable(t)
		a.api.onWrite = func(*http.Request) {
			_ = a.srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = true })
		}
		return a
	}

	t.Run("a manifest of several objects", func(t *testing.T) {
		a := turnOnAfterTheFirstWrite(t)
		results, err := a.srv.deps.Resource.ApplyManifest(a.id, `
{apiVersion: v1, kind: ConfigMap, metadata: {name: one, namespace: default}}
---
{apiVersion: v1, kind: ConfigMap, metadata: {name: two, namespace: default}}
---
{apiVersion: v1, kind: ConfigMap, metadata: {name: three, namespace: default}}
`)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, a.api.writes(), 1)
		testza.AssertLen(t, results.Objects, 3)
		testza.AssertEqual(t, "", results.Objects[0].Error)
		testza.AssertEqual(t, "applying a manifest"+refusal, results.Objects[1].Error)
		testza.AssertEqual(t, "applying a manifest"+refusal, results.Objects[2].Error)
	})

	t.Run("a clean-up of orphans", func(t *testing.T) {
		a := turnOnAfterTheFirstWrite(t)
		err := a.srv.deps.VolumeBrowser.CleanupOrphans(a.id, []string{"/x", "/y"})
		testza.AssertLen(t, a.api.writes(), 1)
		testza.AssertEqual(t, "deleting orphaned volume browser pods"+refusal, fmt.Sprint(err))
	})

	// A Helm action is one step for the user, and half of one is worse than
	// all of it.
	t.Run("a Helm action goes on", func(t *testing.T) {
		a := turnOnAfterTheFirstWrite(t)
		err := a.srv.deps.Helm.Rollback(context.Background(), a.id, "default", "x", 1, services.HelmRollbackOpts{Timeout: 5})
		testza.AssertNoError(t, err)
		testza.AssertTrue(t, len(a.api.writes()) > 1, "%v", a.api.writes())
		err = a.srv.deps.Helm.Rollback(context.Background(), a.id, "default", "x", 1, services.HelmRollbackOpts{Timeout: 5})
		testza.AssertTrue(t, errors.Is(err, services.ErrReadOnly), "the next one: %v", err)
	})
}

// quietConn is a terminal in which nobody types until done.
type quietConn struct{ done <-chan struct{} }

func (c quietConn) ReadMessage() (int, []byte, error) {
	<-c.done
	return 0, nil, errors.New("closed")
}
func (quietConn) WriteMessage(int, []byte) error   { return nil }
func (quietConn) SetWriteDeadline(time.Time) error { return nil }

// What writes without being a request reaches the cluster all the same: a
// shell once its terminal attached, and what is exempt from read-only, on a
// read-only cluster (services/readonly.go).
func TestReadOnly_ExemptWritesReachTheCluster(t *testing.T) {
	a := newAgreeable(t)
	d := a.srv.deps
	arrives := func(what string) {
		t.Helper()
		testza.AssertNoError(t, waitFor(30*time.Second, func() bool { return slices.Contains(a.api.writes(), what) }), "%s: %v", what, a.api.writes())
	}
	inProcess, err := d.Exec.OpenShell(t.Context(), a.id, "default", "x", "c", "sh")
	testza.AssertNoError(t, err)
	arrives("POST /api/v1/namespaces/default/pods/x/exec")
	inProcess.Close()
	a.api.forget()

	shell, err := d.Exec.OpenExecSession(a.id, "default", "x", "c", "sh")
	testza.AssertNoError(t, err)
	done := make(chan struct{})
	attached := make(chan struct{})
	go func() {
		defer close(attached)
		d.App.ExecManager().HandleConn(shell, quietConn{done})
	}()
	arrives("POST /api/v1/namespaces/default/pods/x/exec")
	close(done)
	<-attached
	browser, err := d.VolumeBrowser.Spawn(services.SpawnRequestDTO{ContextName: a.id, Namespace: "default", PVCName: "data"})
	testza.AssertNoError(t, err)

	testza.AssertNoError(t, d.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	_, err = d.PortForward.StartForward(a.id, "default", portforward.TargetKindPod, "x", "", 0, 80)
	testza.AssertNoError(t, err)
	arrives("POST /api/v1/namespaces/default/pods/x/portforward")
	testza.AssertNoError(t, d.VolumeBrowser.Stop(browser.ID))
	arrives("DELETE /api/v1/namespaces/default/pods/" + browser.PodName)
}
