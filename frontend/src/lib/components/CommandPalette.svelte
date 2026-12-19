<script lang="ts">
  import {Dialog} from "bits-ui";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {Search} from "lucide-svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {focusedPVC} from "$lib/utils/focusedPVC";
  import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";
  import {contextOfPath} from "$lib/stores/context-refs";
  import {untrack} from "svelte";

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
  let selectedIndex = $state(0);
  let inputEl: HTMLInputElement;

  interface PaletteItem {
    id: string;
    label: string;
    subtitle?: string;
    category: string;
    action: () => void;
  }

  function buildItems(): PaletteItem[] {
    const items: PaletteItem[] = [];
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
          label: `Connect to ${c.displayName || c.name}`,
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
    }

    return items;
  }

  const filtered = $derived.by(() => {
    const all = buildItems();
    if (!query.trim()) {
      return all.slice(0, 20);
    }
    const q = query.toLowerCase();
    return all.filter((i) => i.label.toLowerCase().includes(q) || (i.subtitle ?? "").toLowerCase().includes(q)).slice(0, 20);
  });

  $effect(() => {
    if (open) {
      pinned = untrack(clusterOnScreen);
      query = "";
      selectedIndex = 0;
      // Focus input after dialog opens
      requestAnimationFrame(() => inputEl?.focus());
    }
  });

  // Reset selection when results change
  $effect(() => {
    void filtered;
    selectedIndex = 0;
  });

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      selectedIndex = Math.min(selectedIndex + 1, filtered.length - 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      selectedIndex = Math.max(selectedIndex - 1, 0);
    } else if (e.key === "Enter") {
      e.preventDefault();
      filtered[selectedIndex]?.action();
    } else if (e.key === "Escape") {
      open = false;
    }
  }

  const CATEGORY_ORDER = ["Navigate", "Custom Resources", "Actions", "Clusters", "Plugins"] as const;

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

  // Flat index for keyboard selection
  const flatItems = $derived(filtered);
</script>

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/60 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-[20%] -translate-x-1/2 z-50 w-[560px] max-w-[92vw] bg-surface border border-border rounded-xl shadow-2xl overflow-hidden"
      onkeydown={onKeydown}
    >
      <div class="flex items-center gap-2 px-4 py-3 border-b border-border">
        <Search size={16} class="text-muted shrink-0" />
        <input
          bind:this={inputEl}
          bind:value={query}
          placeholder="Search resources, navigate, run actions…"
          class="flex-1 bg-transparent text-sm outline-none placeholder:text-muted"
          aria-label="Command palette search"
        >
        <kbd class="text-xs text-muted bg-bg border border-border rounded px-1.5 py-0.5">Esc</kbd>
      </div>

      <div class="max-h-96 overflow-y-auto py-1" role="listbox" aria-label="Results">
        {#if filtered.length === 0}
          <p class="text-sm text-muted text-center py-8">No results</p>
        {:else}
          {#each grouped as [ category, items ] (category)}
            <div>
              <div class="px-3 py-1.5 text-xs font-medium text-muted uppercase tracking-wide">{category}</div>
              {#each items as item (item.id)}
                {@const idx = flatItems.indexOf(item)}
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === selectedIndex}
                  class="w-full text-left px-3 py-2 flex items-center gap-3 hover:bg-surface-hover transition-colors {idx === selectedIndex ? 'bg-surface-hover' : ''}"
                  onclick={item.action}
                  onmouseenter={() => { selectedIndex = idx }}
                >
                  <span class="text-sm flex-1 truncate">{item.label}</span>
                  {#if item.subtitle}
                    <span class="text-xs text-muted truncate max-w-[200px]">{item.subtitle}</span>
                  {/if}
                </button>
              {/each}
            </div>
          {/each}
        {/if}
      </div>

      <div class="px-4 py-2 border-t border-border flex items-center gap-4 text-xs text-muted">
        <span><kbd class="bg-bg border border-border rounded px-1">↑↓</kbd> navigate</span>
        <span><kbd class="bg-bg border border-border rounded px-1">↵</kbd> select</span>
        <span><kbd class="bg-bg border border-border rounded px-1">Ctrl+K</kbd> close</span>
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
