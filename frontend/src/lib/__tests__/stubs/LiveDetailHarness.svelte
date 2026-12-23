<script module lang="ts">
  import type {LiveDetail} from "$lib/realtime/live-detail";

  /** A LiveDetail with the actions that the server disables. */
  export function fakeLiveDetail(
    disabled: string[] = [],
    where = {context: "ctx", gvr: ""},
  ): LiveDetail {
    return {
      actionDisabled: (name) => disabled.includes(name),
      where: () => where,
    };
  }
</script>

<script lang="ts">
  // Renders a detail component inside the context LiveResourceDetail sets.
  import type {Component} from "svelte";
  import {setLiveDetail} from "$lib/realtime/live-detail";
  import type {KubernetesResource} from "$lib/types";

  let {
    component: Inner,
    live = fakeLiveDetail(),
    childProps,
  }: {component: Component<KubernetesResource>; live?: LiveDetail; childProps: Record<string, unknown>} = $props();

  // svelte-ignore state_referenced_locally
  setLiveDetail(live);
</script>

<Inner {...childProps} />
