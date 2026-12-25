<script lang="ts" generics="Props extends Record<string, unknown>, Exports extends Record<string, unknown>">
  import type {Component} from "svelte";
  import Part from "./Part.svelte";

  // What is mounted beside the page, such as a dialog that outlives what opened it. No part of
  // the page is around it, and an error that none keeps stops the updates of all of them.
  let {name, component: Shown, given, onclose}: {name: string; component: Component<Props, Exports>; given: Props; onclose: () => void} = $props();
  let shown = $state<Exports>();

  /** The component, unless it broke. */
  export function inside(): Exports | undefined {
    return shown;
  }
</script>

<Part {name} {onclose}><Shown bind:this={shown} {...given} /></Part>
