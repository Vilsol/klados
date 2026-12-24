<script lang="ts">
  import {onMount} from "svelte";
  import {
    GetConfig,
    SetTheme,
    SetFontSize,
    SetStartupBehavior,
    SetTerminalWebGL,
    SetVolumeBrowser,
    SetRealtimeLoading,
  } from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
  import {ShowLogFile} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import type {VolumeBrowserConfig as VBConfig} from "$lib/stores/preferences.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";
  import VolumeBrowserSettings from "./VolumeBrowserSettings.svelte";
  import {Combobox, copyText} from "@klados/ui";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";

  let theme = $state<string>("system");
  // While none is set, it is the browser's.
  let fontSize = $state<number>(Math.round(Number.parseFloat(getComputedStyle(document.documentElement).fontSize)) || 16);
  let startupBehavior = $state<string>("last");
  let startupCluster = $state<string>("");
  let terminalWebGL = $state<boolean>(false);
  let volumeBrowser = $state<VBConfig>({
    image: "alpine:edge",
    mountPath: "/mnt/volume",
    orphanCleanupOnStartup: "prompt",
  });
  type FullSweep = "always" | "onDemand" | "auto";
  let metadataFirst = $state(false);
  let fullSweep = $state<FullSweep>("always");

  onMount(() => {
    (async () => {
      const config = await GetConfig();
      if (config) {
        theme = config.theme || "system";
        fontSize = config.fontSize || fontSize;
        startupBehavior = config.startupBehavior || "last";
        startupCluster = config.startupCluster || "";
        terminalWebGL = config.terminalWebGL ?? false;
        if (config.volumeBrowser) {
          volumeBrowser = config.volumeBrowser as VBConfig;
        }
        seedLoading(config);
      }
    })();
  });

  function seedLoading(config: {realtime?: {loading?: {metadataFirst?: boolean; fullSweep?: string}}} | null) {
    const loading = config?.realtime?.loading;
    metadataFirst = loading?.metadataFirst ?? false;
    fullSweep = loading?.fullSweep === "onDemand" || loading?.fullSweep === "auto" ? loading.fullSweep : "always";
  }

  function setLoading(next: {metadataFirst: boolean; fullSweep: FullSweep}) {
    metadataFirst = next.metadataFirst;
    fullSweep = next.fullSweep;
    SetRealtimeLoading(next).catch(async (e: unknown) => {
      notificationStore.error("Failed to save list loading settings", serverMessage(e));
      try {
        seedLoading(await GetConfig());
      } catch {
        // The controls keep the value; the toast already says it was not saved.
      }
    });
  }

  function saveVolumeBrowser(next: VBConfig) {
    volumeBrowser = next;
    SetVolumeBrowser(next as never);
  }

  function setTheme(value: string) {
    theme = value;
    SetTheme(value);
  }

  function setFontSize(value: number) {
    fontSize = value;
    SetFontSize(value);
  }

  function setStartup(behavior: string) {
    startupBehavior = behavior;
    SetStartupBehavior(behavior, startupCluster);
  }

  function setStartupCluster(cluster: string) {
    startupCluster = cluster;
    SetStartupBehavior(startupBehavior, cluster);
  }

  // The stored startup cluster is an id, a held name, or a name typed before
  // contexts had ids; the picker offers the listed contexts by id.
  const startupId = $derived(startupCluster ? clusterStore.migrateRef(startupCluster) : "");
  const startupOptions = $derived.by(() => {
    const options = clusterStore.contexts.map((c) => ({value: c.id, label: c.displayName || c.name}));
    if (startupId && !clusterStore.byId(startupId)) {
      const ambiguous = clusterStore.match(startupId).kind === "ambiguous";
      options.unshift({
        value: startupId,
        label: ambiguous ? `Several clusters are called “${startupId}”: pick one` : "A cluster that is not listed now",
      });
    }
    return options;
  });

  function setTerminalWebGL(enabled: boolean) {
    terminalWebGL = enabled;
    SetTerminalWebGL(enabled);
  }

  function showLogFile() {
    ShowLogFile().catch((e: unknown) => notificationStore.error("Could not open the folder", serverMessage(e)));
  }

  async function copyLogPath() {
    await copyText(capabilitiesStore.logFile);
    notificationStore.push("Path copied", "success");
  }
</script>

