<script lang="ts">
  import MetadataPanel from "$lib/components/panels/MetadataPanel.svelte";
  import OwnerChain from "$lib/components/panels/OwnerChain.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPlacement} from "../blocks/context";
  import type {BlockMetadata} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";
  import {opener} from "./open";

  let {block}: {block: BlockMetadata} = $props();
  const place = getPlacement();
  const to = useTarget(() => block);
  const open = opener();
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="metadata" {target} label="Metadata of {target.name}">
      {#snippet children(s)}
        {#key s.recoveries}
          <OwnerChain contextName={target.context} obj={s.obj} onopenresource={open(target.context)} />
        {/key}
        <MetadataPanel obj={s.obj} level={place.level} />
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="metadata" state="unavailable" error={to.current.refused} />
{/if}
