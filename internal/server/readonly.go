package server

import "github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"

// The read-only guard on the server (docs/KUBECONFIG_IDENTITY.md, "Read-only
// on the server"). Every RPC is classified here: clusterWrites change a
// cluster and are refused on a read-only one, readOnlySafe do not.
// clusterInterceptor refuses a write whose request names a read-only
// context in its "context" field, before the handler runs; an RPC in
// neither table is treated as a write, and TestReadOnly_EveryProcedureIsClassified
// fails until it is classified. A write whose context travels elsewhere
// (writesCheckedByService) is checked by its service with the same
// AppService.CheckWritable.

// clusterWrites maps each RPC that changes a cluster to what it does, for
// the refusal: "<action> refused: cluster \"<display name>\" is read-only".
var clusterWrites = map[string]string{
	kladosv1connect.ResourceServiceDeleteResourceProcedure:       "deleting a resource",
	kladosv1connect.ResourceServiceForceDeleteResourceProcedure:  "force-deleting a resource",
	kladosv1connect.ResourceServiceCreateResourceProcedure:       "creating a resource",
	kladosv1connect.ResourceServiceUpdateResourceProcedure:       "updating a resource",
	kladosv1connect.ResourceServiceUpdateResourceRawProcedure:    "saving YAML",
	kladosv1connect.ResourceServiceScaleResourceProcedure:        "scaling",
	kladosv1connect.ResourceServiceExpandPVCProcedure:            "expanding a volume claim",
	kladosv1connect.ResourceServiceRestartResourceProcedure:      "restarting",
	kladosv1connect.ResourceServicePauseRolloutProcedure:         "pausing a rollout",
	kladosv1connect.ResourceServiceResumeRolloutProcedure:        "resuming a rollout",
	kladosv1connect.ResourceServiceRollbackToRevisionProcedure:   "rolling back",
	kladosv1connect.ResourceServiceDeleteJobCascadeProcedure:     "deleting a job",
	kladosv1connect.ResourceServiceDeleteJobOrphanProcedure:      "deleting a job",
	kladosv1connect.ResourceServiceTriggerCronJobProcedure:       "triggering a cron job",
	kladosv1connect.ResourceServiceSuspendCronJobProcedure:       "suspending a cron job",
	kladosv1connect.ResourceServiceResumeCronJobProcedure:        "resuming a cron job",
	kladosv1connect.ResourceServiceApplyManifestProcedure:        "applying a manifest",
	kladosv1connect.ClusterServiceCreateNamespaceProcedure:       "creating a namespace",
	kladosv1connect.ClusterServiceDeleteNamespaceProcedure:       "deleting a namespace",
	kladosv1connect.DrainServiceStartDrainProcedure:              "draining a node",
	kladosv1connect.DrainServiceCordonNodeProcedure:              "cordoning a node",
	kladosv1connect.DrainServiceUncordonNodeProcedure:            "uncordoning a node",
	kladosv1connect.ExecServiceOpenExecSessionProcedure:          "opening a shell",
	kladosv1connect.HelmServiceRollbackProcedure:                 "rolling back a Helm release",
	kladosv1connect.HelmServiceUninstallProcedure:                "uninstalling a Helm release",
	kladosv1connect.HelmServiceTestProcedure:                     "running Helm tests",
	kladosv1connect.HelmServiceForceDeleteReleaseSecretProcedure: "deleting a Helm release secret",
	kladosv1connect.HelmServiceCleanupTestPodsProcedure:          "deleting Helm test pods",
	kladosv1connect.PluginServiceRunActionProcedure:              "running a plugin's action",
	kladosv1connect.VolumeBrowserServiceSpawnProcedure:           "starting a volume browser",
	kladosv1connect.VolumeBrowserServiceReplaceProcedure:         "starting a volume browser",
	kladosv1connect.VolumeBrowserServiceCleanupOrphansProcedure:  "deleting orphaned volume browser pods",
}

