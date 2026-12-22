<script lang="ts">
  import OwnerChain from "$lib/components/panels/OwnerChain.svelte";
  import LiveRelatedPanel from "$lib/realtime/components/detail/LiveRelatedPanel.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPlacement} from "../blocks/context";
  import type {BlockRelated} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";
  import {opener} from "./open";

  let {block}: {block: BlockRelated} = $props();
  const place = getPlacement();
  const to = useTarget(() => block);
  const open = opener();
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="related" {target} label="Related to {target.name}">
      {#snippet children(s)}
        {#key s.recoveries}
          <OwnerChain contextName={target.context} obj={s.obj} onopenresource={open(target.context)} />
        {/key}
        <LiveRelatedPanel contextName={target.context} obj={s.obj} gvr={target.gvr} level={place.level} onopenresource={open(target.context)} />
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="related" state="unavailable" error={to.current.refused} />
{/if}
