// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

import type * as cluster from "./github.com/Vilsol/klados/internal/cluster/models";
import type * as config from "./github.com/Vilsol/klados/internal/config/models";
import type * as metrics from "./github.com/Vilsol/klados/internal/metrics/models";
import type * as plugin from "./github.com/Vilsol/klados/internal/plugin/models";
import type * as ui from "./github.com/Vilsol/klados/internal/plugin/ui/models";
import type * as portforward from "./github.com/Vilsol/klados/internal/portforward/models";
import type * as resource from "./github.com/Vilsol/klados/internal/resource/models";
import type * as services from "./github.com/Vilsol/klados/internal/services/models";
import type * as session from "./github.com/Vilsol/klados/internal/session/models";

export interface AppService {
  getSession: {resultJson: session.Snapshot | null};
}

export interface ClusterService {
  addKubeconfigPath: {resultJson: cluster.KubeContext[] | null};
  getClusterInfo: {resultJson: services.ClusterInfo};
  importKubeconfigContent: {resultJson: cluster.KubeContext[] | null};
  listContexts: {resultJson: cluster.KubeContext[] | null};
  listKubeconfigIssues: {resultJson: services.KubeconfigIssues};
  previewParkedState: {resultJson: services.MergeSummary};
  removeKubeconfigPath: {resultJson: cluster.KubeContext[] | null};
}

export interface ConfigService {
  getClusterPrefs: {resultJson: config.ClusterPrefs | null};
  getColumnPrefs: {resultJson: config.GVRColumnPrefs | null};
  getConfig: {resultJson: config.Snapshot | null};
  getResolvedPrefs: {resultJson: config.ResolvedPrefs};
  getSavedFilters: {resultJson: config.SavedFilter[] | null};
  setClusterSavedFilters: {filtersJson: config.SavedFilter[] | null};
  setColumnPrefs: {prefsJson: config.GVRColumnPrefs | null};
  setContainerStateColors: {colorsJson: config.ContainerStateColors | null};
  setRealtimeLoading: {loadingJson: config.LoadingConfig};
  setSavedFilters: {filtersJson: config.SavedFilter[] | null};
  setVolumeBrowser: {configJson: config.VolumeBrowserConfig | null};
  updateClusterSettings: {patchJson: config.ClusterSettingsPatch};
}

export interface MetricsService {
  getCapabilities: {resultJson: metrics.MetricsCapability};
  getListMetrics: {resultJson: Record<string, metrics.MetricResult[] | null> | null};
  getPluginMetrics: {resultJson: Record<string, metrics.MetricResult[] | null> | null};
  getResourceMetrics: {resultJson: metrics.MetricsResponse | null};
}

export interface PluginService {
  agreeToPlugin: {questionJson: services.PluginQuestion | null; installedJson: services.InstalledPlugin | null};
  getPluginCommands: {resultJson: plugin.CommandEntry[] | null};
  getPluginContextMenuItems: {resultJson: plugin.ContextMenuEntry[] | null};
  getPluginDescriptors: {resultJson: resource.Descriptor[] | null};
  getPluginDetailTabs: {resultJson: plugin.DetailTabEntry[] | null};
  getPluginHeaderWidgets: {resultJson: plugin.HeaderWidgetEntry[] | null};
  getPluginListColumns: {resultJson: plugin.ListColumnEntry[] | null};
  getPluginOverviewFields: {resultJson: plugin.OverviewFieldEntry[] | null};
  getPluginSidebarEntries: {resultJson: plugin.SidebarEntry[] | null};
  getPluginStatusBarWidgets: {resultJson: plugin.StatusBarEntry[] | null};
  installPlugin: {questionJson: services.PluginQuestion | null; installedJson: services.InstalledPlugin | null};
  listOperations: {resultJson: services.Operation[] | null};
  listPlugins: {resultJson: plugin.PluginInfo[] | null};
  previewAction: {inputJson: unknown; confirmationJson: services.ActionConfirmation | null; performJson: ui.Perform | null; successJson: ui.Success | null; previewJson: services.ActionPreview | null};
  reviewPlugin: {questionJson: services.PluginQuestion | null; installedJson: services.InstalledPlugin | null};
  runAction: {inputJson: unknown; confirmationJson: services.ActionConfirmation | null; performJson: ui.Perform | null; successJson: ui.Success | null; previewJson: services.ActionPreview | null};
}

export interface PortForwardService {
  connectSavedForward: {resultJson: portforward.ForwardSpec};
  listForwards: {resultJson: portforward.ForwardSpec[] | null};
  listSavedPortForwards: {resultJson: config.SavedPortForward[] | null};
  startForward: {resultJson: portforward.ForwardSpec};
}

export interface ResourceService {
  getDescriptors: {resultJson: resource.Descriptor[] | null};
  getResource: {resultJson: Record<string, unknown> | null};
  getResourceRaw: {resultJson: Record<string, unknown> | null};
  getTemplates: {resultJson: resource.Template[] | null};
  listAPIResources: {resultJson: cluster.APIResource[] | null};
  listResourcesWithVersion: {itemsJson: Record<string, unknown>[] | null};
  updateResourceRaw: {objectJson: Record<string, unknown> | null; resultJson: Record<string, unknown> | null};
}

export interface SchemaService {
  getSchema: {resultJson: Record<string, unknown> | null};
}

export interface VolumeBrowserService {
  replace: {requestJson: services.SpawnRequestDTO; resultJson: services.SpawnResult};
  spawn: {requestJson: services.SpawnRequestDTO; resultJson: services.SpawnResult};
  triggerOrphanScan: {resultJson: services.OrphanPodDTO[] | null};
}
