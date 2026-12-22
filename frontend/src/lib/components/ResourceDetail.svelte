<script lang="ts">
  import {type Component, untrack} from "svelte";
  import type {DescriptorDef} from "$lib/registry/index";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {loadPluginComponent} from "$lib/plugins/loader.js";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {ownTab, placed} from "$lib/plugins/template-entry";
  import {createPluginContext} from "$lib/plugins/context.js";
  import type {PluginManifest} from "$lib/plugins/types/manifest.js";
  import {clusterStore} from "$lib/stores/cluster.svelte.js";
  import {streamingStore} from "$lib/stores/streaming.svelte.js";
  import {ListResources, GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import type {ControllerRef} from "$lib/utils/relationships";
  import {ExternalLink} from "lucide-svelte";
  import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";

  import OverviewPanel from "./panels/OverviewPanel.svelte";
  import LabelsAnnotationsPanel from "./panels/LabelsAnnotationsPanel.svelte";
  import ContainersPanel from "./panels/ContainersPanel.svelte";
  import DeploymentPanel from "./panels/DeploymentPanel.svelte";
  import LogsPanel from "./panels/LogsPanel.svelte";
  import TerminalPanel from "./panels/TerminalPanel.svelte";
  import AggregateLogsPanel from "./panels/AggregateLogsPanel.svelte";
  import ServicePanel from "./panels/ServicePanel.svelte";
  import IngressPanel from "./panels/IngressPanel.svelte";
  import ConfigMapPanel from "./panels/ConfigMapPanel.svelte";
  import NodePanel from "./panels/NodePanel.svelte";
  import NodeDrainTab from "./panels/NodeDrainTab.svelte";
  import RulesPanel from "./panels/RulesPanel.svelte";
  import BindingPanel from "./panels/BindingPanel.svelte";
  import ServiceAccountPanel from "./panels/ServiceAccountPanel.svelte";
  import StorageClassParametersPanel from "./panels/StorageClassParametersPanel.svelte";
  import CSICapabilitiesPanel from "./panels/CSICapabilitiesPanel.svelte";
  import CRDPanel from "./panels/CRDPanel.svelte";
  import CRDSchemaPanel from "./panels/CRDSchemaPanel.svelte";
  import ResourceQuotaPanel from "./panels/ResourceQuotaPanel.svelte";
  import LimitRangePanel from "./panels/LimitRangePanel.svelte";
  import PDBPanel from "./panels/PDBPanel.svelte";
  import EndpointSlicePanel from "./panels/EndpointSlicePanel.svelte";
  import NetworkPolicyPanel from "./panels/NetworkPolicyPanel.svelte";
  import HPAPanel from "./panels/HPAPanel.svelte";
  import WebhookConfigPanel from "./panels/WebhookConfigPanel.svelte";
  import MetadataPanel from "./panels/MetadataPanel.svelte";
  import DriftPanel from "./panels/DriftPanel.svelte";
  import ActionsToolbar from "./panels/ActionsToolbar.svelte";
  import { getLastAppliedConfig } from "../kubernetes/metadata";
  import ValidationWarningBanner from "./ValidationWarningBanner.svelte";
  import MetricsTab from "./charts/MetricsTab.svelte";
  import {confirmDiscardEdits} from "@klados/ui";
  import type {KubernetesResource} from "$lib/types";
  import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
  import LivePodDiagnosisBanner from "$lib/realtime/components/detail/LivePodDiagnosisBanner.svelte";
  import LiveRelatedPanel from "$lib/realtime/components/detail/LiveRelatedPanel.svelte";
  import LiveSecretPanel from "$lib/realtime/components/detail/LiveSecretPanel.svelte";
  import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";

  type PanelComponent = Component<KubernetesResource>;

  const panelComponents: Map<string, PanelComponent> = new Map([
    ["overview", OverviewPanel as PanelComponent],
    ["yaml", LiveYamlEditor as PanelComponent],
    ["events", LiveEventsPanel as PanelComponent],
    ["labels", LabelsAnnotationsPanel as PanelComponent],
    ["containers", ContainersPanel as PanelComponent],
    ["deployment-detail", DeploymentPanel as PanelComponent],
    ["logs", LogsPanel as PanelComponent],
    ["terminal", TerminalPanel as PanelComponent],
    ["aggregate-logs", AggregateLogsPanel as PanelComponent],
    ["service", ServicePanel as PanelComponent],
    ["ingress", IngressPanel as PanelComponent],
    ["configmap", ConfigMapPanel as PanelComponent],
    ["secret", LiveSecretPanel as PanelComponent],
    ["node", NodePanel as PanelComponent],
    ["drain", NodeDrainTab as PanelComponent],
    ["rules", RulesPanel as PanelComponent],
    ["binding", BindingPanel as PanelComponent],
    ["serviceaccount", ServiceAccountPanel as PanelComponent],
    ["sc-parameters", StorageClassParametersPanel as PanelComponent],
    ["csi-capabilities", CSICapabilitiesPanel as PanelComponent],
    ["crd", CRDPanel as PanelComponent],
    ["crd-schema", CRDSchemaPanel as PanelComponent],
    ["metrics", MetricsTab as PanelComponent],
    ["netpol", NetworkPolicyPanel as PanelComponent],
    ["endpointslice", EndpointSlicePanel as PanelComponent],
    ["resourcequota", ResourceQuotaPanel as PanelComponent],
    ["limitrange", LimitRangePanel as PanelComponent],
    ["hpa", HPAPanel as PanelComponent],
    ["pdb", PDBPanel as PanelComponent],
    ["webhooks", WebhookConfigPanel as PanelComponent],
    ["metadata", MetadataPanel as PanelComponent],
    ["drift", DriftPanel as PanelComponent],
    ["related", LiveRelatedPanel as PanelComponent],
  ]);

  // A panel that is not among the components above is a template of klados' own
  // (docs/BUILTIN_PANELS.md).
  const panelLabels: Record<string, string> = {
    overview: "Overview",
    yaml: "YAML",
    events: "Events",
    labels: "Labels",
    containers: "Containers",
    "deployment-detail": "Details",
    logs: "Logs",
    terminal: "Terminal",
    "aggregate-logs": "Aggregate Logs",
    service: "Endpoints",
    ingress: "Rules",
    configmap: "Data",
    secret: "Data",
    node: "Conditions",
    drain: "Drain",
    rules: "Rules",
    binding: "Binding",
    serviceaccount: "Token & Secrets",
    "sc-parameters": "Parameters",
    "csi-capabilities": "Capabilities",
    crd: "CRD",
    "crd-schema": "Schema",
    metrics: "Metrics",
    netpol: "Rules",
    endpointslice: "Addresses",
    resourcequota: "Usage",
    limitrange: "Limits",
    hpa: "Scaling",
    pdb: "Budget",
    webhooks: "Webhooks",
    conditions: "Conditions",
    metadata: "Metadata",
    drift: "Drift",
    related: "Related",
  };

  // The object comes from a live watch (LiveResourceDetail), which also sets
  // the live-detail context OverviewPanel and ActionsToolbar read.
  let {
    obj,
    descriptor,
    ctxName,
    gvr,
    namespace,
    name,
    onopenowner,
    onopenresource,
    deleted = false,
  }: {
    obj: Record<string, KubernetesResource>;
    descriptor: DescriptorDef;
    ctxName: string;
    gvr: string;
    namespace: string;
    name: string;
    onopenowner?: (ref: ControllerRef, namespace: string) => void;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    deleted?: boolean;
  } = $props();

  const splittablePanels = new Set<string>(["logs", "terminal", "aggregate-logs", "yaml"]);

  function openInBottomPanel(panel: string) {
    bottomPanelStore.addTab({
      kind: panel as PanelKind,
      resourceKind: descriptor.kind ?? gvr.split(".").at(-1) ?? "",
      resourceName: name,
      ctxName,
      gvr,
      namespace,
      name,
      obj,
    });
  }

  const foldedIntoOverview = new Set(["labels", "containers", "metadata"]);
  const visiblePanels = $derived.by(() => {
    const all = descriptor.detailPanels.filter((p) => p in panelLabels && !foldedIntoOverview.has(p));
    if (getLastAppliedConfig(obj)) return all;
    return all.filter((p) => p !== "drift");
  });
  const pluginTabs = $derived(slotRegistry.getDetailTabs(gvr));
  const templateTabs = $derived(slotRegistry.getTemplates("detailTab", gvr));
  const ownTabs = $derived(visiblePanels.filter((p) => !panelComponents.has(p)).map((p) => ownTab(p, gvr, panelLabels[p])));
  // What the panel of a template tab says of its tab. One that depends on the
  // object appears once its panel says so.
  let tabHeaders = $state<Record<string, {present: boolean; label?: string}>>({});

  interface Tab {
    key: string;
    label: string;
    panel?: string;
    icon?: string;
  }
  const tabs = $derived.by((): Tab[] => [
    ...placed<Tab>(
      visiblePanels.map((panel) => ({key: panel, label: panelLabels[panel] ?? panel, panel})),
      templateTabs
        .filter((t) => tabHeaders[t.key]?.present ?? !t.depends)
        .map((t) => ({order: t.order, entry: {key: t.key, label: tabHeaders[t.key]?.label || t.label || t.id, icon: t.icon}})),
    ),
    ...pluginTabs.map((t) => ({key: t.id, label: t.label})),
  ]);
  let activePanel = $state("");
  let panelContainer = $state("");
  let panelHost = $state<HTMLDivElement | undefined>();

  // A shell or a log stream is lost work, so once opened these stay mounted
  // (hidden) until the detail view closes; other panels mount when shown.
  const keepAlivePanels = new Set(["logs", "terminal"]);
  // So do template tabs, with what the user typed and opened in them.
  let openedKeepAlive = $state<string[]>([]);
  $effect(() => {
    const panel = activePanel;
    if ((keepAlivePanels.has(panel) || templateTabs.some((t) => t.key === panel)) && !untrack(() => openedKeepAlive).includes(panel)) {
      openedKeepAlive = [...untrack(() => openedKeepAlive), panel];
    }
  });

  function switchPanel(panel: string) {
    if (panel !== activePanel && activePanel === "yaml" && !confirmDiscardEdits(panelHost)) {
      return;
    }
    activePanel = panel;
  }

  function openContainer(panel: "logs" | "terminal", container: string) {
    panelContainer = container;
    activePanel = panel;
  }
  /** The tab a template leads to: one of the app's, or one of that plugin. */
  function showTab(plugin: string, tab: string) {
    const key = [tab, `template:${plugin}/detailTab/${tab}`].find((k) => tabs.some((t) => t.key === k));
    if (key) {
      switchPanel(key);
    }
  }
  $effect(() => {
    const allPanels = tabs.map((t) => t.key);
    if (allPanels.length > 0 && !allPanels.includes(activePanel)) {
      activePanel = allPanels[0];
    }
  });

  const basePluginURL = $derived(streamingStore.config ? streamingStore.pluginsBaseUrl() : null);

  function makePluginCtx(tab: import("$lib/plugins/slots.svelte.js").RegisteredDetailTab) {
    const ns = clusterStore.getSelectedNamespaces(ctxName)[0] ?? namespace;
    const manifest = {
      schemaVersion: 1 as const,
      name: tab.pluginName,
      version: "",
      displayName: "",
      minHostVersion: "",
      permissions: {
        resources: tab.perms.resources?.map((p) => ({
          group: p.group,
          version: p.version,
          resource: p.resource,
          verbs: p.verbs as string[],
        })),
        logs: tab.perms.logs || undefined,
        exec: tab.perms.exec || undefined,
        storage: tab.perms.storage || undefined,
        events: tab.perms.events || undefined,
      },
    };
    return createPluginContext(manifest as unknown as PluginManifest, {
      contextId: ctxName,
      clusterVersion: "",
      namespace: ns,
      listResources: (g, n) => ListResources(ctxName, g, n ?? ""),
      getResource: (g, n, name) => GetResource(ctxName, g, n, name),
    });
  }

  const uid = $derived<string>(obj.metadata?.uid ?? "");
</script>

<div class="flex flex-col h-full overflow-hidden">
  {#if deleted}
    <div role="status" class="shrink-0 px-4 py-2 text-xs border-b border-destructive/30 bg-destructive/10 text-destructive">
      This object no longer exists in the cluster. Actions are disabled.
    </div>
  {:else if descriptor.actions.length > 0 || slotRegistry.getTemplates("objectAction", gvr).length > 0}
    <ActionsToolbar {obj} {ctxName} {gvr} {namespace} {name} actions={descriptor.actions} {onopenresource} ontab={showTab} />
  {/if}

  <!-- Validation warnings -->
  <ValidationWarningBanner {obj} />

  <!-- Pod failure diagnosis -->
  {#if gvr === 'core.v1.pods'}
    <LivePodDiagnosisBanner {obj} {ctxName} {namespace} {uid} setActivePanel={switchPanel} />
  {/if}

  <!-- Panel tab bar -->
  <div class="flex items-center border-b border-border bg-surface shrink-0 overflow-x-auto">
    {#each tabs as {key, label, panel, icon} (key)}
      <div class="flex items-center border-b-2 {activePanel === key ? 'border-accent' : 'border-transparent'}">
        <button
          type="button"
          onclick={() => switchPanel(key)}
          class="px-4 py-2 text-xs font-medium whitespace-nowrap transition-colors {icon ? 'inline-flex items-center gap-1.5' : ''}
            {activePanel === key
              ? 'text-accent'
              : 'text-muted hover:text-fg hover:bg-surface-hover'}"
        >
          {#if icon}
            {@const r = renderer.use()}
            <span class="w-3 h-3 inline-flex">{#if r}<r.Icon name={icon} size="xs" />{/if}</span>
          {/if}
          {label}
        </button>
        {#if panel && splittablePanels.has(panel)}
          <button
            type="button"
            onclick={(e) => { e.stopPropagation(); openInBottomPanel(panel) }}
            class="p-1 mr-1 rounded text-muted hover:text-fg hover:bg-surface-hover transition-colors"
            aria-label="Open in bottom panel"
            title="Open in bottom panel"
          >
            <ExternalLink size={11} />
          </button>
        {/if}
      </div>
    {/each}
  </div>

  <!-- Active panel -->
  <div class="flex-1 overflow-hidden" bind:this={panelHost}>
    {#each [...ownTabs, ...templateTabs] as entry (entry.key)}
      {@const active = activePanel === entry.key}
      {#if active || entry.depends || entry.ahead || openedKeepAlive.includes(entry.key)}
        {@const r = renderer.use()}
        <div class="h-full {active ? '' : 'hidden'}">
          {#if r}
            <r.TabPanel
              {entry}
              at={{context: ctxName, gvr, namespace, name, onopenresource, ontab: (tab) => showTab(entry.plugin, tab)}}
              {active}
              {deleted}
              onheader={(header) => { tabHeaders[entry.key] = header }}
            />
          {:else if renderer.failed}
            <div role="alert" class="p-4 text-sm text-destructive">
              The view could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button>
            </div>
          {/if}
        </div>
      {/if}
    {/each}
    {#each pluginTabs as pt}
      {#if activePanel === pt.id}
        {#if basePluginURL}
          {#await loadPluginComponent(pt.pluginName, pt.component, basePluginURL) then Cmp}
            {#if Cmp}
              {@const ptCtx = makePluginCtx(pt)}
              <Cmp resource={obj} ctx={ptCtx} />
            {:else}
              <div class="flex items-center justify-center h-full text-sm text-muted">Plugin component failed to load</div>
            {/if}
          {/await}
        {:else}
          <div class="h-full bg-surface animate-pulse rounded"></div>
        {/if}
      {/if}
    {/each}
    {#each visiblePanels as panel}
      {#if keepAlivePanels.has(panel)}
        {#if activePanel === panel || openedKeepAlive.includes(panel)}
          {@const PanelCmp = panelComponents.get(panel) as PanelComponent}
          <div class="h-full {activePanel === panel ? '' : 'hidden'}">
            <PanelCmp {obj} {ctxName} {namespace} {name} initialContainer={panelContainer} />
          </div>
        {/if}
      {:else if activePanel === panel}
        {@const PanelCmp = panelComponents.get(panel) as PanelComponent}
        {#if panel === 'overview'}
          <PanelCmp
            {obj}
            {descriptor}
            {gvr}
            {ctxName}
            {namespace}
            {name}
            {onopenowner}
            {onopenresource}
            onopencontainer={openContainer}
          />
        {:else if panel === 'yaml'}
          {#key uid}
            <PanelCmp {obj} {ctxName} {gvr} {namespace} {name} kind={descriptor.kind ?? ''} />
          {/key}
        {:else if panel === 'events'}
          <PanelCmp {ctxName} {namespace} {uid} {onopenresource} />
        {:else if panel === 'labels'}
          <div class="overflow-auto h-full">
            <PanelCmp {obj} {ctxName} {gvr} {namespace} {name} />
          </div>
        {:else if panel === 'containers'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} {onopenresource} onopencontainer={openContainer} /></div>
        {:else if panel === 'deployment-detail'}
          <div class="overflow-auto h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'aggregate-logs'}
          <PanelCmp {obj} {ctxName} {namespace} {name} initialContainer={panelContainer} />
        {:else if panel === 'service'}
          <PanelCmp {obj} {ctxName} />
        {:else if panel === 'ingress' || panel === 'configmap' || panel === 'secret' || panel === 'node' || panel === 'rules'}
          <div class="overflow-auto h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'serviceaccount' || panel === 'binding'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} /></div>
        {:else if panel === 'sc-parameters'}
          <div class="overflow-auto h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'csi-capabilities'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} /></div>
        {:else if panel === 'crd'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} /></div>
        {:else if panel === 'crd-schema'}
          <div class="h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'metrics'}
          <PanelCmp {obj} {ctxName} {gvr} {namespace} {name} />
        {:else if panel === 'resourcequota' || panel === 'limitrange' || panel === 'pdb'}
          <div class="overflow-auto h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'endpointslice'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} /></div>
        {:else if panel === 'netpol' || panel === 'webhooks' || panel === 'metadata'}
          <div class="overflow-auto h-full"><PanelCmp {obj} /></div>
        {:else if panel === 'hpa'}
          <div class="overflow-auto h-full"><PanelCmp {obj} {ctxName} /></div>
        {:else if panel === 'related'}
          <div class="overflow-auto h-full"><PanelCmp {obj} contextName={ctxName} {onopenresource} /></div>
        {/if}
      {/if}
    {/each}
  </div>
</div>