// writesCheckedByService carry their context inside a payload. The volume
// browser service checks it (VolumeBrowserService.Spawn, Replace), and
// PluginService.RunAction, which only knows whether an action writes once it
// has evaluated it.
var writesCheckedByService = map[string]bool{
	kladosv1connect.PluginServiceRunActionProcedure:      true,
	kladosv1connect.VolumeBrowserServiceSpawnProcedure:   true,
	kladosv1connect.VolumeBrowserServiceReplaceProcedure: true,
}

// readOnlySafe change no cluster: reads, klados's own settings and state,
// and these, allowed on a read-only cluster on purpose: a port-forward (a
// tunnel to a pod; it changes no object), a plugin command (the plugin host
// refuses each of its writes), stopping klados's own volume browser pod, and
// cancelling a drain.
var readOnlySafe = map[string]bool{
	kladosv1connect.AppServiceGetSessionProcedure:                     true,
	kladosv1connect.AppServiceSaveUIStateProcedure:                    true,
	kladosv1connect.AppServiceLogFrontendProcedure:                    true,
	kladosv1connect.AppServiceSetReadOnlyProcedure:                    true,
	kladosv1connect.AppServiceSetLastActiveContextProcedure:           true,
	kladosv1connect.AppServiceGetClusterHealthProcedure:               true,
	kladosv1connect.AppServiceGetCapabilitiesProcedure:                true,
	kladosv1connect.AppServiceBrowseKubeconfigFileProcedure:           true,
	kladosv1connect.AppServiceBrowseManifestFileProcedure:             true,
	kladosv1connect.AppServiceBrowsePluginFileProcedure:               true,
	kladosv1connect.AppServiceOpenURLProcedure:                        true,
	kladosv1connect.ClusterServiceListContextsProcedure:               true,
	kladosv1connect.ClusterServiceConnectProcedure:                    true,
	kladosv1connect.ClusterServiceDisconnectProcedure:                 true,
	kladosv1connect.ClusterServiceActivateProcedure:                   true,
	kladosv1connect.ClusterServiceDeactivateProcedure:                 true,
	kladosv1connect.ClusterServiceListNamespacesProcedure:             true,
	kladosv1connect.ClusterServiceSwitchNamespaceProcedure:            true,
	kladosv1connect.ClusterServiceGetActiveNamespaceProcedure:         true,
	kladosv1connect.ClusterServiceGetStatusProcedure:                  true,
	kladosv1connect.ClusterServiceAddKubeconfigPathProcedure:          true,
	kladosv1connect.ClusterServiceImportKubeconfigContentProcedure:    true,
	kladosv1connect.ClusterServiceRemoveKubeconfigPathProcedure:       true,
	kladosv1connect.ClusterServiceGetClusterInfoProcedure:             true,
	kladosv1connect.ClusterServiceListKubeconfigIssuesProcedure:       true,
	kladosv1connect.ClusterServiceApplyParkedStateProcedure:           true,
	kladosv1connect.ClusterServiceDiscardParkedStateProcedure:         true,
	kladosv1connect.ClusterServicePreviewParkedStateProcedure:         true,
	kladosv1connect.ConfigServiceGetThemeProcedure:                    true,
	kladosv1connect.ConfigServiceSetThemeProcedure:                    true,
	kladosv1connect.ConfigServiceGetTerminalWebGLProcedure:            true,
	kladosv1connect.ConfigServiceSetTerminalWebGLProcedure:            true,
	kladosv1connect.ConfigServiceGetInsecureSkipTLSVerifyProcedure:    true,
	kladosv1connect.ConfigServiceSetInsecureSkipTLSVerifyProcedure:    true,
	kladosv1connect.ConfigServiceGetCompactRowsProcedure:              true,
	kladosv1connect.ConfigServiceSetCompactRowsProcedure:              true,
	kladosv1connect.ConfigServiceSetRealtimeLoadingProcedure:          true,
	kladosv1connect.ConfigServiceGetConfigProcedure:                   true,
	kladosv1connect.ConfigServiceGetResolvedPrefsProcedure:            true,
	kladosv1connect.ConfigServiceGetColumnPrefsProcedure:              true,
	kladosv1connect.ConfigServiceSetColumnPrefsProcedure:              true,
	kladosv1connect.ConfigServiceDeleteColumnPrefsProcedure:           true,
	kladosv1connect.ConfigServiceSetAccentColorProcedure:              true,
	kladosv1connect.ConfigServiceSetFontSizeProcedure:                 true,
	kladosv1connect.ConfigServiceSetStartupBehaviorProcedure:          true,
	kladosv1connect.ConfigServiceSetKeybindingProcedure:               true,
	kladosv1connect.ConfigServiceResetKeybindingsProcedure:            true,
	kladosv1connect.ConfigServiceGetClusterPrefsProcedure:             true,
	kladosv1connect.ConfigServiceSetClusterPrefsProcedure:             true,
	kladosv1connect.ConfigServiceUpdateClusterSettingsProcedure:       true,
	kladosv1connect.ConfigServiceDeleteClusterPrefsProcedure:          true,
	kladosv1connect.ConfigServiceGetSavedFiltersProcedure:             true,
	kladosv1connect.ConfigServiceSetSavedFiltersProcedure:             true,
	kladosv1connect.ConfigServiceSetClusterSavedFiltersProcedure:      true,
	kladosv1connect.ConfigServiceSetVolumeBrowserProcedure:            true,
	kladosv1connect.ConfigServiceSetContainerStateColorsProcedure:     true,
	kladosv1connect.DrainServiceCancelDrainProcedure:                  true,
	kladosv1connect.DrainServiceIsActiveProcedure:                     true,
	kladosv1connect.DrainServiceListActiveProcedure:                   true,
	kladosv1connect.DrainServiceGetReportProcedure:                    true,
	kladosv1connect.EventServiceSubscribeProcedure:                    true,
	kladosv1connect.EventServicePublishProcedure:                      true,
	kladosv1connect.ExecServiceCloseExecSessionProcedure:              true,
	kladosv1connect.HelmServiceGetValuesProcedure:                     true,
	kladosv1connect.HelmServiceGetManifestProcedure:                   true,
	kladosv1connect.HelmServiceGetHistoryProcedure:                    true,
	kladosv1connect.HelmServiceGetNotesProcedure:                      true,
	kladosv1connect.HelmServiceGetHooksProcedure:                      true,
	kladosv1connect.HelmServiceGetOwnedResourcesProcedure:             true,
	kladosv1connect.HelmServiceDiffRevisionsProcedure:                 true,
	kladosv1connect.HelmServiceGetReleasePermissionsProcedure:         true,
	kladosv1connect.LogServiceStartLogStreamProcedure:                 true,
	kladosv1connect.LogServiceStopLogStreamProcedure:                  true,
	kladosv1connect.MetricsServiceGetCapabilitiesProcedure:            true,
	kladosv1connect.MetricsServiceGetResourceMetricsProcedure:         true,
	kladosv1connect.MetricsServiceGetNamespaceMetricsProcedure:        true,
	kladosv1connect.MetricsServiceGetListMetricsProcedure:             true,
	kladosv1connect.MetricsServiceGetPluginMetricsProcedure:           true,
	kladosv1connect.MetricsServiceSetPrometheusEndpointProcedure:      true,
	kladosv1connect.MetricsServiceRedetectSourcesProcedure:            true,
	kladosv1connect.PluginServiceInvokeCommandProcedure:               true,
	kladosv1connect.PluginServiceReloadPluginManualProcedure:          true,
	kladosv1connect.PluginServiceEnablePluginProcedure:                true,
	kladosv1connect.PluginServiceDisablePluginProcedure:               true,
	kladosv1connect.PluginServiceUninstallPluginProcedure:             true,
	kladosv1connect.PluginServiceInstallPluginProcedure:               true,
	kladosv1connect.PluginServicePackPluginProcedure:                  true,
	kladosv1connect.PluginServiceSaveRegistryCredentialsProcedure:     true,
	kladosv1connect.PluginServiceAddInsecureRegistryProcedure:         true,
	kladosv1connect.PluginServiceEmitClusterEventProcedure:            true,
	kladosv1connect.PluginServiceGetPluginStorageKeyProcedure:         true,
	kladosv1connect.PluginServiceSetPluginStorageKeyProcedure:         true,
	kladosv1connect.PluginServiceDeletePluginStorageKeyProcedure:      true,
	kladosv1connect.PluginServiceListPluginStorageKeysProcedure:       true,
	kladosv1connect.PluginServiceListPluginsProcedure:                 true,
	kladosv1connect.PluginServiceGetPluginDescriptorsProcedure:        true,
	kladosv1connect.PluginServiceGetPluginSidebarEntriesProcedure:     true,
	kladosv1connect.PluginServiceGetPluginDetailTabsProcedure:         true,
	kladosv1connect.PluginServiceGetPluginCommandsProcedure:           true,
	kladosv1connect.PluginServiceGetPluginOverviewFieldsProcedure:     true,
	kladosv1connect.PluginServiceGetPluginListColumnsProcedure:        true,
	kladosv1connect.PluginServiceGetPluginContextMenuItemsProcedure:   true,
	kladosv1connect.PluginServiceGetPluginHeaderWidgetsProcedure:      true,
	kladosv1connect.PluginServiceGetPluginStatusBarWidgetsProcedure:   true,
	kladosv1connect.PluginServiceGetPluginMetricQueriesProcedure:      true,
	kladosv1connect.PluginServiceGetPluginSettingsProcedure:           true,
	kladosv1connect.PluginServiceSetPluginSettingsProcedure:           true,
	kladosv1connect.PluginServiceGetPluginSettingsSchemaProcedure:     true,
	kladosv1connect.PortForwardServiceStartForwardProcedure:           true,
	kladosv1connect.PortForwardServiceStopForwardProcedure:            true,
	kladosv1connect.PortForwardServiceConnectSavedForwardProcedure:    true,
	kladosv1connect.PortForwardServiceListForwardsProcedure:           true,
	kladosv1connect.PortForwardServiceSavePortForwardProcedure:        true,
	kladosv1connect.PortForwardServiceRemoveSavedPortForwardProcedure: true,
	kladosv1connect.PortForwardServiceSetPortForwardEnabledProcedure:  true,
	kladosv1connect.PortForwardServiceListSavedPortForwardsProcedure:  true,
	kladosv1connect.RealtimeServiceSessionProcedure:                   true,
	kladosv1connect.ResourceServiceListResourcesWithVersionProcedure:  true,
	kladosv1connect.ResourceServiceGetResourceProcedure:               true,
	kladosv1connect.ResourceServiceGetResourceRawProcedure:            true,
	kladosv1connect.ResourceServiceListAPIResourcesProcedure:          true,
	kladosv1connect.ResourceServiceGetDescriptorsProcedure:            true,
	kladosv1connect.ResourceServiceGetRolloutHistoryProcedure:         true,
	kladosv1connect.ResourceServiceGetTemplatesProcedure:              true,
	kladosv1connect.ResourceServiceGetAllTemplateGVRsProcedure:        true,
	kladosv1connect.SchemaServiceGetSchemaProcedure:                   true,
	kladosv1connect.VolumeBrowserServiceStopProcedure:                 true,
	kladosv1connect.VolumeBrowserServiceAttachTabProcedure:            true,
	kladosv1connect.VolumeBrowserServiceListManagedProcedure:          true,
	kladosv1connect.VolumeBrowserServiceScanOrphansProcedure:          true,
	kladosv1connect.VolumeBrowserServiceTriggerOrphanScanProcedure:    true,
	kladosv1connect.WindowServiceOpenPanelWindowProcedure:             true,
	kladosv1connect.WindowServiceClosePanelWindowProcedure:            true,
}

// writeAction is what procedure does to a cluster, "" for a safe one. An
// unclassified procedure counts as a write, named by its procedure.
func writeAction(procedure string) string {
	if action, ok := clusterWrites[procedure]; ok {
		return action
	}
	if readOnlySafe[procedure] {
		return ""
	}
	return procedure
}
