<script lang="ts">
  import {keepFocusNear} from "../actions/focus.svelte";
  import BlockValue from "../blocks/BlockValue.svelte";
  import {getPanel} from "../blocks/context";
  import Empty from "../blocks/Empty.svelte";
  import type {BlockTree, TreeNode} from "../model";
  import {Icon} from "../values";
  import {TreeState} from "./tree-state.svelte";

  // One line for each node that is to be seen, as in the native client: the
  // arrows go up and down, open and close.
  let {block}: {block: BlockTree} = $props();
  const panel = getPanel();
  const uid = $props.id();

  const chosen = $derived(panel.kept(block.k, () => new TreeState()));
  let asked = $state<string>();
  let current = $state<string>();
  let root = $state<HTMLElement>();

  interface Line {
    node: TreeNode;
    depth: number;
    parent?: string;
    open: boolean;
  }
  const lines = $derived.by(() => {
    const out: Line[] = [];
    const add = (nodes: TreeNode[], depth: number, parent?: string) => {
      for (const node of nodes) {
        const open = !!node.children?.length && (chosen.open[node.k] ?? depth < (block.expandDepth ?? 1));
        out.push({node, depth, parent, open});
        if (open) {
          add(node.children ?? [], depth + 1, node.k);
        }
      }
    };
    add(block.nodes ?? [], 0);
    return out;
  });
  const stop = $derived(lines.some((l) => l.node.k === current) ? current : lines[0]?.node.k);
  keepFocusNear(
    () => root,
    () => lines,
    "[role=treeitem]",
  );

  const opens = (node: TreeNode) => !!node.children?.length || !!node.more;

  function set(node: TreeNode, open: boolean) {
    chosen.open[node.k] = open;
    if (open && !node.children?.length) {
      asked = node.k;
      panel.on.onselecttab?.(`${block.k}[${node.k}]`, "open");
    }
  }

  function focus(at: number) {
    const to = Math.min(lines.length - 1, Math.max(0, at));
    root?.querySelectorAll<HTMLElement>("[role=treeitem]")[to]?.focus();
  }

  function onkeydown(e: KeyboardEvent, at: number) {
    if (e.target !== e.currentTarget) {
      return;
    }
    const {node, open, parent} = lines[at];
    const rtl = getComputedStyle(e.currentTarget as HTMLElement).direction === "rtl";
    const key = rtl ? ({ArrowLeft: "ArrowRight", ArrowRight: "ArrowLeft"}[e.key] ?? e.key) : e.key;
    switch (key) {
      case "ArrowDown":
        focus(at + 1);
        break;
      case "ArrowUp":
        focus(at - 1);
        break;
      case "Home":
        focus(0);
        break;
      case "End":
        focus(lines.length - 1);
        break;
      case "ArrowRight":
        if (open) {
          focus(at + 1);
        } else if (opens(node)) {
          set(node, true);
        }
        break;
      case "ArrowLeft":
        if (open) {
          set(node, false);
        } else if (parent) {
          focus(lines.findIndex((l) => l.node.k === parent));
        }
        break;
      case "Enter":
      case " ":
        if (key === "Enter" && node.ref && panel.on.onopen) {
          root?.querySelectorAll<HTMLElement>("[role=treeitem]")[at]?.querySelector<HTMLElement>("[role=link]")?.click();
        } else if (opens(node)) {
          set(node, !open);
        }
        break;
      default:
        return;
    }
    e.preventDefault();
  }
</script>

{#if lines.length === 0}
  {#if block.empty}<Empty empty={block.empty} />{/if}
{:else}
  <div bind:this={root} role="tree" aria-label="Tree" class="flex flex-col text-sm">
    {#each lines as { node, depth, open }, i (node.k)}
      {@const values = [node.value, ...(node.accessories ?? [])].filter((v) => v !== undefined)}
      {@const about = [...values.map((_, j) => `${uid}-${i}-v${j}`), node.detail && `${uid}-${i}-d`].filter(Boolean).join(" ")}
      <div
        role="treeitem"
        aria-level={depth + 1}
        aria-expanded={opens(node) ? open : undefined}
        aria-busy={asked === node.k && !!node.more && chosen.open[node.k] ? "true" : undefined}
        aria-selected="false"
        aria-label={node.label}
        aria-describedby={about || undefined}
        tabindex={node.k === stop ? 0 : -1}
        class="flex items-start gap-1.5 py-1 pe-2 rounded hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-accent {opens(node) ? 'cursor-pointer' : ''}"
        style="padding-inline-start: min({0.25 + depth * 1.125}rem, 50%)"
        onfocus={() => (current = node.k)}
        onclick={() => opens(node) && !getSelection()?.toString() && set(node, !open)}
        onkeydown={(e) => onkeydown(e, i)}
      >
        <span class="shrink-0 w-3.5 h-5 inline-flex items-center text-muted" aria-hidden="true">
          {#if opens(node)}<Icon name={open ? "chevron-down" : "chevron-right"} size="xs" />{/if}
        </span>
        {#if node.icon}<span class="shrink-0 h-5 inline-flex items-center text-muted" aria-hidden="true"><Icon name={node.icon} size="xs" /></span>{/if}
        <span class="min-w-0">
          <span class="flex flex-wrap items-baseline gap-x-2">
            <span dir="auto" class="font-medium break-all" aria-hidden={node.ref ? undefined : "true"}>
              {#if node.ref}<BlockValue value={{t: "ref", ref: node.ref, text: node.label}} />{:else}{node.label}{/if}
            </span>
            {#each values as value, j (j)}{" "}<span id="{uid}-{i}-v{j}" class="min-w-0 text-xs text-muted wrap-anywhere"><BlockValue {value} name={node.label} table /></span>{/each}
          </span>
          {#if node.detail}<span dir="auto" id="{uid}-{i}-d" class="block text-xs text-muted whitespace-pre-line break-words">{node.detail}</span>{/if}
        </span>
      </div>
    {/each}
  </div>
{/if}
{#if block.truncated}<p class="text-xs text-muted">There is more than shown here.</p>{/if}
