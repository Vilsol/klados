<script lang="ts">
  import {Dialog} from "bits-ui";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {Search} from "lucide-svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import {slotRegistry, type PermsSummary} from "$lib/plugins/slots.svelte.js";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
  import {pageCommands} from "$lib/stores/page-commands.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {focusedPVC} from "$lib/utils/focusedPVC";
  import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";
  import {contextLabel, contextOfPath, kubeconfigName} from "$lib/stores/context-refs";
  import type {TemplateEntry} from "$lib/plugins/template-entry";
  import type {PanelAt} from "$lib/plugins/panels/handlers";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {windowAt} from "$lib/plugins/panels/window-at";
  import {focusedObject} from "$lib/utils/focusedPVC";
  import {tick, untrack} from "svelte";
  import {SvelteSet} from "svelte/reactivity";

  let {open = $bindable(false)}: {open: boolean} = $props();

  let query = $state("");
  // The cluster plugin commands act on: the one on screen when the palette
  // opened. The viewed cluster outlives its pages (the cluster list,
  // settings, plugins), so it counts only while the route shows it.
  let pinned = $state<string | null>(null);

  function clusterOnScreen(): string | null {
    const ctx = clusterStore.activeContext;
    const route = contextOfPath(window.location.hash.replace(/^#/, ""));
    return ctx && route?.prefix === "/c/" && route.ref === ctx ? ctx : null;
  }
  // By id, as the items change under it: a cluster connects, a command arrives.
  let selectedId = $state<string | null>(null);
  let inputEl: HTMLInputElement;

  interface PaletteItem {
    id: string;
    label: string;
    subtitle?: string;
    category: string;
    action: () => void;
    /** More words that find it. */
    keywords?: string[];
    /** klados' word on what it changes with the click. */
    hint?: string;
    /** A command template, shown by its panel for where at is. */
    command?: {entry: TemplateEntry; at: PanelAt};
  }

  /** What the user has chosen, for when the palette is gone. */
  let after: (() => void) | undefined;

  /** Commands that their panels say are not for this cluster. */
  const absent = new SvelteSet<string>();
  /** The command that the user has chosen, until it runs or says why it does not. */
  let wanted = $state.raw<string | null>(null);
  /** The command whose object the user picks, those on offer, and the one picked. */
  let picking = $state.raw<TemplateEntry | null>(null);
  let objects = $state.raw<{namespace: string; name: string}[]>([]);
  let picked = $state.raw<PanelAt | null>(null);

  const mayWrite = (perms: PermsSummary) => perms.exec || perms.resources?.some((r) => r.verbs?.some((v) => !["get", "list", "watch"].includes(v)));
  const kindOf = (gvr: string) => descriptorRegistry.get(gvr)?.kind || (gvr.split(".").at(-1) ?? gvr);

  function commandItem(entry: TemplateEntry, at: PanelAt): PaletteItem {
    const id = `${entry.key} ${at.namespace}/${at.name}`;
    return {
      id,
      label: entry.label || entry.id,
      subtitle: [entry.plugin, at.name || clusterStore.label(at.context)].join(" · "),
      category: "Plugins",
      keywords: entry.keywords,
      command: {entry, at},
      action: () => {
        wanted = id;
      },
    };
  }

  function pick(entry: TemplateEntry | null) {
    picking = entry;
    picked = null;
    wanted = null;
    objects = [];
    query = "";
    inputEl?.focus();
  }

  function pickItems(entry: TemplateEntry, context: string): PaletteItem[] {
    if (picked) {
      return [commandItem(entry, picked)];
    }
    const focused = focusedObject(entry.gvr);
    const inView = focused?.contextName === context && focused.name.includes(query.trim()) ? focused : undefined;
    const item = ({namespace, name}: {namespace: string; name: string}): PaletteItem => ({
      id: `pick:${namespace}/${name}`,
      label: name,
      subtitle: name === inView?.name && namespace === inView.namespace ? [namespace, "in view"].filter(Boolean).join(" · ") : namespace,
      category: `${kindOf(entry.gvr)} for “${entry.label || entry.id}”`,
      action: () => {
        picked = {context, gvr: entry.gvr, namespace, name};
        commandItem(entry, picked).action();
      },
    });
    const others = objects.filter((o) => !(inView && o.name === inView.name && o.namespace === inView.namespace));
    return [...(inView ? [inView] : []), ...others].map(item);
  }

  function buildItems(): PaletteItem[] {
    const items: PaletteItem[] = pageCommands().map(({id, label, run}) => ({
      id: `page:${id}`,
      label,
      category: "This page",
      action: () => {
        after = run;
        open = false;
      },
    }));
    const ctx = clusterStore.activeContext;
    const ctxLabel = clusterStore.label(ctx);

    if (ctx) {
      for (const desc of descriptorRegistry.list()) {
        items.push({
          id: `nav:${ctx}:${desc.gvr}`,
          label: desc.kind || desc.resource,
          subtitle: `${ctxLabel} · ${desc.gvr}`,
          category: "Navigate",
          action: () => {
            push(paths.list(ctx, desc.gvr));
            open = false;
          },
        });
      }

      for (const r of descriptorRegistry.listDiscoveryGVRs()) {
        const parts = r.gvr.split(".");
        const version = parts.at(-2) ?? "";
        const groupRaw = parts.slice(0, -2).join(".");
        const groupLabel = groupRaw === "core" ? "core" : (groupRaw || "core");
        items.push({
          id: `nav-crd:${ctx}:${r.gvr}`,
          label: r.kind || parts.at(-1) || r.gvr,
          subtitle: `${ctxLabel} · ${groupLabel}/${version}`,
          category: "Custom Resources",
          action: () => {
            push(paths.list(ctx, r.gvr));
            open = false;
          },
        });
      }

      items.push({
        id: `cluster:overview:${ctx}`,
        label: "Cluster Overview",
        subtitle: ctxLabel,
        category: "Navigate",
        action: () => {
          push(paths.cluster(ctx));
          open = false;
        },
      });

      items.push({
        id: `events:${ctx}`,
        label: "Event Stream",
        subtitle: ctxLabel,
        category: "Navigate",
        action: () => {
          push(paths.events(ctx));
          open = false;
        },
      });

      items.push({
        id: "create:resource",
        label: "Create Resource",
        subtitle: "Open template picker",
        category: "Actions",
        action: () => {
          open = false;
          createResourceStore.openDialog({context: ctx});
        },
      });

      items.push({
        id: "apply:manifest",
        label: "Apply Manifest",
        subtitle: "Apply multi-document YAML",
        category: "Actions",
        action: () => {
          open = false;
          applyManifestStore.openDialog({context: ctx});
        },
      });

      if (clusterStore.canMutate()) {
        items.push({
          id: "volume:browse",
          label: "Browse Volume",
          subtitle: "Open the selected PVC in a volume browser",
          category: "Actions",
          action: () => {
            open = false;
            if (!clusterStore.canMutate()) {
              notificationStore.push("Cluster is read-only", "error");
              return;
            }
            const pvc = focusedPVC();
            if (!pvc) {
              notificationStore.push("Select a PVC to browse its volume", "info");
              return;
            }
            void volumeBrowserStore.spawn(pvc.contextName, pvc.namespace, pvc.name, {forceDialog: true});
          },
        });
      }
    }

    for (const c of clusterStore.contexts) {
      const status = clusterStore.connectionStatus[c.id] ?? "disconnected";
      if (status !== "connected") {
        items.push({
          id: `connect:${c.id}`,
          label: `Connect to ${contextLabel(c)}`,
          subtitle: kubeconfigName(c) || undefined,
          category: "Clusters",
          action: async () => {
            open = false;
            await clusterStore.connect(c.id);
          },
        });
      }
    }

    // A plugin command acts on the cluster on screen when the palette
    // opened, named on its row; none is offered without one.
    const target = pinned;
    if (target) {
      for (const cmd of slotRegistry.getCommands()) {
        items.push({
          id: `plugin:${cmd.pluginName}:${cmd.id}`,
          label: cmd.label,
          subtitle: `${cmd.pluginName} · ${clusterStore.label(target)}`,
          category: "Plugins",
          hint: mayWrite(cmd.perms) ? "The plugin's program may change the cluster at once" : undefined,
          action: () => {
            open = false;
            if (!clusterStore.byId(target)) {
              notificationStore.error(`Plugin "${cmd.pluginName}" did not run`, CONTEXT_GONE_MESSAGE);
              return;
            }
            cmd.action(target);
          },
        });
      }
      for (const entry of slotRegistry.getTemplates("command")) {
        const item = commandItem(entry, windowAt(target));
        items.push(entry.picker ? {...item, command: undefined, label: `${item.label}…`, action: () => pick(entry)} : item);
      }
    }

    return items;
  }

  const filtered = $derived.by(() => {
    if (picking && pinned) {
      return pickItems(picking, pinned);
    }
    const all = buildItems().filter((i) => !absent.has(i.id));
    if (!query.trim()) {
      return all.slice(0, 20);
    }
    const q = query.toLowerCase();
    return all.filter((i) => i.label.toLowerCase().includes(q) || [i.subtitle ?? "", ...(i.keywords ?? [])].some((w) => w.toLowerCase().includes(q))).slice(0, 20);
  });

  $effect(() => {
    if (open) {
      pinned = untrack(clusterOnScreen);
      picking = null;
      picked = null;
      wanted = null;
      absent.clear();
      query = "";
      // Focus input after dialog opens
      requestAnimationFrame(() => inputEl?.focus());
    }
  });

  $effect(() => {
    void [open, query, picking];
    selectedId = null;
  });

  function select(idx: number) {
    selectedId = flatItems[Math.max(0, Math.min(idx, flatItems.length - 1))]?.id ?? null;
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      select(selectedIndex + 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      select(selectedIndex - 1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      flatItems[selectedIndex]?.action();
    } else if (e.key === "Escape") {
      open = false;
    } else if (e.key === "Backspace" && picking && !query) {
      e.preventDefault();
      pick(null);
    }
  }

  // The option that the arrow keys lead to may be out of sight.
  let listEl = $state<HTMLElement>();
  $effect(() => {
    void selectedIndex;
    tick().then(() => listEl?.querySelector("[aria-selected=true]")?.scrollIntoView?.({block: "nearest"}));
  });

  const CATEGORY_ORDER = ["This page", "Navigate", "Custom Resources", "Actions", "Clusters", "Plugins"] as const;

  // Group items by category for display
  const grouped = $derived.by(() => {
    const byCategory = new Map<string, PaletteItem[]>();
    for (const item of filtered) {
      const arr = byCategory.get(item.category) ?? [];
      arr.push(item);
      byCategory.set(item.category, arr);
    }
    const ordered: [string, PaletteItem[]][] = [];
    for (const cat of CATEGORY_ORDER) {
      const arr = byCategory.get(cat);
      if (arr && arr.length > 0) ordered.push([cat, arr]);
    }
    for (const [cat, arr] of byCategory) {
      if (!CATEGORY_ORDER.includes(cat as (typeof CATEGORY_ORDER)[number])) {
        ordered.push([cat, arr]);
      }
    }
    return ordered;
  });

  // In the order on screen, which the arrow keys follow.
  const flatItems = $derived(grouped.flatMap(([, items]) => items));
  const selectedIndex = $derived(Math.max(0, flatItems.findIndex((i) => i.id === selectedId)));
</script>

{#snippet option(item: PaletteItem, idx: number, off?: string, busy = false)}
  <button
    type="button"
    role="option"
    id="palette-option-{idx}"
    aria-selected={idx === selectedIndex}
    aria-disabled={off ? "true" : undefined}
    aria-busy={busy ? "true" : undefined}
    class="w-full text-left px-3 py-2 flex items-center gap-3 hover:bg-surface-hover transition-colors {idx === selectedIndex ? 'bg-surface-hover' : ''} {off ? 'text-muted cursor-not-allowed' : ''}"
    onclick={item.action}
    onmouseenter={() => select(idx)}
  >
    <span class="text-sm flex-1 min-w-0">
      <span dir="auto" class="block truncate">{item.label}</span>
      {#if off}
        <span dir="auto" class="block text-xs truncate" title={off}>{off}</span>
      {:else if item.hint}
        <span class="block text-xs text-muted truncate" title={item.hint}>{item.hint}</span>
      {/if}
    </span>
    {#if item.subtitle}
      <span class="text-xs text-muted truncate max-w-[200px]">{item.subtitle}</span>
    {/if}
  </button>
{/snippet}

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/60 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-[20%] -translate-x-1/2 z-50 w-[560px] max-w-[92vw] bg-surface border border-border rounded-xl shadow-2xl overflow-hidden"
      onkeydown={onKeydown}
      onCloseAutoFocus={(e) => {
        const before = document.activeElement;
        after?.();
        after = undefined;
        if (document.activeElement !== before) {
          e.preventDefault();
        }
      }}
    >
      <div class="flex items-center gap-2 px-4 py-3 border-b border-border">
        <Search size={16} class="text-muted shrink-0" />
        <input
          bind:this={inputEl}
          bind:value={query}
          placeholder={picking ? `Which ${kindOf(picking.gvr)}?` : "Search resources, navigate, run actions…"}
          class="flex-1 bg-transparent text-sm outline-none placeholder:text-muted"
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-results"
          aria-activedescendant={flatItems.length > 0 ? `palette-option-${selectedIndex}` : undefined}
          aria-label="Command palette search"
        >
        <kbd class="text-xs text-muted bg-bg border border-border rounded px-1.5 py-0.5">Esc</kbd>
      </div>

      <div class="max-h-96 overflow-y-auto py-1" role="listbox" id="palette-results" aria-label="Results" bind:this={listEl}>
        {#if picking && !picked && pinned}
          {@const r = renderer.use()}
          {#if r}
            <r.PickObject
              context={pinned}
              gvr={picking.gvr}
              namespaces={clusterStore.getSelectedNamespaces(pinned)}
              {query}
              onobjects={(o) => {
                objects = o;
              }}
            />
          {/if}
        {:else if filtered.length === 0}
          <p class="text-sm text-muted text-center py-8">No results</p>
        {/if}
        {#if filtered.length > 0}
          {#each grouped as [ category, items ] (category)}
            <div>
              <div class="px-3 py-1.5 text-xs font-medium text-muted uppercase tracking-wide">{category}</div>
              {#each items as item (item.id)}
                {@const idx = flatItems.indexOf(item)}
                {#if item.command}
                  {@const r = renderer.use()}
                  {@const {entry, at} = item.command}
                  {#snippet row({label, off, busy, hint}: {label: string; off?: string; busy: boolean; hint?: string})}
                    {@render option({...item, label, hint}, idx, off, busy)}
                  {/snippet}
                  {#if r}
                    <r.CommandPanel
                      {entry}
                      {at}
                      {row}
                      wanted={wanted === item.id}
                      onanswer={(runs) => {
                        wanted = null;
                        open &&= !runs;
                      }}
                      onabsent={() => absent.add(item.id)}
                    />
                  {:else}
                    {@render option(item, idx, renderer.failed ? "It could not be loaded" : undefined, !renderer.failed)}
                  {/if}
                {:else}
                  {@render option(item, idx)}
                {/if}
              {/each}
            </div>
          {/each}
        {/if}
      </div>

      <div class="px-4 py-2 border-t border-border flex items-center gap-4 text-xs text-muted">
        <span><kbd class="bg-bg border border-border rounded px-1">↑↓</kbd> navigate</span>
        <span><kbd class="bg-bg border border-border rounded px-1">↵</kbd> select</span>
        {#if picking}
          <span><kbd class="bg-bg border border-border rounded px-1">⌫</kbd> back</span>
        {:else}
          <span><kbd class="bg-bg border border-border rounded px-1">Ctrl+K</kbd> close</span>
        {/if}
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
