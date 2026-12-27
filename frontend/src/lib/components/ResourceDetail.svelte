<script lang="ts">
  import Broken from "$lib/components/Broken.svelte";
  import {type Component, type Snippet, untrack} from "svelte";
  import type {DescriptorDef} from "$lib/registry/index";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import PluginMount from "$lib/plugins/PluginMount.svelte";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {APP, ownBanner, ownTab, placed} from "$lib/plugins/template-entry";
  import {createPluginContext} from "$lib/plugins/context.js";
  import type {PluginManifest} from "$lib/plugins/types/manifest.js";
  import {clusterStore} from "$lib/stores/cluster.svelte.js";
  import {streamingStore} from "$lib/stores/streaming.svelte.js";
  import {ListResources, GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {ExternalLink} from "lucide-svelte";
  import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";

  import Part from "$lib/components/Part.svelte";
  import LogsPanel from "./panels/LogsPanel.svelte";
  import TerminalPanel from "./panels/TerminalPanel.svelte";
  import AggregateLogsPanel from "./panels/AggregateLogsPanel.svelte";
  import DriftPanel from "./panels/DriftPanel.svelte";
  import ActionsToolbar from "./panels/ActionsToolbar.svelte";
  import { getLastAppliedConfig } from "../kubernetes/metadata";
  import MetricsTab from "./charts/MetricsTab.svelte";
  import {confirmDiscardEdits} from "@klados/ui";
  import type {KubernetesResource} from "$lib/types";
  import LiveEventsPanel from "$lib/realtime/components/detail/LiveEventsPanel.svelte";
  import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";

  type PanelComponent = Component<KubernetesResource>;

  const panelComponents: Map<string, PanelComponent> = new Map([
    ["yaml", LiveYamlEditor as PanelComponent],
    ["events", LiveEventsPanel as PanelComponent],
    ["logs", LogsPanel as PanelComponent],
    ["terminal", TerminalPanel as PanelComponent],
    ["aggregate-logs", AggregateLogsPanel as PanelComponent],
    ["metrics", MetricsTab as PanelComponent],
    ["drift", DriftPanel as PanelComponent],
  ]);

  // A panel that is not among the components above is a template of klados' own
  // (docs/BUILTIN_PANELS.md).
  const panelLabels: Record<string, string> = {
    overview: "Overview",
    yaml: "YAML",
    events: "Events",
    pods: "Pods",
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
    drift: "Drift",
    related: "Related",
    "helm-overview": "Overview",
    "helm-values": "Values",
    "helm-manifest": "Manifest",
    "helm-notes": "Notes",
    "helm-history": "History",
    "helm-resources": "Resources",
    "helm-hooks": "Hooks",
  };

  // What klados calls one when it fails to show it.
  const partNames: Record<string, string> = {yaml: "the YAML", logs: "the logs", "aggregate-logs": "the logs", terminal: "the terminal", drift: "the changes"};

  // The object comes from a live watch (LiveResourceDetail), which also sets
  // the live-detail context OverviewPanel and ActionsToolbar read.
  let {
    obj,
    descriptor,
    ctxName,
    gvr,
    namespace,
    name,
    onopenresource,
    deleted = false,
    waiting,
    tab = $bindable(),
  }: {
    obj: Record<string, KubernetesResource>;
    descriptor: DescriptorDef;
    ctxName: string;
    gvr: string;
    namespace: string;
    name: string;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    deleted?: boolean;
    /** Stands in the Overview until it is there. */
    waiting?: Snippet;
    /** The tab that the user chose. While the object lacks it, the first one shows. */
    tab?: string;
  } = $props();

  const object = $derived(`${gvr}/${namespace}/${name}`);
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

  const visiblePanels = $derived.by(() => {
    const all = descriptor.detailPanels.filter((p) => Object.hasOwn(panelLabels, p));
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
    ...pluginTabs.map((t) => ({key: scriptTab(t.pluginName, t.id), label: t.label})),
  ]);
  const activePanel = $derived((tabs.find((t) => t.key === tab) ?? tabs[0])?.key ?? "");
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

  // For which object the user asked for a terminal. Where it is only still the
  // chosen tab, as from row to row of a list, no shell opens by itself.
  let ask = $state.raw<{object: string; container: string} | undefined>();

  function switchPanel(panel: string, container = "") {
    if (panel !== activePanel && activePanel === "yaml" && !confirmDiscardEdits(panelHost)) {
      return;
    }
    tab = panel;
    if (panel === "terminal") {
      ask = {object, container};
    }
  }

  /** Shows a container in the tab of the page for it, if there is one. */
  function openContainer(panel: string, container: string): boolean {
    if (!visiblePanels.includes(panel)) {
      return false;
    }
    panelContainer = container;
    switchPanel(panel, container);
    return true;
  }
  /** Two plugins may name a tab alike. */
  const scriptTab = (plugin: string, id: string) => `script:${plugin}/${id}`;

  /** The tab a template leads to: one of the app's, or one of that plugin. */
  function showTab(plugin: string, tab: string) {
    const key = [tab, `template:${plugin}/detailTab/${tab}`, scriptTab(plugin, tab)].find((k) => tabs.some((t) => t.key === k));
    if (key) {
      switchPanel(key);
    }
  }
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
    <Part name="the actions" line of={object}><ActionsToolbar {obj} {ctxName} {gvr} {namespace} {name} actions={descriptor.actions} {onopenresource} ontab={showTab} /></Part>
  {/if}

  {#if !deleted}
    {@const r = renderer.use()}
    {#if r}
      {#key gvr}
        <Part name="the notice" line of={object}><r.ObjectBanner entry={ownBanner(gvr)} at={{context: ctxName, gvr, namespace, name, onopenresource, ontab: (tab) => showTab(APP, tab), oncontainer: openContainer}} /></Part>
      {/key}
    {/if}
  {/if}

  <!-- Panel tab bar -->
  <div class="flex items-center border-b border-border bg-surface shrink-0 overflow-x-auto">
    {#each tabs as {key, label, panel, icon} (key)}
      <div class="flex items-center border-b-2 {activePanel === key ? 'border-accent' : 'border-transparent'}">
        <button
          type="button"
          onclick={() => switchPanel(key)}
          aria-current={activePanel === key ? "true" : undefined}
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
            <Part name="this tab" of={object}>
              <r.TabPanel
                {entry}
                at={{context: ctxName, gvr, namespace, name, onopenresource, ontab: (tab) => showTab(entry.plugin, tab), oncontainer: openContainer}}
                {active}
                {deleted}
                waiting={entry.key === "overview" ? waiting : undefined}
                onheader={(header) => { tabHeaders[entry.key] = header }}
              />
            </Part>
          {:else if renderer.failed}
            <Broken name="this tab" error={renderer.failed} again={() => renderer.retry()} />
          {:else if entry.key === "overview" && waiting}
            <div class="p-4">{@render waiting()}</div>
          {/if}
        </div>
      {/if}
    {/each}
    {#each pluginTabs as pt}
      {#if activePanel === scriptTab(pt.pluginName, pt.id)}
        {#if basePluginURL}
          <PluginMount pluginName={pt.pluginName} component={pt.component} componentProps={{resource: obj, ctx: makePluginCtx(pt)}} failed="Plugin component failed to load" />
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
            <Part name={partNames[panel]} of={object}><PanelCmp {obj} {ctxName} {namespace} {name} initialContainer={panelContainer} ask={ask?.object === object ? ask : undefined} /></Part>
          </div>
        {/if}
      {:else if activePanel === panel}
        {@const PanelCmp = panelComponents.get(panel) as PanelComponent}
        <Part name={partNames[panel] ?? "this tab"} of={object}>
          {#if panel === 'yaml'}
            {#key `${ctxName}/${gvr}/${namespace}/${name}`}
              <PanelCmp {obj} {ctxName} {gvr} {namespace} {name} kind={descriptor.kind ?? ''} />
            {/key}
          {:else if panel === 'events'}
            <PanelCmp {ctxName} {namespace} {uid} {onopenresource} />
          {:else if panel === 'aggregate-logs'}
            <PanelCmp {ctxName} {gvr} {namespace} {name} />
          {:else if panel === 'metrics'}
            <PanelCmp {obj} {ctxName} {gvr} {namespace} {name} />
          {/if}
        </Part>
      {/if}
    {/each}
  </div>
</div>
