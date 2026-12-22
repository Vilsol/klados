<script lang="ts">
  import {untrack} from "svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockYaml} from "../model";
  import {editRefused} from "./access";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";

  let {block}: {block: BlockYaml} = $props();
  const panel = getPanel();
  const to = useTarget(() => block);

  const why = $derived.by(() => {
    const target = to.current.target;
    if (!(target && panel.place && block.editable)) {
      return "";
    }
    return block.readOnly?.reason ?? editRefused(panel.place, panel.plugin, target);
  });
  const secret = $derived(to.current.target?.gvr === "core.v1.secrets");
  // An editor that is open stays, with what was typed, when editing is no
  // longer allowed; it refuses to save. A Secret's opens on a click.
  let opened = $state("");
  $effect(() => {
    const key = to.key;
    if (block.editable && !why && !secret) {
      untrack(() => (opened = key));
    }
  });
  const editor = $derived(opened === to.key);
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key}
    <HostObject type="yaml" {target} label="YAML of {target.name}" tall={editor} own={editor}>
      {#snippet tools()}
        <span class="text-muted">Escape, then Tab, leaves the editor</span>
      {/snippet}
      {#snippet children(s)}
        {#if editor}
          {#await import("$lib/realtime/components/detail/LiveYamlEditor.svelte")}
            <BlockState type="yaml" state="pending" />
          {:then { default: LiveYamlEditor }}
            <LiveYamlEditor
              obj={s.obj as {metadata?: {resourceVersion?: string}} & Record<string, unknown>}
              ctxName={target.context}
              gvr={target.gvr}
              namespace={target.namespace}
              name={target.name}
              kind={String(s.obj.kind ?? "")}
              saveDisabledReason={block.editable ? why : "The panel no longer offers editing"}
            />
          {:catch e}
            <BlockState type="yaml" state="error" error={String(e)} />
          {/await}
        {:else}
          {#await import("./ObjectText.svelte")}
            <BlockState type="yaml" state="pending" />
          {:then { default: ObjectText }}
            {#if why}
              <p class="mb-1 text-xs text-muted break-words">Not editable: {why}</p>
            {:else if block.editable}
              <button type="button" class="mb-1 px-2.5 py-1 text-xs rounded border border-border hover:bg-surface-hover" onclick={() => (opened = to.key)}
                >Show the values and edit</button
              >
            {/if}
            <ObjectText shown={s} block={{k: block.k, language: "yaml"}} />
          {:catch e}
            <BlockState type="yaml" state="error" error={String(e)} />
          {/await}
        {/if}
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="yaml" state="unavailable" error={to.current.refused} />
{/if}
