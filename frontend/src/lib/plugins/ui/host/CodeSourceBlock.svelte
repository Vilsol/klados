<script lang="ts">
  import BlockState from "../blocks/BlockState.svelte";
  import type {BlockCode} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";

  let {block}: {block: BlockCode} = $props();
  const to = useTarget(() => block);
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="code" {target} label="{target.name}{block.sourcePath ? `: ${block.sourcePath}` : ''}">
      {#snippet children(s)}
        {#await import("./ObjectText.svelte")}
          <BlockState type="code" state="pending" />
        {:then { default: ObjectText }}
          <ObjectText shown={s} {block} path={block.sourcePath} />
        {:catch e}
          <BlockState type="code" state="error" error={String(e)} />
        {/await}
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="code" state="unavailable" error={to.current.refused} />
{/if}
