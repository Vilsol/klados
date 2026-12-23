<script lang="ts">
  import {keepFocusNear} from "../actions/focus.svelte";
  import BlockValue from "../blocks/BlockValue.svelte";
  import {getPanel} from "../blocks/context";
  import Empty from "../blocks/Empty.svelte";
  import type {BlockGraph, GraphNode} from "../model";
  import {TONE_FILL} from "../values/tones";
  import {curve, head, leaving, next, parts, short} from "./graph";
  import {GraphState} from "./state.svelte";

  // The model has every place; this draws boxes, words and lines there.
  let {block}: {block: BlockGraph} = $props();
  const panel = getPanel();
  const uid = $props.id();

  const graph = $derived(block.graph);
  const nodes = $derived(graph?.nodes ?? []);
  const chosen = $derived(panel.kept(block.k, () => new GraphState()));
  const at = $derived(Math.max(0, nodes.findIndex((n) => n.k === chosen.node)));
  let focused = $state(false);
  let root = $state<HTMLElement>();
  keepFocusNear(
    () => root,
    () => nodes,
    "[data-node]",
  );

  const opens = (node: GraphNode) => node.ref !== undefined && node.ref.served !== false && panel.on.onopen !== undefined;

  function onkeydown(e: KeyboardEvent, i: number) {
    if (e.key === "Enter") {
      (e.currentTarget as HTMLElement).click();
    } else {
      const to = graph && next(graph, i, e.key);
      if (to === undefined) {
        return;
      }
      root?.querySelectorAll<HTMLElement>("[data-node]")[to]?.focus();
    }
    e.preventDefault();
  }
</script>

{#if !graph || nodes.length === 0}
  {#if block.empty}<Empty empty={block.empty} />{/if}
{:else}
  <div class="flex flex-col items-start gap-1.5 min-w-0">
    <button
      type="button"
      aria-pressed={chosen.list}
      class="min-h-6 px-2 text-xs border border-muted/50 rounded hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-accent {chosen.list ? 'bg-surface-hover' : ''}"
      onclick={() => (chosen.list = !chosen.list)}>As a list</button
    >
    {#if chosen.list}
      {@const lines = leaving(graph)}
      <ul class="flex flex-col gap-1.5 text-sm min-w-0 w-full">
        {#each nodes as node, i (node.k)}
          <li class="min-w-0">
            <span class="flex flex-wrap items-baseline gap-x-2">
              {#if node.group}<span dir="auto" class="text-xs text-muted">{node.group}</span>{/if}
              <span dir="auto" class="font-medium break-all">
                {#if node.ref}<BlockValue value={{t: "ref", ref: node.ref, text: node.label}} />{:else}{node.label}{/if}
              </span>
              {#if node.badge}<span class="text-xs"><BlockValue value={node.badge} name={node.label} table /></span>{/if}
            </span>
            {#if node.detail}<p dir="auto" class="text-xs text-muted break-words">{node.detail}</p>{/if}
            {#if lines[i].length > 0}
              <ul class="ps-4 text-xs text-muted" aria-label="Leads to">
                {#each lines[i] as e, j (j)}
                  <li dir="auto" class="break-all">→ {nodes[e.to].group ? `${nodes[e.to].group} ` : ""}{nodes[e.to].label}{e.label ? `: ${e.label}` : ""}</li>
                {/each}
              </ul>
            {/if}
          </li>
        {/each}
      </ul>
    {:else}
      <div class="overflow-auto max-h-[32rem] max-w-full border border-border rounded" dir="ltr">
        <div bind:this={root} role="group" aria-label="Graph" class="relative" style="width: {graph.width}px; height: {graph.height}px">
          <svg aria-hidden="true" width={graph.width} height={graph.height} class="absolute inset-0 text-muted">
            {#each graph.edges as e, i (i)}
              <g class={focused && (e.from === at || e.to === at) ? "text-accent" : ""}>
                <path d={curve(e.path)} fill="none" stroke="currentColor" stroke-width="1.25" />
                <polygon points={head(e.path)} fill="currentColor" />
              </g>
            {/each}
            {#each graph.edges as e, i (i)}
              {#if e.label && e.at}
                <text x={e.at[0]} y={e.at[1]} dy="0.35em" text-anchor="middle" class="text-[11px] fill-fg stroke-bg" stroke-width="4" paint-order="stroke">{short(e.label)}</text>
              {/if}
            {/each}
          </svg>
          {#each nodes as node, i (node.k)}
            {@const [first, last] = parts(node.label)}
            <!-- svelte-ignore a11y_no_noninteractive_element_to_interactive_role, a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
            <div
              data-node
              role={opens(node) ? "link" : "img"}
              aria-labelledby="{uid}-{i}-g {uid}-{i}-l {uid}-{i}-b"
              aria-describedby={node.detail ? `${uid}-${i}-d` : undefined}
              title={node.detail ?? (last ? node.label : undefined)}
              tabindex={i === at ? 0 : -1}
              class="absolute flex flex-col justify-center gap-0.5 ps-3 pe-2 bg-bg border border-muted/50 rounded-md overflow-hidden text-start focus-visible:outline-2 focus-visible:outline-accent {opens(node)
                ? 'cursor-pointer hover:bg-surface-hover'
                : ''}"
              style="left: {node.x}px; top: {node.y}px; width: {graph.boxWidth}px; height: {graph.boxHeight}px"
              onfocus={() => {
                chosen.node = node.k;
                focused = true;
              }}
              onblur={() => (focused = false)}
              onclick={(e) => node.ref && opens(node) && panel.on.onopen?.(node.ref, e)}
              onkeydown={(e) => onkeydown(e, i)}
            >
              {#if node.tone}<span class="absolute inset-y-0 left-0 w-1 {TONE_FILL[node.tone]}"></span>{/if}
              {#if node.group || node.badge}
                <span class="flex items-center gap-2 min-w-0 text-[11px] leading-4">
                  <span id="{uid}-{i}-g" dir="auto" class="flex-1 truncate text-muted">{node.group ?? ""}</span>
                  {#if node.badge}<span id="{uid}-{i}-b" inert class="max-w-[60%] shrink-0 overflow-x-clip whitespace-nowrap"><BlockValue value={node.badge} table /></span>{/if}
                </span>
              {/if}
              <span id="{uid}-{i}-l" hidden>{node.label}</span>
              <span dir="auto" class="flex min-w-0 text-xs font-medium leading-4"><span class="truncate">{first}</span>{#if last}<span class="shrink-0">{last}</span>{/if}</span>
              {#if node.detail}<span id="{uid}-{i}-d" hidden>{node.detail}</span>{/if}
            </div>
          {/each}
        </div>
      </div>
    {/if}
  </div>
{/if}
