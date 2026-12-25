<script lang="ts">
  import {onDestroy} from "svelte";
  import {Events} from "@wailsio/runtime";
  import {RefreshCw, Trash2, ChevronDown, ChevronRight, FolderOpen} from "lucide-svelte";
  import {
    ListPlugins,
    EnablePlugin,
    DisablePlugin,
    ReloadPluginManual,
    UninstallPlugin,
    InstallPlugin,
    InstallPluginArchive,
    SaveRegistryCredentials,
    AddInsecureRegistry,
    ReviewPlugin,
    AgreeToPlugin,
    DeclinePlugin,
    TrustPluginComponents,
    DevelopPlugin,
    type PluginAnswer,
    type PluginGrant,
    type PluginQuestion,
  } from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
  import {BrowsePluginFile} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte.js";
  import {ConfirmDialog} from "@klados/ui";
  import {notificationStore} from "$lib/stores/notification.svelte.js";
  import {serverMessage} from "$lib/utils/errors";
  import {operationsStore} from "$lib/stores/operations.svelte";
  import PluginOperation from "$lib/components/PluginOperation.svelte";
  import PluginConsent from "$lib/components/PluginConsent.svelte";
  import PluginGrants from "$lib/components/PluginGrants.svelte";
  import {Order} from "$lib/utils/order";

  const OCI_PREFIX_RE = /^oci:\/\//;
  /** How many operations of a plugin are listed. */
  const OPERATIONS = 5;

  interface PluginInfo {
    name: string;
    version: string;
    displayName: string;
    description?: string;
    status: string;
    error?: string;
    conflictWarnings?: string[];
    leavesOut?: string[];
    dir?: string;
    /** What it may do, in klados' words. */
    grants?: PluginGrant[];
    /** False for one from before klados asked. */
    confirmed?: boolean;
    development?: boolean;
    /** How many parts of it are JavaScript of its own, and whether that runs. */
    components?: number;
    componentsRun?: boolean;
    componentsChanged?: boolean;
  }

  let plugins = $state<PluginInfo[]>([]);
  let failed = $derived(plugins.filter((p) => p.status === "errored"));
  let asking = $derived(plugins.filter((p) => p.status === "asks"));
  let question = $state.raw<PluginQuestion | null>(null);
  let agreeing = $state(false);
  let expandedPerms = $state<Record<string, boolean>>({});
  let uninstallTarget = $state<string | null>(null);
  let confirmOpen = $state(false);
  let loadingActions = $state<Record<string, boolean>>({});
  let installing = $state(false);
  let registryRef = $state("");
  let registryLoading = $state(false);
  let registryError = $state("");
  let showAuthForm = $state(false);
  let authHost = $state("");
  let authUsername = $state("");
  let authPassword = $state("");
  let authInsecure = $state(false);

  const order = new Order();

  async function loadPlugins() {
    const newest = order.ask();
    const result = await ListPlugins().catch(() => []);
    if (newest()) {
      plugins = (result ?? []) as PluginInfo[];
    }
  }

  const unsubs = ["plugins:loaded", "events:open"].map((topic) => Events.On(topic, () => loadPlugins()));
  onDestroy(() => {
    for (const u of unsubs) u();
  });

  loadPlugins();

  function statusColor(status: string) {
    switch (status) {
      case "active":
        return "text-green-500";
      case "asks":
        return "text-yellow-500";
      case "disabled":
        return "text-muted";
      case "errored":
        return "text-red-500";
      default:
        return "text-muted";
    }
  }

  async function withLoading(name: string, fn: () => Promise<void>) {
    loadingActions[name] = true;
    try {
      await fn();
    } catch (err) {
      notificationStore.error(`Action failed for "${name}"`, serverMessage(err));
    } finally {
      loadingActions[name] = false;
    }
  }

  async function togglePlugin(p: PluginInfo) {
    await withLoading(p.name, async () => {
      if (p.status === "disabled") {
        await EnablePlugin(p.name);
      } else {
        await DisablePlugin(p.name);
      }
      await loadPlugins();
    });
  }

  /** Goes on with what klados answered: it asks, or it is done. */
  async function take(answer: PluginAnswer) {
    question = answer.question ?? null;
    if (answer.installed) {
      const {name, version, from} = answer.installed;
      notificationStore.success(from ? `Upgraded ${name} from ${from} to ${version}` : `Installed ${name} ${version}`);
    }
    if (!question) {
      await loadPlugins();
    }
  }

  async function agree(components: boolean) {
    if (!question) {
      return;
    }
    agreeing = true;
    try {
      const distrusts = question.components?.trusted && !components;
      await take(await AgreeToPlugin(question.id, components));
      if (distrusts && !question) {
        location.reload();
      }
    } catch (err) {
      question = null;
      notificationStore.error("The plugin was not changed", serverMessage(err));
      await loadPlugins();
    } finally {
      agreeing = false;
    }
  }

  async function decline() {
    const id = question?.id;
    question = null;
    if (id) {
      await DeclinePlugin(id);
    }
  }

  const review = (name: string) => withLoading(name, async () => take(await ReviewPlugin(name)));

  const distrust = (name: string) =>
    withLoading(name, async () => {
      await TrustPluginComponents(name, false);
      // What ran in this window goes on until it is loaded anew.
      location.reload();
    });

  const develop = (name: string, on: boolean) =>
    withLoading(name, async () => {
      await DevelopPlugin(name, on);
      await loadPlugins();
    });

  async function reloadPlugin(name: string) {
    await withLoading(name, async () => {
      await ReloadPluginManual(name);
    });
  }

  async function confirmUninstall() {
    if (!uninstallTarget) {
      return;
    }
    const name = uninstallTarget;
    uninstallTarget = null;
    await withLoading(name, async () => {
      await UninstallPlugin(name);
      await loadPlugins();
    });
  }

  async function installFromRegistry() {
    const ref = registryRef.startsWith("oci://") ? registryRef : `oci://${registryRef}`;
    registryLoading = true;
    registryError = "";
    try {
      const answer = await InstallPlugin(ref);
      registryRef = "";
      showAuthForm = false;
      await take(answer);
    } catch (err: unknown) {
      if (err instanceof Error && err.message.includes("authentication required")) {
        authHost = ref.replace(OCI_PREFIX_RE, "").split("/")[0];
        showAuthForm = true;
      } else {
        registryError = err instanceof Error ? err.message : String(err);
      }
    } finally {
      registryLoading = false;
    }
  }

  async function submitCredentials() {
    const ref = registryRef.startsWith("oci://") ? registryRef : `oci://${registryRef}`;
    registryLoading = true;
    try {
      await SaveRegistryCredentials(authHost, authUsername, authPassword);
      if (authInsecure) {
        await AddInsecureRegistry(authHost);
      }
      const answer = await InstallPlugin(ref);
      showAuthForm = false;
      authUsername = "";
      authPassword = "";
      authInsecure = false;
      registryRef = "";
      await take(answer);
    } catch (err: unknown) {
      if (err instanceof Error && err.message.includes("authentication required")) {
        registryError = "Credentials rejected — verify and try again";
      } else {
        registryError = err instanceof Error ? err.message : String(err);
      }
    } finally {
      registryLoading = false;
    }
  }

  let pluginFileInput = $state<HTMLInputElement>();

  // Desktop: native open dialog → install by path (like pre-split).
  // Web: hidden file input → upload the archive bytes.
  async function installPlugin() {
    if (!capabilitiesStore.nativeDialogs) {
      pluginFileInput?.click();
      return;
    }
    installing = true;
    try {
      const path = await BrowsePluginFile();
      if (!path) {
        return;
      }
      await take(await InstallPlugin(path));
    } catch (err) {
      notificationStore.error("Install failed", serverMessage(err));
    } finally {
      installing = false;
    }
  }

  async function onPluginFileChosen(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) {
      return;
    }
    installing = true;
    try {
      const data = new Uint8Array(await file.arrayBuffer());
      await take(await InstallPluginArchive(data, file.name));
    } catch (err) {
      notificationStore.error("Install failed", serverMessage(err));
    } finally {
      installing = false;
      input.value = "";
    }
  }
