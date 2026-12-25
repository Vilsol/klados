<script lang="ts">
  import {tick} from "svelte";
  import {apart} from "$lib/utils/apart.svelte";
  import ConfirmAction from "../actions/ConfirmAction.svelte";
  import {ActionRunner} from "../actions/runner.svelte";
  import DialogView from "../dialog/DialogView.svelte";
  import type {Action, PanelModel} from "../model";
  import BlockView from "./Block.svelte";
  import Blocks from "./Blocks.svelte";
  import BlockValue from "./BlockValue.svelte";
  import {type PanelHandlers, type PanelPlace, setPanel, setPlacement} from "./context";
  import FocusTooltip from "./FocusTooltip.svelte";
  import {type PanelScope, panelMemory} from "./memory";
  import {actionsBlock} from "./registry";
  import {share} from "./share";

  // Draws a panel's resolved model (PLUGIN_UI.md 3.8). Pass each new model as
  // it comes: what did not change keeps its identity (share), so its blocks
  // do no work, and what the user did (focus, scroll, selection, open
  // sections, the chosen tab) stays. level is that of the first heading.
  let {
    model,
    plugin,
    now,
    level = 3,
    scope,
    place,
    ...handlers
  }: {model: PanelModel; plugin?: string; now?: number; level?: number; scope?: PanelScope; place?: PanelPlace} & PanelHandlers = $props();

  let last: PanelModel | undefined;
  const shown = $derived.by(() => {
    last = share(last, model);
    return last;
  });
  const own = panelMemory();
  const memory = $derived(scope ? panelMemory(scope) : own);

  const runner = new ActionRunner(() => handlers);
  const on = $derived({...handlers, onaction: handlers.onaction && ((action: Action) => void runner.run(action))});
  const states = new Map<string, unknown>();
  function kept<T>(k: string, make: () => T): T {
    if (!states.has(k)) {
      states.set(k, apart(make));
    }
    return states.get(k) as T;
  }

  setPanel({
    runner,
    kept,
    get plugin() {
      return plugin;
    },
    get now() {
      return now;
    },
    get place() {
      return place;
    },
    get memory() {
      return memory;
    },
    get on() {
      return on;
    },
  });
  setPlacement({
    get level() {
      return level;
    },
    raised: false,
    top: true,
  });

  const actions = $derived(actionsBlock("panel", shown.actions ?? (shown.action && [shown.action])));

  // The browser drops the focus of an element that moves among its siblings.
  let root = $state<HTMLElement>();
  async function keepFocus(_model: PanelModel) {
    const focused = document.activeElement;
    if (focused instanceof HTMLElement && root?.contains(focused)) {
      await tick();
      if (focused.isConnected && document.activeElement === document.body) {
        focused.focus({preventScroll: true});
      }
    }
  }
  $effect.pre(() => {
    keepFocus(shown);
  });
</script>

<div bind:this={root} class="plugin-ui @container/panel flex flex-col gap-4 min-w-0 min-h-full w-full text-fg" data-plugin-ui>
  {#if shown.blocks}
    <Blocks blocks={shown.blocks} />
  {:else if shown.value}
    <div><BlockValue value={shown.value} name={shown.label} /></div>
  {:else if actions}
    <BlockView block={actions} />
  {:else if shown.dialog}
    <DialogView dialog={shown.dialog} />
  {/if}
  {#each shown.notices ?? [] as notice, i (i)}
    <p role="note" class="text-xs text-muted break-words">{notice}</p>
  {/each}
  <FocusTooltip {root} />
  {#if runner.asking}
    {#key runner.asking}<ConfirmAction asking={runner.asking} onanswer={(typed) => runner.answer(typed)} />{/key}
  {/if}
</div>

<style>
  /* Each text reads in its own direction, but stands where the page's puts it. */
  .plugin-ui :global([dir="auto"]) {
    text-align: -webkit-match-parent;
    text-align: match-parent;
  }
  /* Copy buttons show for the field or tile the pointer or the focus is in. */
  @media (hover: hover) {
    .plugin-ui :global([data-copy-scope] [data-copy]) {
      opacity: 0;
    }
    .plugin-ui :global([data-copy-scope]:hover [data-copy]),
    .plugin-ui :global([data-copy-scope] [data-copy]:focus-visible) {
      opacity: 1;
    }
  }
</style>
