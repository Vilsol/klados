<script lang="ts">
  import {onDestroy, onMount} from "svelte";
  import {push, router} from "svelte-spa-router";
  import {GetClusterPrefs, GetConfig, GetResolvedPrefs, UpdateClusterSettings} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
  import type {ClusterPrefs} from "$api/github.com/Vilsol/klados/internal/config/models.js";
  import type {VolumeBrowserConfig as VBConfig} from "$lib/stores/preferences.svelte";
  import UnverifiedBadge from "$lib/components/UnverifiedBadge.svelte";
  import VolumeBrowserSettings from "./VolumeBrowserSettings.svelte";
  import {Disconnect, GetClusterInfo, PreviewKubeconfigRemoval, RemoveKubeconfigPath} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
  import type {ClusterInfo} from "$api/github.com/Vilsol/klados/internal/services/models.js";
  import {ConnectionStatus} from "$api/github.com/Vilsol/klados/internal/cluster/models.js";
  import {ConfirmDialog} from "@klados/ui";
  import {clusterStore} from "$lib/stores/cluster.svelte.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";

  type FullSweep = "always" | "onDemand" | "auto";
  const FULL_SWEEP_LABEL: Record<FullSweep, string> = {always: "Always", onDemand: "On demand", auto: "Auto"};

  function isFullSweep(v: unknown): v is FullSweep {
    return v === "always" || v === "onDemand" || v === "auto";
  }

  interface Props {
    ctxName: string;
  }

  let {ctxName}: Props = $props();

  let displayName = $state<string>("");
  let accentColor = $state<string>("");
  let readOnlyOverride = $state<boolean>(false);
  let readOnlyValue = $state<boolean>(false);
  let skipTLSVerify = $state<boolean>(false);
  let compactOverride = $state<boolean>(false);
  let compactValue = $state<boolean>(false);
  let favoriteNamespaces = $state<string[]>([]);
  let prometheusUrl = $state<string>("");
  let volumeBrowserOverride = $state<boolean>(false);
  let volumeBrowser = $state<VBConfig>({});
  let newNamespace = $state<string>("");
  let info = $state<ClusterInfo | null>(null);
  let forgetConfirmOpen = $state(false);
  let forgets = $state("");
  // Read-only because settings kept for this context's name from before
  // context ids are held and read-only: the own setting has no effect
  // until they are applied or discarded (kubeconfig problems).
  let heldReadOnly = $state(false);
  // True once GetClusterPrefs answered (or failed): before, the fields show
  // defaults, not this context's settings.
  let loaded = $state(false);
  // "inherit" leaves the field unset, so the General settings apply.
  let metadataFirst = $state<"inherit" | "on" | "off">("inherit");
  let fullSweep = $state<"inherit" | FullSweep>("inherit");
  let globalLoading = $state<{metadataFirst: boolean; fullSweep: FullSweep}>({metadataFirst: false, fullSweep: "always"});

  // The fields this page owns; null is unset, so the cluster inherits.
  interface Fields {
    displayName: string;
    accentColor: string;
    readOnly: boolean | null;
    insecureSkipTLSVerify: boolean;
    compactRows: boolean | null;
    favoriteNamespaces: string[];
    prometheusUrl: string;
    volumeBrowser: VBConfig | null;
    metadataFirst: boolean | null;
    fullSweep: FullSweep | null;
  }

  function fromPrefs(prefs: ClusterPrefs): Fields {
    const loading = prefs.realtime?.loading;
    return {
      displayName: prefs.displayName ?? "",
      accentColor: prefs.accentColor ?? "",
      readOnly: prefs.readOnly ?? null,
      insecureSkipTLSVerify: prefs.insecureSkipTLSVerify ?? false,
      compactRows: prefs.compactRows ?? null,
      favoriteNamespaces: prefs.favoriteNamespaces ?? [],
      prometheusUrl: prefs.metrics?.prometheusUrl ?? "",
      volumeBrowser: prefs.volumeBrowser ?? null,
      metadataFirst: loading?.metadataFirst ?? null,
      fullSweep: isFullSweep(loading?.fullSweep) ? loading.fullSweep : null,
    };
  }

  function fields(): Fields {
    return $state.snapshot({
      displayName,
      accentColor,
      readOnly: readOnlyOverride ? readOnlyValue : null,
      insecureSkipTLSVerify: skipTLSVerify,
      compactRows: compactOverride ? compactValue : null,
      favoriteNamespaces,
      prometheusUrl,
      volumeBrowser: volumeBrowserOverride ? volumeBrowser : null,
      metadataFirst: metadataFirst === "inherit" ? null : metadataFirst === "on",
      fullSweep: fullSweep === "inherit" ? null : fullSweep,
    });
  }

  function show(stored: Fields) {
    const f = $state.snapshot(stored);
    displayName = f.displayName;
    accentColor = f.accentColor;
    readOnlyOverride = f.readOnly != null;
    readOnlyValue = f.readOnly ?? false;
    skipTLSVerify = f.insecureSkipTLSVerify;
    compactOverride = f.compactRows != null;
    compactValue = f.compactRows ?? false;
    favoriteNamespaces = f.favoriteNamespaces;
    prometheusUrl = f.prometheusUrl;
    volumeBrowserOverride = f.volumeBrowser != null;
    volumeBrowser = f.volumeBrowser ?? {};
    metadataFirst = "inherit";
    if (f.metadataFirst != null) {
      metadataFirst = f.metadataFirst ? "on" : "off";
    }
    fullSweep = f.fullSweep ?? "inherit";
  }

  // What the server holds, as far as this page knows: save() sends only the
  // fields that differ from it.
  let saved = fields();

  onMount(() => {
    GetConfig().then(
      (config: {realtime?: {loading?: {metadataFirst?: boolean; fullSweep?: string}}} | null) => {
        const l = config?.realtime?.loading;
        globalLoading = {metadataFirst: l?.metadataFirst ?? false, fullSweep: isFullSweep(l?.fullSweep) ? l.fullSweep : "always"};
      },
      () => undefined,
    );
    (async () => {
      try {
        const prefs = await GetClusterPrefs(ctxName);
        if (prefs) {
          saved = fromPrefs(prefs);
          show(saved);
        }
      } catch (e) {
        // CodeNotFound: the context left the list; its route says so.
        notificationStore.error("Failed to load cluster settings", serverMessage(e));
      }
      loaded = true;
      try {
        heldReadOnly = (await GetResolvedPrefs(ctxName))?.heldReadOnly ?? false;
      } catch (e) {
        console.warn("GetResolvedPrefs failed", e);
      }
      try {
        info = await GetClusterInfo(ctxName);
      } catch (e) {
        console.warn("GetClusterInfo failed", e);
      }
    })();
  });

  const statusLabels: Record<number, string> = {
    [ConnectionStatus.StatusDisconnected]: "disconnected",
    [ConnectionStatus.StatusConnecting]: "connecting",
    [ConnectionStatus.StatusConnected]: "connected",
    [ConnectionStatus.StatusError]: "error",
  };

  function statusLabel(s: number): string {
    return statusLabels[s] ?? "unknown";
  }

  const contextIssues = $derived({
    errors: (clusterStore.kubeconfigIssues.errors ?? []).filter((e) => e.context === info?.context.name && e.path === info?.context.sourcePath),
  });
  const canForget = $derived(Boolean(info && info.context.sourcePath && !info.context.isDefault));

  async function askToForget() {
    if (!info) return;
    try {
      forgets = await PreviewKubeconfigRemoval(info.context.sourcePath);
      forgetConfirmOpen = true;
    } catch (e) {
      notificationStore.error("Forget cluster", serverMessage(e));
    }
  }

  async function forget() {
    if (!info) return;
    const {id, sourcePath} = info.context;
    try {
      await RemoveKubeconfigPath(sourcePath);
    } catch (e) {
      // The cluster may be forgotten all the same, and only its file be left.
      notificationStore.error("Forget cluster", serverMessage(e));
    }
    await clusterStore.loadContexts();
    if (!clusterStore.byId(id)) {
      push("/");
    }
  }
  const context = $derived(clusterStore.byId(ctxName));
  const exempt = $derived(context?.unverified === "kubeconfig");
  const isConnected = $derived(info?.context.status === ConnectionStatus.StatusConnected);

  function setField<K extends keyof Fields>(f: Partial<Fields>, key: K, value: Fields[K]) {
    f[key] = value;
  }

  // UpdateClusterSettings merges the patch on the server, so fields other
  // windows write (saved filters, column preferences) are never sent back.
  // Saves run one at a time so a later edit is never overwritten.
  let saving: Promise<void> = Promise.resolve();
  let pending: ReturnType<typeof setTimeout> | undefined;

  function save() {
    clearTimeout(pending);
    pending = undefined;
    saving = saving.then(async () => {
      const next = fields();
      const patch: Partial<Fields> = {};
      for (const key of Object.keys(next) as (keyof Fields)[]) {
        if (JSON.stringify(next[key]) !== JSON.stringify(saved[key])) {
          setField(patch, key, next[key]);
        }
      }
      if (Object.keys(patch).length === 0) {
        return;
      }
      try {
        await UpdateClusterSettings(ctxName, patch);
        saved = {...saved, ...patch};
      } catch (e) {
        notificationStore.error("Failed to save cluster settings", serverMessage(e));
        // Put back what this save changed, unless it was edited again since.
        const now = fields();
        for (const key of Object.keys(patch) as (keyof Fields)[]) {
          if (JSON.stringify(now[key]) === JSON.stringify(patch[key])) {
            setField(now, key, saved[key]);
          }
        }
        show(now);
      }
    });
  }

  const SAVE_DELAY_MS = 500;

  // Text waits for a pause in typing; blur and leaving the page save at once.
  function saveSoon() {
    clearTimeout(pending);
    pending = setTimeout(save, SAVE_DELAY_MS);
  }

  function flush() {
    if (pending !== undefined) {
      save();
    }
  }

  onDestroy(flush);

  function setMetadataFirst(value: typeof metadataFirst) {
    metadataFirst = value;
    save();
  }

  function setFullSweep(value: typeof fullSweep) {
    fullSweep = value;
    save();
  }

  function toggleVolumeBrowserOverride(enabled: boolean) {
    volumeBrowserOverride = enabled;
    if (!enabled) {
      volumeBrowser = {};
    }
    save();
  }

  function saveVolumeBrowser(next: VBConfig) {
    volumeBrowser = next;
    saveSoon();
  }

  function setDisplayName(value: string) {
    displayName = value;
    saveSoon();
  }

  function setAccent(value: string) {
    accentColor = value;
    save();
  }

  function toggleReadOnlyOverride(enabled: boolean) {
    readOnlyOverride = enabled;
    if (!enabled) {
      readOnlyValue = false;
    }
    save();
  }

  function setReadOnly(value: boolean) {
    readOnlyValue = value;
    save();
  }

  function setSkipTLSVerify(value: boolean) {
    skipTLSVerify = value;
    save();
  }

  function toggleCompactOverride(enabled: boolean) {
    compactOverride = enabled;
    if (!enabled) {
      compactValue = false;
    }
    save();
  }

  function setCompact(value: boolean) {
    compactValue = value;
    save();
  }

  function addNamespace() {
    const ns = newNamespace.trim();
    if (ns && !favoriteNamespaces.includes(ns)) {
      favoriteNamespaces = [...favoriteNamespaces, ns];
      newNamespace = "";
      save();
    }
  }

  function removeNamespace(ns: string) {
    favoriteNamespaces = favoriteNamespaces.filter((n) => n !== ns);
    save();
  }