</script>

<div class="flex flex-col h-full overflow-auto">
  <div class="flex items-center gap-2 px-6 py-4 border-b border-border">
    <h1 class="text-lg font-semibold">Plugins</h1>
    {#if plugins.length > 0}
      <span class="text-xs bg-surface px-2 py-0.5 rounded-full border border-border text-muted"> {plugins.length} </span>
    {/if}
    <div class="ml-auto">
      <input
        type="file"
        accept=".gz,.tar,.oci.tar.gz,.oci.tar,application/gzip"
        class="hidden"
        bind:this={pluginFileInput}
        onchange={onPluginFileChosen}
      >
      <button
        type="button"
        onclick={installPlugin}
        disabled={installing}
        class="flex items-center gap-1.5 text-xs px-3 py-1.5 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
        title="Install plugin from .oci.tar.gz archive"
      >
        <FolderOpen size={13} />
        {installing ? 'Installing…' : 'Install Plugin'}
      </button>
    </div>
  </div>

  <div class="px-6 py-4 border-b border-border flex flex-col gap-3">
    <p class="text-sm font-medium">Install from registry</p>
    <div class="flex gap-2">
      <input
        type="text"
        bind:value={registryRef}
        placeholder="ghcr.io/owner/plugin:v1"
        disabled={registryLoading}
        class="flex-1 text-xs px-3 py-1.5 rounded border border-border bg-surface focus:outline-none focus:ring-1 focus:ring-accent disabled:opacity-50"
        onkeydown={(e) => e.key === 'Enter' && installFromRegistry()}
      >
      <button
        type="button"
        onclick={installFromRegistry}
        disabled={registryLoading || !registryRef}
        class="text-xs px-3 py-1.5 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
      >
        {registryLoading ? 'Installing…' : 'Install'}
      </button>
    </div>

    {#if registryError}
      <p class="text-xs text-red-500">{registryError}</p>
    {/if}

    {#if showAuthForm}
      <div class="flex flex-col gap-2 border border-border rounded-lg p-3 bg-surface text-xs">
        <p class="text-muted">Authentication required for <span class="text-fg font-mono">{authHost}</span></p>
        <input
          type="text"
          bind:value={authUsername}
          placeholder="Username"
          class="px-2 py-1 rounded border border-border bg-surface focus:outline-none"
        >
        <input
          type="password"
          bind:value={authPassword}
          placeholder="Password or token"
          class="px-2 py-1 rounded border border-border bg-surface focus:outline-none"
        >
        <label class="flex items-center gap-2 cursor-pointer">
          <input type="checkbox" bind:checked={authInsecure}>
          Insecure (HTTP)
        </label>
        <button
          type="button"
          onclick={submitCredentials}
          disabled={registryLoading}
          class="self-start px-3 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
        >
          Save & Retry
        </button>
      </div>
    {/if}
  </div>

  <div class="flex-1 px-6 py-4">
    {#if plugins.length === 0}
      <div class="flex flex-col items-center justify-center py-16 text-muted text-sm gap-2">
        <p>No plugins installed.</p>
        <p class="text-xs">Add plugin directories to the plugins folder to get started.</p>
      </div>
    {:else}
      {#if failed.length > 0}
        <div role="alert" class="mb-3 rounded-lg border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs">
          <p class="font-medium text-red-500">
            {failed.length === 1 ? "1 plugin is" : `${failed.length} plugins are`} switched off because of an error.
          </p>
          <p class="text-muted mt-0.5">The message on each one says what to do; reload it with its reload button once that is done.</p>
        </div>
      {/if}
      {#if asking.length > 0}
        <div role="alert" class="mb-3 rounded-lg border border-yellow-500/40 bg-yellow-500/10 px-4 py-3 text-xs">
          <p class="font-medium">
            {asking.length === 1 ? "1 plugin is" : `${asking.length} plugins are`} off until you agree to what {asking.length === 1 ? "it" : "they"} may do.
          </p>
        </div>
      {/if}
      <div class="flex flex-col gap-3">
        {#each plugins as plugin (plugin.name)}
          <div
            class="border {plugin.status === 'errored' ? 'border-red-500/50' : 'border-border'} rounded-lg bg-surface overflow-hidden"
            data-plugin={plugin.name}
            data-plugin-status={plugin.status}
          >
            <!-- Header row -->
            <div class="flex items-start gap-3 px-4 py-3">
              <div class="flex-1 min-w-0">
                <div class="flex items-center gap-2 flex-wrap">
                  <span class="font-medium text-sm">{plugin.displayName || plugin.name}</span>
                  {#if plugin.displayName && plugin.displayName !== plugin.name}
                    <span class="text-xs text-muted font-mono" title="Its name, which klados puts at what it adds">{plugin.name}</span>
                  {/if}
                  {#if plugin.version}
                    <span class="text-xs text-muted">v{plugin.version}</span>
                  {/if}
                  <span class="text-xs font-medium {statusColor(plugin.status)} capitalize"> {plugin.status === "asks" ? "Off until you agree" : plugin.status} </span>
                  {#if plugin.status === "active" && plugin.confirmed === false}
                    <span class="text-xs rounded border border-border px-1 text-muted" title="It was installed before klados asked for your consent">Not confirmed</span>
                  {/if}
                  {#if plugin.development}
                    <span class="text-xs rounded border border-border px-1 text-muted" title="klados asks nothing when its files change on disk">Development</span>
                  {/if}
                </div>
                {#if plugin.description}
                  <p class="text-xs text-muted mt-0.5 truncate">{plugin.description}</p>
                {/if}
                {#if plugin.error && plugin.status === 'errored'}
                  <p class="text-xs text-red-500 mt-1 font-mono break-all">{plugin.error}</p>
                {/if}
                {#if plugin.error && plugin.status === 'asks'}
                  <p class="text-xs mt-1">{plugin.error}</p>
                {/if}
                {#if plugin.componentsRun}
                  <p class="text-xs text-destructive mt-1" data-plugin-components="run">
                    This plugin's UI runs with full access to klados: {plugin.components === 1 ? "a part" : `${plugin.components} parts`} of it {plugin.components === 1 ? "is" : "are"} JavaScript that nothing limits.
                  </p>
                {:else if plugin.components && plugin.status === "active"}
                  <p class="text-xs text-muted mt-1" data-plugin-components="off">
                    {plugin.componentsChanged ? "Its JavaScript is off, as it is not what you trusted." : "Its JavaScript is off."}
                    {plugin.components === 1 ? "A part" : `${plugin.components} parts`} of its UI {plugin.components === 1 ? "is" : "are"} missing.
                  </p>
                {/if}
                {#each plugin.leavesOut ?? [] as line}
                  <p class="text-xs text-muted mt-1 break-words" data-plugin-leaves-out>{line}</p>
                {/each}
                {#if plugin.conflictWarnings && plugin.conflictWarnings.length > 0}
                  <div class="mt-1 flex flex-col gap-0.5">
                    {#each plugin.conflictWarnings as warning}
                      <p class="text-xs text-yellow-500">⚠ {warning}</p>
                    {/each}
                  </div>
                {/if}
                {#each operationsStore.list.filter((op) => op.plugin === plugin.name).slice(0, OPERATIONS) as op (op.id)}
                  <div class="mt-1 max-w-md"><PluginOperation {op} /></div>
                {/each}
              </div>

              <!-- Actions -->
              <div class="flex items-center gap-1 shrink-0">
                {#if plugin.status === "asks" || (plugin.status === "active" && plugin.confirmed === false)}
                  <button
                    type="button"
                    onclick={() => review(plugin.name)}
                    disabled={loadingActions[plugin.name]}
                    class="text-xs px-2 py-1 rounded border border-border bg-surface-hover font-medium hover:opacity-90 transition-opacity disabled:opacity-50"
                  >
                    Look and agree…
                  </button>
                {/if}
                <!-- Enable/Disable toggle -->
                <button
                  type="button"
                  onclick={() => togglePlugin(plugin)}
                  disabled={loadingActions[plugin.name]}
                  class="text-xs px-2 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
                  title={plugin.status === 'disabled' ? 'Enable plugin' : 'Disable plugin'}
                >
                  {plugin.status === 'disabled' ? 'Enable' : 'Disable'}
                </button>

                <!-- Reload button -->
                <button
                  type="button"
                  onclick={() => reloadPlugin(plugin.name)}
                  disabled={loadingActions[plugin.name]}
                  class="p-1.5 rounded hover:bg-surface-hover transition-colors text-muted hover:text-fg disabled:opacity-50"
                  title="Reload plugin"
                  aria-label="Reload {plugin.name}"
                >
                  <RefreshCw size={14} />
                </button>

                <!-- Uninstall button -->
                <button
                  type="button"
                  onclick={() => { uninstallTarget = plugin.name; confirmOpen = true }}
                  disabled={loadingActions[plugin.name]}
                  class="p-1.5 rounded hover:bg-surface-hover transition-colors text-muted hover:text-destructive disabled:opacity-50"
                  title="Uninstall plugin"
                  aria-label="Uninstall {plugin.name}"
                >
                  <Trash2 size={14} />
                </button>
              </div>
            </div>

            <!-- Permission summary (expandable) -->
            <div class="border-t border-border">
              <button
                type="button"
                onclick={() => (expandedPerms[plugin.name] = !expandedPerms[plugin.name])}
                class="w-full flex items-center gap-1 px-4 py-1.5 text-xs text-muted hover:bg-surface-hover transition-colors text-left"
              >
                {#if expandedPerms[plugin.name]}
                  <ChevronDown size={12} />
                {:else}
                  <ChevronRight size={12} />
                {/if}
                Permissions
              </button>
              {#if expandedPerms[plugin.name]}
                <div class="px-4 pb-3 text-xs text-muted space-y-2">
                  <PluginGrants grants={plugin.grants ?? []} />
                  {#if plugin.components && plugin.status === "active"}
                    <button
                      type="button"
                      onclick={() => (plugin.componentsRun ? distrust : review)(plugin.name)}
                      disabled={loadingActions[plugin.name]}
                      class="text-xs px-2 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
                    >
                      {plugin.componentsRun ? "Turn its JavaScript off" : "Trust its JavaScript…"}
                    </button>
                  {/if}
                  {#if plugin.status !== "errored" && plugin.status !== "asks" || plugin.development}
                    <label class="flex items-start gap-2">
                      <input
                        type="checkbox"
                        class="mt-0.5"
                        checked={plugin.development ?? false}
                        disabled={loadingActions[plugin.name]}
                        onchange={(e) => develop(plugin.name, e.currentTarget.checked)}
                      >
                      <span>
                        I develop this plugin: run it whatever its files on this computer come to ask for, without asking me. Whoever can change its folder can then do all that a plugin can.
                      </span>
                    </label>
                  {/if}
                  {#if plugin.dir}
                    <p class="mt-1 font-mono text-muted/60 truncate" title={plugin.dir}>{plugin.dir}</p>
                  {/if}
                </div>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

<ConfirmDialog
  bind:open={confirmOpen}
  title="Uninstall plugin"
  message={`Are you sure you want to uninstall "${uninstallTarget ?? ''}"? This will delete the plugin directory and cannot be undone.`}
  confirmLabel="Uninstall"
  onconfirm={confirmUninstall}
/>

{#if question}
  <PluginConsent {question} busy={agreeing} onagree={agree} ondecline={decline} />
{/if}
