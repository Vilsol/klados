<script lang="ts">
  import {lostEdits, type Typed} from "@klados/ui/edits";
  import type {Block} from "../model";
  import Blocks from "./Blocks.svelte";
  import BlockFailure from "./BlockFailure.svelte";
  import BlockState from "./BlockState.svelte";
  import CalloutBlock from "./CalloutBlock.svelte";
  import CardBlock from "./CardBlock.svelte";
  import CodeBlock from "./CodeBlock.svelte";
  import ColumnsBlock from "./ColumnsBlock.svelte";
  import DiffBlock from "./DiffBlock.svelte";
  import EmptyStateBlock from "./EmptyStateBlock.svelte";
  import FieldsBlock from "./FieldsBlock.svelte";
  import GridBlock from "./GridBlock.svelte";
  import MarkdownBlock from "./MarkdownBlock.svelte";
  import {logFailure, registeredBlock} from "./registry";
  import RepeatBlock from "./RepeatBlock.svelte";
  import SectionBlock from "./SectionBlock.svelte";
  import StatsBlock from "./StatsBlock.svelte";
  import TabsBlock from "./TabsBlock.svelte";
  import TextBlock from "./TextBlock.svelte";
  import UnknownBlock from "./UnknownBlock.svelte";

  // One block: its state (PLUGIN_UI.md 4.2), else the component of its type.
  // Types drawn elsewhere come from the registry.
  let {block}: {block: Block} = $props();

  // A form that was drawn stays: it has what the user typed, and says itself what is wrong.
  let form = false;
  const now = $derived.by(() => {
    form ||= block.t === "form" && !block.state;
    return form && block.t === "form" ? undefined : block.state;
  });
  let typed = $state.raw<Typed[]>([]);
  let untaken = (): Typed[] => [];
</script>

{#if now === "pending" || now === "error" || now === "unavailable"}
  <BlockState type={block.t} state={now} error={block.error} />
{:else}
  <svelte:boundary
    onerror={(e) => {
      typed = [...lostEdits(), ...untaken()];
      logFailure(block, e);
    }}
  >
    {#if block.t === "text"}
      <TextBlock {block} />
    {:else if block.t === "markdown"}
      <MarkdownBlock {block} />
    {:else if block.t === "callout"}
      <CalloutBlock {block} />
    {:else if block.t === "emptyState"}
      <EmptyStateBlock {block} />
    {:else if block.t === "fields"}
      <FieldsBlock {block} />
    {:else if block.t === "stats"}
      <StatsBlock {block} />
    {:else if block.t === "code" && !block.source}
      <CodeBlock {block} />
    {:else if block.t === "diff"}
      <DiffBlock {block} />
    {:else if block.t === "section"}
      <SectionBlock {block} />
    {:else if block.t === "group"}
      <Blocks blocks={block.blocks} />
    {:else if block.t === "tabs"}
      <TabsBlock {block} />
    {:else if block.t === "columns"}
      <ColumnsBlock {block} />
    {:else if block.t === "grid"}
      <GridBlock {block} />
    {:else if block.t === "card"}
      <CardBlock {block} />
    {:else if block.t === "repeat"}
      <RepeatBlock {block} />
    {:else}
      {@const type = block.t === "code" ? "codeSource" : block.t}
      {@const Registered = registeredBlock(type)}
      {#if Registered}
        <Registered {block} />
      {:else}
        <UnknownBlock {type} />
      {/if}
    {/if}
    {#snippet failed(error, reset)}
      <BlockFailure {block} {error} {typed} again={(back) => { untaken = back; reset(); }} />
    {/snippet}
  </svelte:boundary>
{/if}