</script>

<div class="max-w-2xl space-y-8" data-settings-loaded={loaded}>
  <h2 class="flex items-center gap-2 text-base font-medium text-fg mb-4">Cluster: {clusterStore.label(ctxName)} <UnverifiedBadge {context} /></h2>

  {#if info}
    <section class="space-y-2">
      <h3 class="text-sm font-semibold text-fg">Cluster Info</h3>
      <dl class="grid grid-cols-[140px_1fr] gap-y-1 text-sm">
        <dt class="text-muted">Context</dt><dd class="text-fg">{info.context.name}</dd>
        <dt class="text-muted">Cluster</dt><dd class="text-fg">{info.context.cluster || "—"}</dd>
        <dt class="text-muted">User</dt><dd class="text-fg">{info.context.user || "—"}</dd>
        <dt class="text-muted">Default namespace</dt><dd class="text-fg">{info.context.namespace || "—"}</dd>
        <dt class="text-muted">Server URL</dt><dd class="text-fg break-all">{info.serverUrl || "—"}</dd>
        {#if info.context.serverVersion}
          <dt class="text-muted">Server version</dt><dd class="text-fg">{info.context.serverVersion}</dd>
        {/if}
        <dt class="text-muted">Kubeconfig</dt>
        <dd class="text-fg break-all">
          {info.context.sourcePath || "—"}
          {#if info.context.isDefault}<span class="ml-1 text-xs text-muted">(default)</span>{/if}
          {#if info.context.clusterSourcePath}
            <div class="text-xs text-muted">Cluster "{info.context.cluster}" from {info.context.clusterSourcePath}</div>
          {/if}
          {#if info.context.userSourcePath}
            <div class="text-xs text-muted">User "{info.context.user}" from {info.context.userSourcePath}</div>
          {/if}
          {#each contextIssues.errors as e (e.path)}
            <div class="text-xs text-destructive">{e.error}</div>
          {/each}
        </dd>
        <dt class="text-muted">Status</dt><dd class="text-fg">{statusLabel(info.context.status)}{#if clusterStore.connectionProblem[ctxName]}<div class="text-xs text-destructive">{clusterStore.connectionProblem[ctxName]?.message}</div>{/if}</dd>
        <dt class="text-muted">metrics-server</dt><dd class="text-fg">{info.metricsServer}</dd>
        <dt class="text-muted">Prometheus</dt>
        <dd class="text-fg break-all">
          {#if info.prometheusUrl}
            {info.prometheusUrl}
            <span class="ml-1 text-xs text-muted">({info.prometheusSource})</span>
          {:else}
            not detected
          {/if}
        </dd>
      </dl>
    </section>
  {/if}

  <div>
    <label class="block text-sm font-medium text-fg mb-1"
      >Display Name
      <input
        type="text"
        value={displayName}
        oninput={(e) => setDisplayName((e.target as HTMLInputElement).value)}
        onblur={flush}
        placeholder={clusterStore.byId(ctxName)?.name ?? ""}
        class="w-full px-3 py-1.5 rounded border border-border bg-surface text-fg text-sm"
      >
    </label>
  </div>

  <div>
    <label for="accent-color" class="block text-sm font-medium text-fg mb-1">Accent Color</label>
    <div class="flex items-center gap-3">
      <input
        id="accent-color"
        type="color"
        value={accentColor || '#6366f1'}
        oninput={(e) => setAccent((e.target as HTMLInputElement).value)}
        class="w-8 h-8 rounded cursor-pointer border border-border"
      >
      {#if accentColor}
        <button type="button" class="text-sm text-muted-foreground hover:text-fg underline" onclick={() => setAccent('')}>Reset</button>
      {/if}
    </div>
  </div>

  <div>
    <span class="block text-sm font-medium text-fg mb-2">Read-Only</span>
    {#if heldReadOnly}
      <p class="text-sm text-fg mb-2" data-testid="held-read-only">
        Read-only is on: settings kept for "{clusterStore.byId(ctxName)?.name}" from before context ids say so, and they protect every context of that name until you apply or discard them.
        <button type="button" class="underline text-accent" onclick={() => clusterStore.showIssues()}>Open kubeconfig problems</button>
      </p>
    {/if}
    <div class="space-y-2" class:opacity-50={heldReadOnly}>
      <label class="flex items-center gap-2" class:cursor-pointer={!heldReadOnly}>
        <input
          type="checkbox"
          checked={readOnlyOverride}
          disabled={heldReadOnly}
          onchange={(e) => toggleReadOnlyOverride((e.target as HTMLInputElement).checked)}
          class="accent-accent"
        >
        <span class="text-sm text-fg">Override global default</span>
      </label>
      {#if readOnlyOverride}
        <label class="flex items-center gap-2 ml-6" class:cursor-pointer={!heldReadOnly}>
          <input
            type="checkbox"
            checked={readOnlyValue}
            disabled={heldReadOnly}
            onchange={(e) => setReadOnly((e.target as HTMLInputElement).checked)}
            class="accent-accent"
          >
          <span class="text-sm text-fg">Enable read-only mode for this cluster</span>
        </label>
      {:else}
        <p class="text-sm text-muted-foreground ml-6">Using global default</p>
      {/if}
    </div>
  </div>

  <div class="space-y-2" data-testid="tls-verification" {@attach (el) => { if (router.querystring === "tls") el.scrollIntoView({block: "center"}); }}>
    <span class="block text-sm font-medium text-fg">TLS Verification</span>
    <label class="flex items-center gap-2" class:cursor-pointer={!exempt} class:opacity-50={exempt}>
      <input
        type="checkbox"
        checked={exempt || skipTLSVerify}
        disabled={exempt || !loaded}
        onchange={(e) => setSkipTLSVerify((e.target as HTMLInputElement).checked)}
        class="accent-accent"
      >
      <span class="text-sm text-fg">Skip TLS verification for this cluster</span>
    </label>
    <p class="text-sm text-muted-foreground">
      Skipped, whoever is between klados and this cluster can read and change everything, your credentials too: nobody checks that the API server is the right one. If its certificate is refused, the cure is its CA in the kubeconfig (certificate-authority).
    </p>
    {#if exempt}
      <p class="text-sm text-fg">
        The kubeconfig says to skip it (insecure-skip-tls-verify in {context?.clusterSourcePath || context?.sourcePath}), for kubectl too. Take it out there to have the certificate checked.
      </p>
    {/if}
  </div>

  <div>
    <span class="block text-sm font-medium text-fg mb-2">Compact Rows</span>
    <div class="space-y-2">
      <label class="flex items-center gap-2 cursor-pointer">
        <input
          type="checkbox"
          checked={compactOverride}
          onchange={(e) => toggleCompactOverride((e.target as HTMLInputElement).checked)}
          class="accent-accent"
        >
        <span class="text-sm text-fg">Override global default</span>
      </label>
      {#if compactOverride}
        <label class="flex items-center gap-2 cursor-pointer ml-6">
          <input
            type="checkbox"
            checked={compactValue}
            onchange={(e) => setCompact((e.target as HTMLInputElement).checked)}
            class="accent-accent"
          >
          <span class="text-sm text-fg">Enable compact rows for this cluster</span>
        </label>
      {:else}
        <p class="text-sm text-muted-foreground ml-6">Using global default</p>
      {/if}
    </div>
  </div>

  <div>
    <span class="block text-sm font-medium text-fg mb-2">Favorite Namespaces</span>
    <div class="flex gap-2 mb-2">
      <input
        type="text"
        bind:value={newNamespace}
        placeholder="Namespace name"
        class="flex-1 px-3 py-1.5 rounded border border-border bg-surface text-fg text-sm"
        onkeydown={(e) => e.key === 'Enter' && addNamespace()}
      >
      <button type="button" class="px-3 py-1.5 rounded bg-accent text-accent-foreground text-sm hover:opacity-90" onclick={addNamespace}>
        Add
      </button>
    </div>
    {#if favoriteNamespaces.length > 0}
      <div class="flex flex-wrap gap-2">
        {#each favoriteNamespaces as ns}
          <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-surface border border-border text-sm text-fg">
            {ns}
            <button type="button" class="text-muted-foreground hover:text-fg ml-1" onclick={() => removeNamespace(ns)}>&times;</button>
          </span>
        {/each}
      </div>
    {:else}
      <p class="text-sm text-muted-foreground">No favorite namespaces configured.</p>
    {/if}
  </div>

  <section class="space-y-3">
    <h3 class="text-sm font-semibold text-fg">List Loading</h3>
    <p class="text-sm text-muted-foreground">Overrides the General settings for this cluster's lists.</p>
    <div role="radiogroup" aria-label="Metadata first" class="space-y-1">
      <span class="block text-sm font-medium text-fg mb-1">Metadata first</span>
      {#each [["inherit", `Inherit (${globalLoading.metadataFirst ? "On" : "Off"})`], ["on", "On"], ["off", "Off"]] as [value, label] (value)}
        <label class="flex items-center gap-2 cursor-pointer">
          <input type="radio" name="metadata-first" {value} checked={metadataFirst === value} onchange={() => setMetadataFirst(value as typeof metadataFirst)} class="accent-accent">
          <span class="text-sm text-fg">{label}</span>
        </label>
      {/each}
    </div>
    <div role="radiogroup" aria-label="Full sweep" class="space-y-1">
      <span class="block text-sm font-medium text-fg mb-1">Full sweep</span>
      {#each [["inherit", `Inherit (${FULL_SWEEP_LABEL[globalLoading.fullSweep]})`], ...Object.entries(FULL_SWEEP_LABEL)] as [value, label] (value)}
        <label class="flex items-center gap-2 cursor-pointer">
          <input type="radio" name="full-sweep" {value} checked={fullSweep === value} onchange={() => setFullSweep(value as typeof fullSweep)} class="accent-accent">
          <span class="text-sm text-fg">{label}</span>
        </label>
      {/each}
    </div>
  </section>

  <section class="space-y-2">
    <h3 class="text-sm font-semibold text-fg">Metrics</h3>
    <label class="block text-sm font-medium text-fg mb-1">
      Prometheus URL
      <input
        type="text"
        value={prometheusUrl}
        oninput={(e) => { prometheusUrl = (e.target as HTMLInputElement).value; saveSoon(); }}
        onblur={flush}
        placeholder={info?.prometheusUrl && info.prometheusSource === "detected" ? info.prometheusUrl : "https://prometheus.example/api/v1"}
        class="w-full px-3 py-1.5 rounded border border-border bg-surface text-fg text-sm"
      >
    </label>
    <p class="text-xs text-muted">
      {#if info?.prometheusUrl}
        Effective: {info.prometheusUrl} <span class="text-muted">({info.prometheusSource})</span>
      {:else}
        No Prometheus endpoint detected or configured.
      {/if}
    </p>
  </section>

  <section class="space-y-2">
    <h3 class="text-sm font-semibold text-fg">Volume Browser</h3>
    <label class="flex items-center gap-2 cursor-pointer">
      <input
        type="checkbox"
        checked={volumeBrowserOverride}
        onchange={(e) => toggleVolumeBrowserOverride((e.target as HTMLInputElement).checked)}
        class="accent-accent"
      >
      <span class="text-sm text-fg">Override global defaults for this cluster</span>
    </label>
    {#if volumeBrowserOverride}
      <div class="ml-6 mt-2" onfocusout={flush}>
        <VolumeBrowserSettings bind:value={volumeBrowser} onchange={saveVolumeBrowser} />
      </div>
    {:else}
      <p class="text-sm text-muted-foreground ml-6">Using global defaults</p>
    {/if}
  </section>

  <section class="space-y-3 pt-6 border-t border-destructive/30">
    <h3 class="text-sm font-semibold text-destructive">Actions</h3>

    <div class="flex flex-col gap-2">
      <button
        type="button"
        disabled={!isConnected}
        onclick={async () => {
          try {
            await Disconnect(ctxName);
            info = await GetClusterInfo(ctxName);
          } catch (e) {
            notificationStore.error("Failed to disconnect", serverMessage(e));
          }
        }}
        class="self-start px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed"
      >
        Disconnect
      </button>

      {#if canForget}
        <button
          type="button"
          onclick={askToForget}
          class="self-start px-3 py-1.5 text-sm rounded border border-destructive/50 text-destructive hover:bg-destructive/10"
        >
          Forget cluster
        </button>
      {/if}
    </div>
  </section>
</div>

<ConfirmDialog
  bind:open={forgetConfirmOpen}
  title="Forget cluster"
  message={forgets}
  confirmLabel="Forget"
  onconfirm={forget}
/>