<div class="max-w-2xl space-y-8">
  <div>
    <h2 class="text-base font-medium text-fg mb-4">Theme</h2>
    <div class="flex gap-2">
      {#each [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']] as [ value, label ]}
        <button
          type="button"
          class="px-3 py-1.5 rounded text-sm {theme === value ? 'bg-accent text-accent-foreground' : 'border border-border text-fg hover:bg-surface-hover'}"
          onclick={() => setTheme(value)}
        >
          {label}
        </button>
      {/each}
    </div>
  </div>

  <div>
    <h2 class="text-base font-medium text-fg mb-4">Font Size</h2>
    <div class="flex items-center gap-4">
      <input
        type="range"
        min="10"
        max="24"
        step="1"
        value={fontSize}
        oninput={(e) => setFontSize(Number((e.target as HTMLInputElement).value))}
        class="flex-1 accent-accent"
      >
      <span class="text-sm text-fg w-8 text-right">{fontSize}px</span>
    </div>
  </div>

  <div>
    <h2 class="text-base font-medium text-fg mb-4">Startup Behavior</h2>
    <div class="space-y-2">
      {#each [['last', 'Reconnect to last session'], ['chooser', 'Show cluster chooser'], ['specific', 'Connect to specific cluster']] as [ value, label ]}
        <label class="flex items-center gap-2 cursor-pointer">
          <input type="radio" name="startup" checked={startupBehavior === value} onchange={() => setStartup(value)} class="accent-accent">
          <span class="text-sm text-fg">{label}</span>
        </label>
      {/each}

      {#if startupBehavior === 'specific'}
        <div class="mt-2 w-full" data-startup-cluster>
          <Combobox
            options={startupOptions}
            value={startupId}
            placeholder="Pick a cluster"
            searchPlaceholder="Search clusters…"
            size="sm"
            onValueChange={setStartupCluster}
          />
        </div>
      {/if}
    </div>
    {#if capabilitiesStore.portForwarding}
      <p class="text-sm text-muted mt-2">Clusters with a port-forward that you left running are connected too, and not opened.</p>
    {/if}
  </div>

  <div>
    <h2 class="text-base font-medium text-fg mb-4">Terminal</h2>
    <label class="flex items-center gap-2 cursor-pointer">
      <input
        type="checkbox"
        checked={terminalWebGL}
        onchange={(e) => setTerminalWebGL((e.target as HTMLInputElement).checked)}
        class="accent-accent"
      >
      <span class="text-sm text-fg">Use WebGL renderer for terminal</span>
    </label>
    <p class="text-sm text-muted-foreground mt-1">May make output faster. Without WebGL2 the terminal is drawn as before.</p>
  </div>

  <div>
    <h2 class="text-base font-medium text-fg mb-4">Experimental</h2>
    <label class="flex items-center gap-2 cursor-pointer">
      <input
        type="checkbox"
        checked={metadataFirst}
        onchange={(e) => setLoading({metadataFirst: (e.target as HTMLInputElement).checked, fullSweep})}
        class="accent-accent"
      >
      <span class="text-sm text-fg">Metadata first</span>
    </label>
    <p class="text-sm text-muted-foreground mt-1">
      Lists load names, labels and ages first, then the rest of each object. Rows appear sooner on large clusters. Each cluster can override this.
    </p>
    <div role="radiogroup" aria-label="Full sweep" class="space-y-2 mt-3">
      <span class="block text-sm text-fg">Full sweep after metadata</span>
      {#each [["always", "Always", "Load the rest of every object right after the names"], ["onDemand", "On demand", "Only when you click Load details, sort or filter by a detail column, or export"], ["auto", "Auto", "Always, except for kinds with more than 50,000 objects, which load on demand"]] as [value, label, hint] (value)}
        <div>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              type="radio"
              name="full-sweep"
              {value}
              checked={fullSweep === value}
              onchange={() => setLoading({metadataFirst, fullSweep: value as FullSweep})}
              aria-describedby="full-sweep-{value}-hint"
              class="accent-accent"
            >
            <span class="text-sm text-fg">{label}</span>
          </label>
          <p id="full-sweep-{value}-hint" class="text-xs text-muted ml-6">{hint}</p>
        </div>
      {/each}
    </div>
  </div>

  <div>
    <h2 class="text-base font-medium text-fg mb-4">Volume Browser</h2>
    <VolumeBrowserSettings bind:value={volumeBrowser} onchange={saveVolumeBrowser} />
  </div>

  {#if capabilitiesStore.logFile}
    <div>
      <h2 class="text-base font-medium text-fg mb-4">Log File</h2>
      <p class="font-mono text-xs text-fg break-all">{capabilitiesStore.logFile}</p>
      <p class="text-sm text-muted-foreground mt-1">
        What klados did and what failed, to attach to a bug report. klados leaves out credentials and the values of Secrets, but the log names your
        clusters, their addresses, namespaces, objects and files, and has whatever plugins log. Read it before you share it.
      </p>
      <div class="flex gap-2 mt-3">
        <button type="button" class="px-3 py-1.5 rounded text-sm border border-border text-fg hover:bg-surface-hover" onclick={showLogFile}>Open folder</button>
        <button type="button" class="px-3 py-1.5 rounded text-sm border border-border text-fg hover:bg-surface-hover" onclick={copyLogPath}>Copy path</button>
      </div>
    </div>
  {/if}
</div>
