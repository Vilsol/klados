<script lang="ts">
  import type {Snippet} from "svelte";
  import ConfirmAction from "../ui/actions/ConfirmAction.svelte";
  import {ActionRunner} from "../ui/actions/runner.svelte";
  import {setPanel} from "../ui/blocks/context";
  import {panelMemory} from "../ui/blocks/memory";
  import type {ActionPanel} from "./use-panel.svelte";

  // A panel that is nothing but its actions, drawn by the app's own menu or
  // toolbar: what Panel is to one with blocks.
  let {panel, plugin, children}: {panel: ActionPanel; plugin: string; children?: Snippet<[ActionRunner]>} = $props();
  export const runner = new ActionRunner(() => panel.handlers);
  setPanel({
    runner,
    kept: (_k, make) => make(),
    now: undefined,
    memory: panelMemory(),
    get plugin() {
      return plugin;
    },
    get place() {
      return panel.place;
    },
    get on() {
      return panel.handlers;
    },
  });
</script>

{@render children?.(runner)}
{#if runner.asking}
  {#key runner.asking}<ConfirmAction asking={runner.asking} onanswer={(typed) => runner.answer(typed)} />{/key}
{/if}
