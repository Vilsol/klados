<script lang="ts">
  import type {KubernetesResource} from "$lib/types";
  import BlockState from "../blocks/BlockState.svelte";
  import type {BlockTerminal} from "../model";
  import {useTarget} from "./access.svelte";
  import HostObject from "./HostObject.svelte";

  let {block}: {block: BlockTerminal} = $props();
  const to = useTarget(() => block);

  const container = $derived(block.container ?? "");
  const start = $derived(JSON.stringify([block.container, block.command]));
  let open = $state(false);
  const refused = $derived.by(() => {
    if ((block.command?.length ?? 0) > 1) {
      return "This version of klados cannot start a command with arguments here.";
    }
    return block.readOnly?.reason ?? "";
  });
</script>

{#if to.current.target}
  {@const target = to.current.target}
  {#key to.key + start}
    <HostObject type="terminal" {target} label="Terminal of {target.name}" caption tall={open} own={open}>
      {#snippet tools()}
        {#if open}<span class="text-muted">Ctrl+Shift+M, then Tab, leaves the shell</span>{/if}
      {/snippet}
      {#snippet children(s)}
        {#await import("$lib/components/panels/TerminalPanel.svelte")}
          <BlockState type="terminal" state="pending" />
        {:then { default: TerminalPanel }}
          <TerminalPanel
            obj={s.obj as unknown as Record<string, KubernetesResource>}
            ctxName={target.context}
            namespace={target.namespace}
            name={target.name}
            initialContainer={container}
            onsessions={(n) => (open = n > 0)}
            command={block.command?.[0]}
            refused={refused || (s.status.phase === "deleted" ? `${target.name} no longer exists in the cluster.` : "")}
          />
        {:catch e}
          <BlockState type="terminal" state="error" error={String(e)} />
        {/await}
      {/snippet}
    </HostObject>
  {/key}
{:else}
  <BlockState type="terminal" state="unavailable" error={to.current.refused} />
{/if}
