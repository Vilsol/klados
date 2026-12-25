<script module lang="ts">
  import type {TemplateEntry} from "./template-entry";

  /** An entry of a plugin: a line of its manifest, or a sidebarEntry template. */
  export interface SidebarLink {
    key: string;
    plugin: string;
    group: string;
    label: string;
    icon?: string;
    order: number;
    to: {gvr?: string; page?: string};
    template?: TemplateEntry;
  }
</script>

<script lang="ts">
  import {ChevronRight, Puzzle} from "lucide-svelte";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {descriptorRegistry} from "$lib/registry/index";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {renderer} from "./panels/renderer.svelte";
  import {windowAt} from "./panels/window-at";

  // A group of plugins' entries, below klados' own. The mark is klados': a
  // plugin may name its group and its entries as klados does.
  let {
    category,
    entries,
    ctx,
    activePath,
    expanded,
    ontoggle,
  }: {category: string; entries: SidebarLink[]; ctx: string | null; activePath: string; expanded: boolean; ontoggle: () => void} = $props();

  /** What only the panel of an entry knows. */
  let headers = $state<Record<string, {present: boolean; label?: string}>>({});
  const path = ({to, plugin}: SidebarLink) => (ctx ? (to.page ? paths.page(ctx, plugin, to.page) : paths.list(ctx, to.gvr ?? "")) : "");
  const isOpen = (link: SidebarLink) => Boolean(ctx && activePath === path(link));
  const closedOver = $derived(!expanded && entries.some(isOpen));
  const missing = ({to}: SidebarLink) => ctx && to.gvr && !descriptorRegistry.isGVRAvailable(to.gvr);
</script>

<div data-plugin-group={category}>
  <button
    type="button"
    onclick={ontoggle}
    aria-expanded={expanded}
    aria-current={closedOver ? "true" : undefined}
    title="From plugins"
    class="w-full flex items-center gap-1 px-3 py-1.5 text-xs font-semibold uppercase tracking-wider transition-colors {closedOver ? 'bg-surface-hover text-accent' : 'text-muted hover:bg-surface-hover'}"
  >
    <ChevronRight size={12} class="shrink-0 transition-transform {expanded ? 'rotate-90' : ''}" />
    <span dir="auto" class="truncate">{category}</span>
    <Puzzle size={12} class="shrink-0 ms-auto" aria-label="From plugins" />
  </button>
  {#if expanded}
    <div class="ml-4">
      {#each entries as entry (entry.key)}
        {@const {template} = entry}
        {@const panel = template && (template.depends || template.badge)}
        {@const r = panel || entry.icon ? renderer.use() : undefined}
        {@const header = headers[entry.key] ?? {present: !template?.depends}}
        {@const active = isOpen(entry)}
        <button
          type="button"
          onclick={() => ctx && push(path(entry))}
          disabled={Boolean(missing(entry))}
          title={missing(entry) ? "API group not available on this cluster" : `From the plugin ${entry.plugin}`}
          class="w-full items-center gap-1.5 text-left px-3 py-1 text-sm transition-colors rounded-sm {header.present ? 'flex' : 'hidden'} {missing(entry)
            ? 'opacity-40 cursor-not-allowed text-muted'
            : active
              ? 'bg-surface-hover text-accent font-medium'
              : 'hover:bg-surface-hover'}"
        >
          {#if entry.icon}<span class="w-3 h-3 inline-flex shrink-0">{#if r}<r.Icon name={entry.icon} size="xs" />{/if}</span>{/if}
          <span dir="auto" class="truncate">{header.label || entry.label}</span>
          {#if panel && r && ctx}
            <r.BadgePanel
              entry={template}
              at={windowAt(ctx)}
              shown={!sessionStore.sidebarCollapsed}
              onheader={(h) => {
                headers[entry.key] = h;
              }}
            />
          {/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
